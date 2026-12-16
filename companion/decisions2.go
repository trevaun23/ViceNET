package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Conversation decisions (1.6): TypeSafe's Jev (the Decisions role) chooses directly from the options for who
// the player addresses, who speaks next and NPC moods. If a decision request fails, the built-in decisions fall
// back to the chat-based Meta role (asking a chat model and reading its answer).

func decisionsUsable() bool { return C().UseDecisions && roleUsable("decisions") }

// decideOrMeta: decide with the Decisions API, or with the Meta chat role when that fails or isn't set up.
func decideOrMeta(name string, state map[string]any, q DecisionQuestion, who string) (string, error) {
	if decisionsUsable() {
		choice, _, err := decide(name, state, q, who)
		if err == nil {
			if _, ok := q.Criteria[choice]; ok {
				return choice, nil
			}
		}
		if err != nil {
			docWrite("decision", fmt.Sprintf("%s: decisions failed (%v), asking Meta", name, err))
		}
	}
	if !roleUsable("meta") {
		return "", fmt.Errorf("no decision model")
	}
	return metaChoose(name, state, q, who)
}

func metaChoose(name string, state map[string]any, q DecisionQuestion, who string) (string, error) {
	st, _ := json.MarshalIndent(state, "", "  ")
	keys := make([]string, 0, len(q.Criteria))
	for k := range q.Criteria {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var opts strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&opts, "%s: %s\n", k, q.Criteria[k])
	}
	prompt := fmt.Sprintf("%s\n\n## State\n%s\n\n## Options\n%s\nReply with exactly one option key from the list and nothing else.", q.Instructions, st, opts.String())
	out, err := chat("meta", []Msg{{Role: "user", Content: prompt}}, who)
	if err != nil {
		return "", err
	}
	out = strings.ToLower(strings.Trim(strings.TrimSpace(out), "`*.\"' "))
	if _, ok := q.Criteria[out]; ok {
		return out, nil
	}
	// longest key mentioned in the reply
	best := ""
	for _, k := range keys {
		if strings.Contains(out, strings.ToLower(k)) && len(k) > len(best) {
			best = k
		}
	}
	if best == "" {
		return "", fmt.Errorf("meta didn't pick an option: %q", truncate(out, 60))
	}
	return best, nil
}

var moodChoices = map[string]string{
	"neutral": "calm, neutral", "annoyed": "annoyed, irritated", "angry": "angry, hostile", "happy": "pleased, in a good mood",
	"amused": "amused", "sad": "sad, down", "scared": "scared", "nervous": "nervous, uneasy", "suspicious": "suspicious, guarded",
	"flirty": "flirty, interested", "bored": "bored", "tired": "tired", "drunk": "drunk or high",
}

// updateMood: after an NPC speaks, the decision model picks their mood (or the line's tone sets it).
func updateMood(id, name, line, tone string) {
	if !C().DecisionMoods {
		return
	}
	mood := ""
	if decisionsUsable() {
		state := map[string]any{"recent_dialogue": recentDialogueState(6), "line": name + ": " + line, "tone": tone}
		crit := map[string]string{}
		for k, v := range moodChoices {
			crit[k] = name + " is " + v
		}
		if ch, _, err := decide("mood", state, DecisionQuestion{Type: "choice", Criteria: crit,
			Instructions: renderPrompt("decision_mood", map[string]any{"Name": name})}, name+" mood"); err == nil {
			if _, ok := moodChoices[ch]; ok {
				mood = ch
			}
		}
	}
	if mood == "" && tone != "" {
		if _, ok := moodChoices[tone]; ok {
			mood = tone
		}
	}
	if mood != "" {
		withNPC(id, func(x *NPC) { x.Mood = mood })
	}
}

// continueScene (Continue Narration): the decision model picks who carries the scene forward, usually whoever
// spoke last; without decisions the last speaker continues.
func continueScene() {
	s := currentWorld()
	if s == nil {
		return
	}
	dlgMu.Lock()
	last, lastTo := lastEx.speaker, lastEx.target
	dlgMu.Unlock()
	cands := earshot(s, 6, "")
	if len(cands) == 0 {
		notify("Nobody nearby to carry the scene on.")
		return
	}
	who := ""
	if last != "" && last != "player" {
		if _, ok := s.ped(last); ok {
			who = last
		}
	}
	if decisionsUsable() {
		crit := map[string]string{}
		keys := map[string]string{}
		cs := map[string]any{}
		for i, p := range cands {
			k := fmt.Sprintf("s%d", i+1)
			prof := shortProfile(p, s)
			cs[k] = prof
			crit[k] = fmt.Sprintf("%s carries the scene forward", prof["name"])
			keys[k] = p.ID
		}
		state := map[string]any{"recent_dialogue": recentDialogueState(10), "last_exchange": lastExchangeText(), "candidates": cs}
		if ch, _, err := decide("continue", state, DecisionQuestion{Type: "choice", Criteria: crit,
			Instructions: "Choose who should say the next line to carry the scene forward. Usually whoever spoke last, unless someone else was just addressed or is clearly the one to answer."}, "continue"); err == nil {
			if id, ok := keys[ch]; ok {
				who = id
			}
		}
	}
	if who == "" {
		who = cands[0].ID
	}
	to := "player"
	if who == last && lastTo != "" && lastTo != who {
		to = lastTo
	}
	requestSpeak(P0Player, "", "continue", 0, func(t *SpeechTurn) {
		npcRespondT(who, to, "(The scene goes on: say what you'd naturally say next, following on from the conversation.)", 0, t)
	})
}

// decideViaChat (2.0.54): a decision through a plain chat model (the Decisions role set to a chat provider): the
// state, the options with their criteria, and an answer that is one option key with a confidence.
func decideViaChat(name string, state map[string]any, q DecisionQuestion, who string, r Role, m ModelParam, p Provider) (string, map[string]float64, error) {
	st, _ := json.MarshalIndent(state, "", "  ")
	keys := make([]string, 0, len(q.Criteria))
	for k := range q.Criteria {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var opts strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&opts, "%s: %s\n", k, q.Criteria[k])
	}
	prompt := fmt.Sprintf("%s\n\n## State\n%s\n\n## Options (key: when it applies)\n%s\nReply with JSON only: {\"choice\": \"<one option key from the list>\", \"confidence\": <0 to 1>}", q.Instructions, st, opts.String())
	t := r.TimeoutS
	if t <= 0 {
		t = 15
	}
	mt := r.MaxTokens
	if mt <= 0 || mt < 60 {
		mt = 60
	}
	out, err := chatWith("decisions", p.ID, m, mt, t, []Msg{{Role: "user", Content: prompt}}, who)
	if err != nil {
		return "", nil, err
	}
	var a struct {
		Choice     string  `json:"choice"`
		Confidence float64 `json:"confidence"`
	}
	if j := jsonObjRe.FindString(out); j != "" {
		_ = json.Unmarshal([]byte(j), &a)
	}
	choice := strings.TrimSpace(a.Choice)
	if _, ok := q.Criteria[choice]; !ok {
		// a bare key, or the key inside other words
		low := strings.ToLower(out)
		choice = ""
		for _, k := range keys {
			if strings.Contains(low, strings.ToLower(k)) && len(k) > len(choice) {
				choice = k
			}
		}
	}
	if choice == "" {
		return "", nil, fmt.Errorf("the model's answer named none of the options: %s", truncate(out, 120))
	}
	if a.Confidence <= 0 {
		a.Confidence = 0.6
	}
	return choice, map[string]float64{choice: a.Confidence}, nil
}
