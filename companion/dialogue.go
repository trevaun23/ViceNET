package main

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	busyMu  sync.Mutex
	busy    = map[string]bool{}
	lastNPC string // the last NPC the player talked to
)

func claim(id string) bool {
	busyMu.Lock()
	defer busyMu.Unlock()
	if busy[id] {
		return false
	}
	busy[id] = true
	return true
}

func release(id string) {
	busyMu.Lock()
	delete(busy, id)
	busyMu.Unlock()
}

func actionNames(list []*ActionDef) string {
	var n []string
	for _, a := range list {
		n = append(n, "`"+a.Name+"`")
	}
	return strings.Join(n, ", ")
}

// ---------------------------------------------------------------- who is the player talking to

// lookingAt: the person the camera points at (within 12 m, within ~25°), or "".
func lookingAt(s *Snapshot) string {
	if s == nil {
		return ""
	}
	if s.Player.Aim != "" && s.Player.Aim != noID {
		return s.Player.Aim
	}
	// (1.16.2) Who's in the middle of the screen, by the camera, not by where the character faces:
	// 1) the camera's line of sight hits a person;
	if l := s.Player.Look; l != nil && l.T == 1 && l.D < 20 {
		if p, ok := s.ped(l.ID); ok && p.Human && !p.Dead {
			return p.ID
		}
	}
	// 2) the person whose head is closest to the screen's centre (nearer people win a tie);
	best, bestScore := "", 0.2
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.SX == nil || p.SY == nil || s.distToPlayer(p) > 20 {
			continue
		}
		dx, dy := (*p.SX-0.5)*16/9, *p.SY-0.5
		if sc := math.Hypot(dx, dy) + s.distToPlayer(p)/80; sc < bestScore {
			best, bestScore = p.ID, sc
		}
	}
	if best != "" {
		return best
	}
	// 3) older ViceNet.asi without screen positions: a narrow cone around the camera's direction.
	h := s.Cam.RZ * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	best, bestCos := "", math.Cos(12*math.Pi/180)
	for _, p := range s.Peds {
		if p.Dead || !p.Human || s.distToPlayer(p) > 12 {
			continue
		}
		dx, dy := p.X-s.Cam.X, p.Y-s.Cam.Y
		l := math.Hypot(dx, dy)
		if l < 0.01 {
			continue
		}
		if c := (dx*fx + dy*fy) / l; c > bestCos {
			best, bestCos = p.ID, c
		}
	}
	return best
}

func earshot(s *Snapshot, max int, except string) []Ped {
	if s == nil {
		return nil
	}
	r := nearbyR()
	var out []Ped
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.ID == except || s.distToPlayer(p) > r || !sameSpace(s, p) || (p.Conv && p.PC != 0) {
			continue
		}
		out = append(out, p)
	}
	// People in a car with the windows up go last (unless the player is looking right at them).
	look := lookingAt(s)
	rank := func(p Ped) float64 {
		d := s.distToPlayer(p)
		if sealedIn(p) && p.ID != look {
			d += 1000
		}
		if otherFloorPlayer(s, p) && p.ID != look {
			d += 500 // (2.0.13) upstairs / downstairs: last
		}
		return d
	}
	sort.Slice(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func shortProfile(p Ped, s *Snapshot) map[string]any {
	n := npcSnapshot(p.ID)
	g := "man"
	if !p.Male {
		g = "woman"
	}
	tags := []string{}
	if n.Guard {
		tags = append(tags, "HANGING OUT WITH "+strings.ToUpper(playerName())) // (2.1.44) not "bodyguard"
	} else if n.Following {
		tags = append(tags, "COMPANION")
	}
	if n.Police {
		tags = append(tags, "POLICE")
	}
	if hasPackage(p.ID, TalkPackage) || time.Since(n.LastTalk) < 2*time.Minute {
		tags = append(tags, "ENGAGED")
	}
	if sealedIn(p) {
		tags = append(tags, "IN A CAR, WINDOWS UP")
	} else if p.Veh {
		tags = append(tags, "IN A VEHICLE, WINDOW DOWN")
	}
	return map[string]any{"name": n.Name, "gender": g, "distance_m": math.Round(s.distToPlayer(p)), "doing": pedState(p), "tags": tags,
		"profile": describePersona(n), "interjection": interjectText(n)}
}

func recentDialogueState(max int) []string {
	var out []string
	for _, d := range lastDLines(max) {
		to := ""
		if d.Target != "" {
			to = " (to " + d.Target + ")"
		}
		out = append(out, d.Speaker+to+": "+d.Text)
	}
	return out
}

func lastDLines(max int) []DLine {
	l := dialogueLog()
	if len(l) > max {
		l = l[len(l)-max:]
	}
	return l
}

func lastExchangeText() string {
	dlgMu.Lock()
	sp, tg, at := lastEx.speaker, lastEx.target, lastEx.at
	dlgMu.Unlock()
	if sp == "" || time.Since(at) > 3*time.Minute {
		return "No one has spoken yet."
	}
	if tg == "" {
		return npcName(sp) + " made a general comment."
	}
	return npcName(sp) + " was speaking to " + npcName(tg) + "."
}

var groupLineRe = regexp.MustCompile(`(?i)\b(girls|ladies|guys|fellas|boys|y'?all|you all|you two|both of you|everyone|everybody|team|squad)\b`)

// selectTarget: who answers the player's line. The Decisions LLM decides from the line, who the player
// faces, the conversation so far and who is around (SkyrimNet's player_dialogue_target_selector); the
// fallback is a name in the line, then who the player faces, then the ongoing exchange, then the nearest.
func selectTarget(text string) (string, string) {
	s := currentWorld()
	cands := earshot(s, 8, "")
	if len(cands) == 0 {
		return "", "nobody in earshot"
	}
	look := lookingAt(s)
	// Windows up and not looked at: they don't count unless the line names them.
	var open []Ped
	low0 := strings.ToLower(text)
	for _, p := range cands {
		first := strings.ToLower(strings.Fields(npcName(p.ID) + " x")[0])
		if !sealedIn(p) || p.ID == look || (len(first) > 2 && strings.Contains(low0, first)) {
			open = append(open, p)
		}
	}
	if len(open) == 0 {
		return "", "only people in closed cars nearby"
	}
	if len(open) == 1 {
		return open[0].ID, "only one person who can hear"
	}
	// (1.27) the person the player is riding with (or just got out of the car with) is who they talk to, unless the
	// line names somebody else: "Alright, get out, let's go" isn't for a stranger on the sidewalk.
	// (2.1.28) only when it's clearly them: one person in the car with you, the line isn't to a group ("girls",
	// "y'all"), and nobody else is in the conversation or being looked at (the log had every line go to the first
	// passenger: lines for the whole car, a reply to someone else's question, a line to a man outside).
	riders := 0
	for _, p := range open {
		if p.Inpv {
			riders++
		}
	}
	dlgMu.Lock()
	lastSp0, lastAt0 := lastEx.speaker, lastEx.at
	dlgMu.Unlock()
	mateOK := func(mate string) bool {
		if riders > 1 || groupLineRe.MatchString(low0) {
			return false
		}
		if look != "" && look != mate {
			return false
		}
		if lastSp0 != "" && lastSp0 != "player" && lastSp0 != mate && time.Since(lastAt0) < 2*time.Minute {
			for _, p := range open {
				if p.ID == lastSp0 {
					return false // someone else was just talking with the player
				}
			}
		}
		return true
	}
	if mate := rideMate(s, open); mate != "" && !namesSomeoneElse(open, mate, low0) && mateOK(mate) {
		docWrite("decision", fmt.Sprintf("player line %q -> %s answers (riding with them)", text, npcName(mate)))
		return mate, "riding with them"
	}
	// Facing someone new decides it: the player turned from whoever they were talking to (the attendant) to
	// the person right next to them and spoke ("Hi, what's your name?"). Unless the line names somebody else,
	// the one they face now is the one they talk to, no matter who the last exchange was with.
	dlgMu.Lock()
	lastSp, lastAt := lastEx.speaker, lastEx.at
	dlgMu.Unlock()
	if look != "" {
		if lp, ok := s.ped(look); ok && s.distToPlayer(lp) <= 12 {
			namesOther := false
			for _, p := range open {
				if p.ID == look {
					continue
				}
				first := strings.ToLower(strings.Fields(npcName(p.ID) + " x")[0])
				if len(first) > 2 && first != "someone" && first != "stranger" && strings.Contains(low0, first) {
					namesOther = true
				}
				// or addresses someone else by their role ("officer", "bartender")
				on := npcSnapshot(p.ID)
				if on.Police && (strings.Contains(low0, "officer") || strings.Contains(low0, "cop") || strings.Contains(low0, "police")) {
					namesOther = true
				}
				if w := strings.ToLower(strings.Fields(on.Occupation + " x")[0]); len(w) > 4 && strings.Contains(low0, w) {
					namesOther = true
				}
			}
			if !namesOther {
				why := "facing them (close)"
				if lastSp != "" && lastSp != "player" && lastSp != look && time.Since(lastAt) < 3*time.Minute {
					why = "turned to face someone new"
				}
				docWrite("decision", fmt.Sprintf("player line %q -> %s answers (%s)", text, npcName(look), why))
				return look, why
			}
		}
	}
	if decisionsUsable() || roleUsable("meta") {
		state := map[string]any{"player_line": playerName() + ": " + text, "location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior),
			"recent_dialogue": recentDialogueState(10), "last_exchange": lastExchangeText()}
		if look != "" {
			if p, ok := s.ped(look); ok {
				state["looking_at"] = fmt.Sprintf("%s is facing %s (%.0f m away), marked [LOOKED AT] in nearby.", playerName(), npcName(look), s.distToPlayer(p))
			}
		} else {
			state["looking_at"] = playerName() + " is not facing anyone in particular."
		}
		nearby := map[string]any{}
		crit := map[string]string{}
		keys := map[string]string{}
		for i, p := range open {
			k := fmt.Sprintf("s%d", i+1)
			prof := shortProfile(p, s)
			if p.ID == look {
				prof["tags"] = append(prof["tags"].([]string), "LOOKED AT")
			}
			if p.ID == lastSp && time.Since(lastAt) < 2*time.Minute {
				prof["tags"] = append(prof["tags"].([]string), "TALKING WITH THE PLAYER")
			}
			nearby[k] = prof
			crit[k] = fmt.Sprintf("%s is speaking to %s, who answers %s", playerName(), prof["name"], playerName())
			keys[k] = p.ID
		}
		state["nearby"] = nearby
		choice, err := decideOrMeta("target", state, DecisionQuestion{Type: "choice", Criteria: crit,
			Instructions: renderPrompt("decision_player_target.tmpl", map[string]any{"Player": playerName()})}, "player target")
		if err == nil {
			if id, ok := keys[choice]; ok {
				docWrite("decision", fmt.Sprintf("player line %q -> %s answers (decisions LLM)", text, npcName(id)))
				return id, "decisions LLM"
			}
		}
	}
	// Fallback heuristics.
	low := strings.ToLower(text)
	for _, p := range open {
		n := npcSnapshot(p.ID)
		first := strings.ToLower(strings.Fields(n.Name + " x")[0])
		if len(first) > 2 && strings.Contains(low, first) {
			return p.ID, "name in the line"
		}
		if n.Police && (strings.Contains(low, "officer") || strings.Contains(low, "cop")) {
			return p.ID, "role in the line"
		}
	}
	if look != "" {
		return look, "facing them"
	}
	// unclear: the one you look at (above), else the nearest
	return open[0].ID, "nearest"
}

// ---------------------------------------------------------------- the player says something

// playerSays: the player said something (typed or spoken). target "" = ViceNet decides who answers.
func playerSays(target, text, source string) {
	setPlayerLineAt()
	if !noteCalmOrder(text) { // (2.1.32) "relax, we're good now": companions stop fighting at once
		notePlayerOrder(text) // (2.1.28) an explicit "attack him" for AttackTarget
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if formationCommand(text) { // (2.0.19) /formation wedge, /pace walk
		return
	}
	if carCommand(text) { // (2.0.6) /windows down, /lights on... (any seat)
		return
	}
	// (2.1.35) the player finished a line: the voice line playing stops now, everything waiting is dropped, and
	// nothing else is made or said until the one they spoke to has answered (who that is is worked out below)
	cutForPlayer("", true)
	go func() {
		held := true
		defer func() {
			if held {
				replyDone()
			}
		}()
		getOutCommand(target, text) // (2.0.49) "get out, we're here": out of the car and on foot, for sure
		how := "chosen in the menu"
		if target == groupTarget {
			replyDone() // to the group: whoever of them answers
			held = false
			if sayToGroup(text, source) {
				return
			}
			target = "" // nobody of the group is here any more: whoever fits
		}
		if target == "" || target == noID {
			target, how = selectTarget(text)
		}
		replyToID.Store(target) // (2.1.35) only they may speak until they've answered
		if target == "" {
			showSubtitle(playerName(), text, 0)
			addDialogue("player", "", text, source, false, "")
			notify("Nobody close enough heard you. Walk up to someone.")
			return
		}
		markPlayerTalk(target) // (2.0.31) their bio is never held back by the bio budget
		heard := text
		if cmd, ok := parseCommand(target, text); ok {
			if cmd == "" {
				return
			}
			heard = cmd
		} else {
			showSubtitle(playerName(), text, 0)
		}
		heard, whisper := splitWhisper(heard)
		trigger := fmt.Sprintf("%s says to you: \"%s\"", playerName(), heard)
		if whisper {
			trigger = fmt.Sprintf("%s whispers to you: \"%s\". Answer quietly.", playerName(), heard)
		}
		trigger += provokeNote(target, heard) // (2.1.51) threatened or insulted: they don't let it slide
		speakerLabel := playerName()
		if playerHidden() {
			// hidden: the unaware hear a voice from nowhere; someone who can see the player answers first
			ans, trig := hiddenSpeech(currentWorld(), target, heard, whisper)
			if ans == "" {
				addDialogue("player", "", heard, source, false, "hidden")
				return
			}
			target, trigger, how = ans, trig, how+", hidden"
			if !awareOfPlayer(target) {
				speakerLabel = unseenPlayerLabel(target)
			}
		} else {
			noteVoiceHeard([]string{target})
		}
		busyMu.Lock()
		lastNPC = target
		busyMu.Unlock()
		if how == "chosen in the menu" {
			pickedTalk.Store(target, time.Now()) // (2.0.0) picked by hand: they answer even from further off
			if w := currentWorld(); w != nil {
				if p, ok := w.ped(target); !ok {
					notify(npcName(target) + " is too far away to hear you")
					return
				} else if d := w.distToPlayer(p); d > nearbyR()+3 {
					trigger += fmt.Sprintf(" (%s called this after you from about %.0f m away.)", playerName(), d)
				}
			}
		}
		addDialogue("player", target, heard, source, false, map[bool]string{true: "whisper", false: ""}[whisper])
		notePlayerSpokeTo(target) // (2.1.64)
		publish("player", playerName()+" → "+npcName(target), heard, map[string]string{"why": how})
		docWrite("target", fmt.Sprintf("%q is for %s (%s)", text, npcName(target), how))
		histLine := heard
		if whisper && !awareOfPlayer(target) {
			histLine = "(whispering, too quiet to make out)"
		}
		addHistory(target, speakerLabel, histLine)
		if histLine == heard {
			notePlayerSaid(target, heard) // (2.0.16) what the player tells them about themselves
		}
		sendCmd("ACT", "keep", target, noID, "") // don't despawn while we talk
		// The reply first: the character profile (a big, slow AI call) is written after it, in the background.
		tg := target
		replyToID.Store(tg)
		held = false // released once their reply is out (below), not when this goroutine ends
		// (2.1.50) said to more than one person ("Hi Johnathan and Frederick", "you two"): each of them answers,
		// in turn, after the first
		others := extraAddressees(text, tg)
		if len(others) > 0 {
			var names []string
			for _, o := range others {
				names = append(names, npcName(o))
			}
			docWrite("target", fmt.Sprintf("%q is also for %s", text, strings.Join(names, ", ")))
		}
		since := time.Now()
		requestSpeak(P0Player, "", heard, 0, func(t *SpeechTurn) {
			npcRespondT(tg, "player", trigger, 0, t)
			replyDone() // (2.1.35) their answer is queued first: the others may talk again
			ensureBio(tg)
		})
		for _, o := range others {
			addHistory(o, speakerLabel, histLine)
			sendCmd("ACT", "keep", o, noID, "")
		}
		if len(others) > 0 { // (2.1.53) one after another, each hearing the answers before theirs
			var all []string
			for _, o := range append([]string{tg}, others...) {
				all = append(all, npcName(o))
			}
			answerInTurn(tg, others, playerName()+" says to "+strings.Join(all, ", ")+" (you among them)", heard, since)
		}
	}()
}

// extraAddressees (2.1.50): the other people a line is said to, besides first: everyone it names ("Hi
// Johnathan and Frederick"), and when it speaks to several at once ("you two", "guys", "everyone"), the decisions
// model picks who, among the people who can hear it. At most 4 more.
func extraAddressees(text, first string) []string {
	s := currentWorld()
	if s == nil || first == "" {
		return nil
	}
	low := strings.ToLower(text)
	var open []Ped
	for _, p := range s.Peds {
		if p.ID == first || p.Dead || !p.Human || unconscious(p) || s.distToPlayer(p) > nearbyR() || sealedIn(p) {
			continue
		}
		open = append(open, p)
	}
	if len(open) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if !seen[id] && len(out) < 4 {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, p := range open {
		name := npcName(p.ID)
		first := strings.ToLower(strings.Fields(name + " x")[0])
		if len(first) > 2 && first != "someone" && first != "stranger" && regexp.MustCompile(`\b`+regexp.QuoteMeta(first)+`\b`).MatchString(low) {
			add(p.ID)
		}
	}
	if len(out) > 0 || !groupLineRe.MatchString(low) || !(decisionsUsable() || roleUsable("meta")) {
		return out
	}
	// to several at once without names: who, besides the first? (2.1.53) Not just anyone near you: only people
	// already in it with you (your companions, the first one's company, anyone who's talked with you in the last
	// 3 minutes). Names come first, always (above).
	inIt := map[string]bool{}
	for _, d := range lastDLines(40) {
		if time.Since(d.Time) > 3*time.Minute {
			continue
		}
		if d.TargetID == "player" {
			inIt[d.SpeakerID] = true
		}
		if d.SpeakerID == "player" && d.TargetID != "" {
			inIt[d.TargetID] = true
		}
	}
	var close2 []Ped
	for _, p := range open {
		if p.Follower || p.Guard || inIt[p.ID] || isTogether(p.ID, first) {
			close2 = append(close2, p)
		}
	}
	open = close2
	if len(open) == 0 {
		return out
	}
	state := map[string]any{"player_line": playerName() + ": " + text, "answering_first": npcName(first), "recent_dialogue": recentDialogueState(6)}
	nearby := map[string]any{}
	crit := map[string]string{"none": "the line is only for " + npcName(first)}
	keys := map[string][]string{}
	var all []string
	for i, p := range open {
		if i >= 6 {
			break
		}
		k := fmt.Sprintf("s%d", i+1)
		nearby[k] = shortProfile(p, s)
		crit[k] = "the line is for " + npcName(first) + " and " + npcName(p.ID)
		keys[k] = []string{p.ID}
		all = append(all, p.ID)
	}
	if len(all) > 1 {
		crit["all"] = "the line is for everyone listed in nearby (they're all part of it)"
		keys["all"] = all
	}
	state["nearby"] = nearby
	choice, err := decideOrMeta("target_more", state, DecisionQuestion{Type: "choice", Criteria: crit,
		Instructions: "Who else is " + playerName() + " speaking to with this line, besides " + npcName(first) + "? Pick the option that fits: words like \"you two\", \"guys\", \"everyone\" mean several people."}, "player line, more listeners")
	if err == nil {
		for _, id := range keys[choice] {
			add(id)
		}
	}
	return out
}

// npcRespond: speaker answers target ("player" or an NPC id) after trigger. chain counts follow-ups.
func npcRespond(speaker, target, trigger string, chain int) {
	npcRespondT(speaker, target, trigger, chain, nil)
}

// npcRespondT: the same within a speech turn (turns.go): the line is dropped if a higher priority replaced it.
func npcRespondT(speaker, target, trigger string, chain int, turn *SpeechTurn) {
	if visitorHolding(speaker, trigger) { // (2.1.50) their first words to you are why they came
		docWrite("visit", npcName(speaker)+": held back a line before their arrival line")
		return
	}
	// (1.23) guardrail: animals never talk
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(speaker); ok && !p.Human {
			return
		}
	}
	if isAnimalModel(npcSnapshot(speaker).ModelName) {
		return
	}
	// (1.27) guardrail: nobody answers themselves (a reaction to their own line or shout, a trigger built from it)
	if speaker == target || answersOwnLine(speaker, trigger) {
		docWrite("decision", npcName(speaker)+" would have answered their own line: skipped")
		return
	}
	// (2.0.66) in a fight, no dialogue model: the player's words get a fight reaction (combat model), everything
	// else (NPC-to-NPC replies, scenes, chatter) is dropped until the fight is over for them
	if combatSkipsDialogue(speaker) {
		if chain == 0 && target == "player" {
			if w := currentWorld(); w != nil {
				if p, ok := w.ped(speaker); ok {
					combatReact(w, p, combatStateText(speaker), stripTriggerQuote(trigger))
				}
			}
		} else {
			docWrite("combat", npcName(speaker)+" is in a fight: no dialogue line ("+truncate(trigger, 60)+")")
		}
		return
	}
	if talkUrgent(speaker) {
		ensureQuickBio(speaker, 0) // (1.16.2) in a fight nobody waits: quick lines first
	} else {
		ensureQuickBio(speaker, 2500*time.Millisecond) // (1.15) who they are, before they open their mouth
	}
	// Someone talking to the player gets to answer once they're free (e.g. after a Game Master line),
	// instead of the player's line being lost.
	got := claim(speaker)
	for i := 0; !got && chain == 0 && target == "player" && i < 6; i++ {
		time.Sleep(250 * time.Millisecond)
		got = claim(speaker)
	}
	if got {
		defer release(speaker)
	} else if !(chain == 0 && target == "player") {
		return
	}
	// (1.8) the player is never ignored: if the NPC is still busy (a Game Master scene, a reaction) after
	// 1.5 s, the answer to the player goes ahead anyway; the scene stops at its next line
	s := currentWorld()
	if s == nil {
		return
	}
	p, ok := s.ped(speaker)
	if !ok || p.Dead {
		return
	}
	// only NPCs near the player make AI lines (no API calls, no voices from down the block)
	if s.distToPlayer(p) > nearbyR()+3 && !(chain == 0 && target == "player" && pickedRecently(speaker)) {
		docWrite("turn", fmt.Sprintf("%s is %.0f m away (nearby is %.0f m): no line", npcName(speaker), s.distToPlayer(p), nearbyR()))
		return
	}
	n := npcSnapshot(speaker)
	c := C()
	// (2.0.6) down and barely conscious: no words, only a groan (no AI call)
	if unconscious(p) {
		g := groanLine()
		addHistory(speaker, n.Name, g)
		publish("speech", n.Name, g, map[string]any{"unconscious": true})
		// (2.1.31) not voiced any more (a text-to-speech call for a groan was expensive): the feed shows it, that's all
		return
	}
	if chain == 0 && target == "player" {
		bridgeLine(n, p, s) // (1.16) a real game line while the AI reply is made
	}
	var acts []*ActionDef
	if c.ActionsEnabled {
		acts = actionsForTarget(eligibleActions(s, n), speaker, target)
	}
	embedded := c.EmbeddedActions && len(acts) > 0
	combat := p.Combat || p.Shoot || p.Flee || s.Player.Shooting || (n.Police && s.Player.Wanted > 0)
	onPhone := target == "phone"
	selfTalk := target == "self" || onPhone
	targetName := npcName(target)
	if onPhone {
		targetName = "the person on the other end of your phone call"
	} else if selfTalk {
		targetName = "yourself"
	} else if target == "player" && !awareOfPlayer(speaker) {
		targetName = unseenPlayerLabel(speaker)
	}
	// SkyrimNet's conversation package: out of combat, the speaker stops, faces and briefly follows who
	// they talk to (and an NPC listener does the same); removed after enough idle time.
	if selfTalk || inRide(speaker) || inRide(target) {
		// muttering to themselves, or a ride going on (the driver at the wheel, a passenger on the way to the car):
		// they keep doing what they do
	} else if !combat {
		applyTalkPackage(speaker, target)
		if target != "player" {
			applyTalkPackage(target, speaker)
		}
	} else if target == "player" {
		sendCmd("ACT", "face", speaker, noID, "")
	}
	scene, at := sceneDescription()
	if scene != "" && time.Since(at) > 3*time.Minute {
		scene = ""
	}
	items := strings.Join(n.Items, ", ")
	if items == "" {
		items = "nothing much"
	}
	var recalled []Recalled
	if !combat {
		recalled = recallMemories(speaker, trigger, c.MemoryMaxRecall) // (1.16.2) skipped in a fight: quick lines
	}
	lately := latelyFor(speaker, recalled, 2) // (2.1.12) also in a fight; (2.1.24) 2, as background
	data := map[string]any{
		"NpcID": speaker, "Name": n.Name, "TargetName": targetName, "TargetID": target, "IsMan": n.Male, "IsWoman": !n.Male,
		"Job": n.Occupation,
		"Bio": bioTextFor(n, trigger), "Police": n.Police, "Combat": combat, "PersistentMemories": persistentMemories(speaker), // (2.1.58) rotated
		"Items": items, "Cash": p.Cash, "Bucked": n.Bucked, "PlayerItems": strings.Join(c.PlayerItems, ", "),
		"World": worldContext(s), "Scene": scene, "Nearby": nearbyText(s, speaker, 6),
		"Events": eventLines(fsFoldEvents(speaker, recentEvents(speaker, 6))), "Since": sinceLastSpoke(speaker, 5), "Recalled": recalled, "Lately": lately,
		"Location": locationOf(speaker).Text(), "Group": n.Group, "GroupMeaning": groupText(n.Group), "Relations": relationText(speaker),
		"Identity": strings.TrimSpace(identityText(n) + "\n" + workplaceNote(n)), "SpeechStyle": speechStyleFor(n, speaker), "Manner": mannerFor(n, speaker), "PlayerBio": playerBioFor(speaker), "PhoneNumbers": numbersText(n), "FriendOfFriend": friendOfFriendNote(n), "TalkStyle": talkStyle(n), "TraitsLens": traitsLens(n, 12), "Happenings": happeningsFor(speaker, 2*time.Minute), "Shelter": weatherShelter(p), "SceneItems": sceneItemsFor(speaker), "LocalThings": localThingsText(speaker), "PluginContext": promptExtras(n, speaker, target),
		"Packages": packageText(speaker), "Trigger": trigger, "Knowledge": knowledgeFor(speaker, trigger+" "+scene), "Emotes": c.Emotes, "EmbeddedActions": embedded,
		"Actions": "", "ActionNames": "", "SpeechTurn": turn.vars(), "FightSides": fightSides(s, speaker),
		"ThoughtsOn": thoughtRoll(), "RecentThoughts": thoughtsText(speaker, thoughtsKept()), "SelfNow": selfNow(p) + map[bool]string{true: "; waiting here for " + playerName() + " (they told you to wait; ComeAlong when they call you or come back)", false: ""}[n.Waiting] + detourNote(n) + companionNote(n),
		"Familiarity": familiarityText(speaker, target), "PlaceMood": placeMood(p), "TalkingToSelf": selfTalk && !onPhone, "OnPhone": onPhone,
		"Today": todayText(s), "Usual": scheduleText(n, s), "Unfamiliar": unfamiliarText(n, p), "TargetPublic": targetPublicText(speaker, target), "CarsAround": carsAroundText(speaker),
	}
	if !c.Thoughts {
		data["RecentThoughts"] = []string{}
	}
	{ // (2.1.29) names of people they don't know become their look; where the people in what just happened are now
		evs := recentEvents(speaker, 6)
		var actors []string
		for _, e := range evs {
			actors = append(actors, e.Actors...)
		}
		mask := npcNameMasker(s, speaker, actors...)
		maskNPCNamesIn(data, mask, "Events", "Happenings")
		if v, ok := data["Since"].(string); ok {
			data["Since"] = maskSpeakerLabels(v, mask)
		}
		if v, ok := data["Trigger"].(string); ok {
			data["Trigger"] = maskOutsideQuotes(v, mask)
		}
		if combat { // (2.1.31) the facts of the fight, so the line doesn't invent who started it
			if f := combatFacts(s, speaker); f != "" {
				if pc, ok := data["PluginContext"].([]string); ok {
					data["PluginContext"] = append(pc, "Facts of your fight: "+f)
				}
			}
		}
		if note := eventPresenceNote(s, speaker, evs, mask); note != "" {
			if pc, ok := data["PluginContext"].([]string); ok {
				data["PluginContext"] = append(pc, note)
			}
		}
		if pc, ok := data["PluginContext"].([]string); ok { // (2.1.32) he or she, for everyone in the prompt
			data["PluginContext"] = append(pc, pronounNote(s, speaker, append(actors, target), mask))
		}
		if pc, ok := data["PluginContext"].([]string); ok && speaker != "player" { // (2.1.45) nobody talked about behind their back in front of them
			if note := earshotNote(s, []string{speaker}, target); note != "" {
				data["PluginContext"] = append(pc, note)
			}
		}
	}
	if pc, ok := data["PluginContext"].([]string); ok { // (2.0.10) how they like to be talked to, rapport, contact
		data["PluginContext"] = append(pc, rapportNote(n, speaker, target, trigger)...)
	}
	if speaker != "" && speaker != "player" { // (2.1.41) the rest of the prompt too: fight facts, notes, who's
		// around and who they're talking to. A stranger's name (an enemy, a cop, someone across the street)
		// becomes their look everywhere, not only in the events (2.1.29); words someone said stay as heard.
		m2 := npcNameMasker(s, speaker, target)
		if pc, ok := data["PluginContext"].([]string); ok {
			cp := make([]string, len(pc))
			for i, t := range pc {
				cp[i] = maskOutsideQuotes(t, m2)
			}
			data["PluginContext"] = cp
		}
		for _, k := range []string{"FightSides", "Nearby", "TargetName", "Lately", "Relations"} {
			if v, ok := data[k].(string); ok {
				data[k] = maskOutsideQuotes(v, m2)
			}
		}
	}
	if embedded {
		data["Actions"] = actionListText(acts, speaker)
		data["ActionNames"] = actionNames(acts)
	}
	role := "default"
	if combat && !(n.Following || n.Guard || p.Follower || p.Guard) {
		role = "combat" // (2.0.34) companions keep their usual model in a fight: they know you, and say new things
	}
	thinking(speaker, true)
	reply, err := chat(role, withLang(maskPlayerName(speaker, dialogueMessages(n, data))), n.Name)
	thinking(speaker, false)
	if err != nil {
		notify("ViceNet AI error: " + truncate(err.Error(), 160))
		publish("system", "", "AI error: "+err.Error(), nil)
		return
	}
	if turn.Cancelled() {
		docWrite("turn", n.Name+"'s line was replaced by a more urgent one before it was spoken")
		return
	}
	reply, thought := splitThought(reply)
	reply, vibe, hasVibe := splitVibe(reply) // (2.0.10) how the player's line landed (never spoken)
	reply, tone := splitTone(reply)
	reply, emote := splitEmote(reply)
	speech, action, params := splitAction(reply)
	if !embedded {
		action, params = "", nil
	}
	if strings.Contains(strings.ToUpper(speech), "[QUIET]") { // (2.0.50) chose to say nothing (GoOver's arrival)
		speech = ""
	}
	if speech == "" {
		keepThought(speaker, thought, "", target) // thought it, said nothing
		return
	}
	// (1.23) guardrail: no repeating themselves or what was just said around them
	if prev := repeatOf(n, speaker, speech); prev != "" && combat {
		// (2.0.34) mid-fight there's no time to ask again: a repeated line just isn't said
		docWrite("guardrail", n.Name+" would have repeated (in a fight): "+speech)
		keepThought(speaker, thought, "", target)
		if embedded && action != "" {
			runActionLLM(s, n, action, params)
		}
		return
	} else if prev != "" {
		msgs := dialogueMessages(n, data)
		msgs = append(msgs, Msg{Role: "assistant", Content: speech}, Msg{Role: "user", Content: "That repeats \"" + truncate(prev, 120) + "\", which was already said. Say something new instead (same format), or answer NOTHING if there's nothing new to say."})
		if again, err := chat(role, withLang(maskPlayerName(speaker, msgs)), n.Name); err == nil {
			again, _ = splitThought(again)
			again, _, _ = splitVibe(again)
			again, t2 := splitTone(again)
			again, _ = splitEmote(again)
			s2, a2, p2 := splitAction(again)
			if strings.EqualFold(strings.TrimSpace(s2), "nothing") || s2 == "" || repeatOf(n, speaker, s2) != "" {
				docWrite("guardrail", n.Name+" would have repeated: "+speech)
				keepThought(speaker, thought, "", target)
				return
			}
			speech, tone = s2, firstNonEmpty(t2, tone)
			if embedded && a2 != "" {
				action, params = a2, p2
			}
		} else {
			return
		}
	}
	if !combat && c.DialectPass {
		speech = dialectPass(n, speaker, speech, tone)
	}
	speech = varyOpener(n, tameSpanish(n, tameFillers(n, speech)))
	speech = stripSpokenNumber(n, speech, action) // (2.0.61) numbers only through the contact actions
	written := speech                             // with every beat still in it
	speech = capRoleplay(n, speech)               // (1.31) balanced asterisks; a beat only now and then
	if strings.TrimSpace(speech) == "" {
		return
	}
	vol := volumeOf(tone, selfTalk)
	if onPhone && vol != "shout" {
		vol = "phone"
	}
	if vol == "shout" && !strings.HasSuffix(speech, "!") {
		speech = strings.TrimRight(speech, ".?, ") + "!"
	}
	keepThought(speaker, thought, speech, target)
	addHistory(speaker, n.Name, speech)
	noteWordsUsed(speaker, speech) // (2.0.6) words everyone's using
	go seedHotWordMemories()
	tgtID := target
	if target == "player" {
		tgtID = "player"
		noteAskedPlayer(speaker, speech) // (2.0.16)
	} else if !selfTalk {
		addHistory(target, n.Name, speech)
	}
	addDialogue(speaker, tgtID, speech, "ai", false, "")
	if hasVibe && target == "player" && !combat {
		go applyVibe(speaker, n, vibe) // (2.0.10) rapport moves for real
	}
	publish("speech", n.Name+" → "+targetName, speech, map[string]any{"tone": toneOf(tone).Name, "volume": vol, "call": lastCallFor(n.Name)})
	if prev := echoesOther(speaker, speech); prev != "" { // (2.1.53) only backing up what someone else said
		docWrite("guardrail", n.Name+" would only have agreed with \""+truncate(prev, 60)+"\" ("+truncate(speech, 60)+"): not said")
		keepThought(speaker, thought, "", target)
		return
	}
	if prev := tooLikeOthers(speaker, speech); prev != "" { // (2.1.53) the same answer someone just gave
		docWrite("guardrail", n.Name+" would have said much the same as was just said ("+truncate(prev, 60)+"): stayed quiet")
		keepThought(speaker, thought, "", target)
		return
	}
	u := sayToneV(speaker, n.Name, speech, tone, n, vol)
	if vol == "shout" {
		go shoutHeard(speaker, target, speech)
	} else if selfTalk && !onPhone {
		go selfTalkHeard(speaker, speech)
	}
	if onPhone && c.Emotes && !p.Veh {
		go playEmote(speaker, n.Name, speech, "phone", n.Male, time.Duration(2500+70*len(speech))*time.Millisecond)
	}
	go updateMood(speaker, n.Name, speech, tone)
	if emote != "" && c.Emotes {
		go playEmote(speaker, n.Name, speech, emote, n.Male, time.Duration(2500+70*len(speech))*time.Millisecond)
	}
	if !embedded && c.ActionsEnabled && len(acts) > 0 {
		action, params = selectAction(n, trigger, speech, acts)
	}
	// (2.1.28) you asked for their number and they said it out loud: that IS giving it (the AI often skipped the
	// action and only spoke the digits). The number they said becomes theirs.
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && playerAskedNumber() && !hasContact(speaker) && spokenNumberRe.MatchString(speech) && !soundsLikeDecline(speech) {
		if d := phoneDigits(speech); len(d) == 7 || len(d) == 10 {
			if len(d) == 7 {
				d = areaCodeFor(n) + d
			}
			num := formatPhone(d)
			if _, taken := npcByPhone(num); !taken {
				withNPC(n.Key, func(x *NPC) { x.Phone = num })
			}
		}
		action, params = "GiveContactToPlayer", map[string]string{"_forced": "1"}
		docWrite("action", n.Name+" said their number out loud, so GiveContactToPlayer runs")
	}
	// (2.1.45) you held your gun out ("take this gun", "here, this is yours") and they took it in words: that IS
	// AcceptItemFromPlayer (the AI often only narrated "*takes it*" and skipped the action, so nothing moved)
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && actionEnabled("AcceptItemFromPlayer") {
		if item, ok := takesPlayersGun(trigger, speech); ok {
			action, params = "AcceptItemFromPlayer", map[string]string{"item": item}
			docWrite("action", n.Name+" took the gun you held out (\""+truncate(speech, 60)+"\"), so AcceptItemFromPlayer runs")
		}
	}
	// (2.1.61) you offered them a job: the hiring form opens, whatever they said back (questions about the pay, the
	// hours, what the work is: those get answered while you fill it in, and Deny is always there). The AI kept
	// asking question after question instead of choosing HireNPC. Once per person every 3 minutes.
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && !combat && isJobOffer(trigger) && hireOfferNew(n.Key) {
		for _, x := range acts {
			if x.Name == "HireNPC" {
				action, params = "HireNPC", map[string]string{}
				docWrite("action", n.Name+": you offered them a job (\""+truncate(trigger, 60)+"\"), so the hiring form opens")
			}
		}
	}
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && agreesToComeAlong(n, p, trigger, speech) {
		action, params = "FollowPlayer", map[string]string{} // (1.27) "okay, lead the way" is a yes to following
	}
	if (action == "" || strings.EqualFold(action, "NONE")) && target == "player" && !onPhone && !selfTalk && !combat {
		if an := pairedFromLine(trigger, written); an != "" { // you kissed them and they kissed back, in words only
			for _, x := range acts {
				if x.Name == "PairedAnimWithPlayer" {
					docWrite("paired", n.Name+" does it in their line without an ACTION: "+an)
					action, params = x.Name, map[string]string{"anim": an}
				}
			}
		}
	}
	// (2.0.6) a meet/visit/ride/plan action shouldn't fire on a line that's actually turning it down
	meetActs := map[string]bool{"meetplayer": true, "visitplayer": true, "pickupplayer": true, "planmeetup": true}
	if action != "" && meetActs[strings.ToLower(action)] && soundsLikeDecline(speech) {
		docWrite("action", n.Name+" declined (\""+truncate(speech, 80)+"\"), so "+action+" was skipped")
		action, params = "", nil
	}
	if action != "" && !strings.EqualFold(action, "NONE") {
		go func() {
			// Act as the line starts, not before the NPC has spoken.
			select {
			case <-u.started:
			case <-time.After(20 * time.Second):
			}
			runActionLLM(currentWorld(), npcSnapshot(speaker), action, params)
			// (2.1.37) Action scaffolding (off by default): one line can run more than one action. The extra
			// ones come from a second action_evaluation call after the line, never embedded in the reply.
			if cc := C(); cc.ActionScaffold && cc.ActionsEnabled && cc.ActionScaffoldMax > 1 && len(acts) > 1 {
				more := scaffoldActions(npcSnapshot(speaker), trigger, speech, action, acts, cc.ActionScaffoldMax-1)
				for _, m := range more {
					time.Sleep(1200 * time.Millisecond) // one after the other, in the order they happen
					runActionLLM(currentWorld(), npcSnapshot(speaker), m.name, m.params)
				}
			}
		}()
	}
	// Someone else may chime in (SkyrimNet's dialogue_speaker_selector). A whisper is only for who it was said
	// to; muttering to yourself gets no answer (selfTalkHeard may have someone remark on it).
	if vol == "whisper" || selfTalk {
		if vol == "whisper" && target != "player" && !selfTalk && chain < c.SpeakerFollowUps {
			go requestSpeak(P4Continuation, "", speech, chain+1, func(t *SpeechTurn) {
				npcRespondT(target, speaker, fmt.Sprintf("%s just whispered to you: \"%s\"", n.Name, speech), chain+1, t)
			})
		}
		return
	}
	if chain < c.SpeakerFollowUps {
		go func() {
			requestSpeak(P4Continuation, "", speech, chain+1, func(t *SpeechTurn) { nextSpeakerT(speaker, tgtID, speech, chain+1, t) })
		}()
	}
}

func selectAction(n NPC, trigger, reply string, acts []*ActionDef) (string, map[string]string) {
	out, err := chat("action_evaluation", []Msg{{Role: "user", Content: renderPrompt("action_select.tmpl", map[string]any{
		"NpcID": n.ID, "Persona": describePersona(n), "Name": n.Name, "Trigger": trigger, "Reply": reply, "Actions": actionListText(acts, n.ID),
	})}}, n.Name)
	if err != nil {
		return "", nil
	}
	out = strings.Trim(strings.TrimSpace(out), "`*. ")
	_, a, p := splitAction("ACTION: " + out)
	if a == "" {
		f := strings.Fields(out)
		if len(f) > 0 {
			a = strings.Trim(f[0], "`*.")
		}
	}
	return a, p
}

type scaffAct struct {
	name   string
	params map[string]string
}

// scaffoldActions (2.1.37): the other actions (at most max) the same line also carries out, besides first.
func scaffoldActions(n NPC, trigger, reply, first string, acts []*ActionDef, max int) []scaffAct {
	if max <= 0 || !roleUsable("action_evaluation") {
		return nil
	}
	out, err := chat("action_evaluation", []Msg{{Role: "user", Content: renderPrompt("action_scaffold.tmpl", map[string]any{
		"NpcID": n.ID, "Persona": describePersona(n), "Name": n.Name, "Trigger": trigger, "Reply": reply,
		"FirstAction": first, "More": max, "Actions": actionListText(acts, n.ID),
	})}}, n.Name)
	if err != nil {
		return nil
	}
	known := map[string]string{}
	for _, a := range acts {
		known[strings.ToLower(a.Name)] = a.Name
	}
	seen := map[string]bool{strings.ToLower(first): true}
	var res []scaffAct
	for _, line := range strings.Split(out, "\n") {
		line = strings.Trim(strings.TrimSpace(line), "`*.-•0123456789) ")
		if line == "" {
			continue
		}
		_, a, p := splitAction("ACTION: " + line)
		if a == "" {
			if f := strings.Fields(line); len(f) > 0 {
				a = strings.Trim(f[0], "`*.:")
			}
		}
		name, ok := known[strings.ToLower(a)]
		if !ok || seen[strings.ToLower(name)] {
			continue // NONE, an unknown name, or a repeat
		}
		if strings.EqualFold(name, "PerformActivity") {
			continue // (2.1.42) a gesture: the line's *roleplay* shows it already; 6 of your 8 extras were these
		}
		seen[strings.ToLower(name)] = true
		if p == nil {
			p = map[string]string{}
		}
		res = append(res, scaffAct{name, p})
		if len(res) >= max {
			break
		}
	}
	if len(res) > 0 {
		var names []string
		for _, r := range res {
			names = append(names, r.name)
		}
		docWrite("action", n.Name+": the same line also does "+strings.Join(names, ", ")+" (action scaffolding)")
	}
	return res
}

// nextSpeaker: after a line, the Decisions LLM picks whether someone else speaks, and to whom.
func nextSpeaker(lastSpeaker, lastTarget, line string, chain int) {
	nextSpeakerT(lastSpeaker, lastTarget, line, chain, nil)
}

func nextSpeakerT(lastSpeaker, lastTarget, line string, chain int, turn *SpeechTurn) {
	if !decisionsUsable() && !roleUsable("meta") {
		return
	}
	s := currentWorld()
	cands := earshot(s, 8, lastSpeaker)
	if len(cands) == 0 {
		return
	}
	// (1.17) only people who could hear it (not shut in a car or in another building), closest to the speaker first
	if sp, ok := s.ped(lastSpeaker); ok {
		var heard []Ped
		for _, p := range cands {
			if p.ID == lastTarget || !isolatedFromPed(p, sp) {
				heard = append(heard, p)
			}
		}
		cands = heard
		// (2.0.13) the speaker's company first, people on another floor last, then closest
		rank := func(p Ped) float64 {
			d := pedDist(p, sp)
			if isTogether(p.ID, lastSpeaker) {
				d -= 100
			}
			if otherFloorPed(p, sp) {
				d += 500
			}
			return d
		}
		sort.SliceStable(cands, func(i, j int) bool { return rank(cands[i]) < rank(cands[j]) })
		if len(cands) == 0 {
			return
		}
	}
	// (1.13) Who answers an NPC's line is decided like who answers the player's: the one it was said to (or the
	// one the speaker faces, or names) answers; others don't jump in unless named or they're the player's
	// companions with a reason (the decision model, below, with only those candidates).
	low := strings.ToLower(line)
	named := func(p Ped) bool {
		first := strings.ToLower(strings.Fields(npcName(p.ID) + " x")[0])
		return len(first) > 2 && first != "someone" && strings.Contains(low, first)
	}
	addressed := ""
	if lastTarget != "" && lastTarget != "player" {
		addressed = lastTarget
	} else if lastTarget == "" {
		addressed = npcFacing(s, lastSpeaker, 4.5)
	}
	if addressed != "" {
		for _, p := range cands {
			if p.ID == addressed {
				trig := fmt.Sprintf("%s just said to you: \"%s\"", npcName(lastSpeaker), line)
				docWrite("decision", fmt.Sprintf("after %q: %s answers (it was said to them)", truncate(line, 60), npcName(p.ID)))
				npcRespondT(p.ID, lastSpeaker, trig, chain, turn)
				return
			}
		}
	}
	// (1.17) who might chime in: named, the player's companions, and people who know the speaker (the better they
	// know them, the likelier); a stranger only now and then, more in chatty places, and only right next to them.
	var keep []Ped
	sp, _ := s.ped(lastSpeaker)
	for _, p := range cands {
		f := familiarity(p.ID, lastSpeaker)
		far := sp.ID != "" && otherFloorPed(p, sp) // (2.0.13) another floor: rarely joins in
		with := sp.ID != "" && isTogether(p.ID, lastSpeaker)
		switch {
		case named(p):
			keep = append(keep, p)
		case p.Follower || p.Guard:
			// (2.1.41) companions chimed in on almost every line ("Oh, you're carrying a gun" → "Yeah, he's
			// carrying a gun"): now only sometimes, and never twice in a chain
			if chain == 0 && rand.Float64() < map[bool]float64{true: 0.25, false: 0.5}[lastTarget == "player"] {
				keep = append(keep, p)
			}
		case with && lastTarget == "player" && rand.Float64() < 0.3:
			keep = append(keep, p) // (2.0.13) their company sometimes chimes in, even on a line to the player
		case lastTarget == "player":
			// (1.13) a line said to the player is theirs: bystanders don't jump in
		case with && rand.Float64() < 0.8:
			keep = append(keep, p) // (2.0.13) the people they're with come first and usually react
		case far && rand.Float64() > 0.15:
			// on another floor: usually they don't
		case f >= 0.5 && rand.Float64() < 0.35+0.6*f:
			keep = append(keep, p)
		case sp.ID != "" && pedDist(p, sp) < 4 && rand.Float64() < 0.08*chattiness(p):
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		return // said to the player (or nobody in particular): bystanders stay out of it
	}
	cands = keep
	state := map[string]any{"location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior), "player": playerName() + ": " + playerText(s),
		"recent_dialogue": recentDialogueState(10), "last_exchange": lastExchangeText()}
	cs := map[string]any{}
	crit := map[string]string{}
	type pair struct{ speaker, target string }
	keys := map[string]pair{}
	for i, p := range cands {
		prof := shortProfile(p, s)
		cs[fmt.Sprintf("c%d", i+1)] = prof
		k := fmt.Sprintf("s%d_tplayer", i+1)
		crit[k] = fmt.Sprintf("%s speaks to the player, %s", prof["name"], playerName())
		keys[k] = pair{p.ID, "player"}
		if lastSpeaker != "player" {
			k2 := fmt.Sprintf("s%d_tlast", i+1)
			crit[k2] = fmt.Sprintf("%s speaks to %s", prof["name"], npcName(lastSpeaker))
			keys[k2] = pair{p.ID, lastSpeaker}
		}
	}
	state["candidates"] = cs
	crit["none"] = "No one speaks: nobody has a concrete reason to, or the exchange has run its course."
	choice, err := decideOrMeta("speaker", state, DecisionQuestion{Type: "choice", Criteria: crit,
		Instructions: renderPrompt("decision_speaker.tmpl", map[string]any{"Player": playerName(), "Strictness": C().SpeakerStrictness, "Depth": chain}) +
			" Candidates are listed closest to the speaker first (c1 is closest): with equal reasons, the closer one speaks." +
			" Someone only speaks if they ADD something: an answer to a question put to them, a different opinion, a fact only they know, a real reaction of their own." +
			" Agreeing, echoing or repeating what was just said (\"yeah, he's carrying a gun\" after \"you're carrying a gun\") is never a reason: then the answer is none. When in doubt, none."}, "next speaker")
	if err != nil {
		choice = "none" // (2.1.41) no decision: nobody chimes in (was: the closest one did)
	}
	if choice == "none" {
		return
	}
	pr, ok := keys[choice]
	if !ok {
		return
	}
	docWrite("decision", fmt.Sprintf("after %q: %s speaks to %s", truncate(line, 60), npcName(pr.speaker), npcName(pr.target)))
	trigger := fmt.Sprintf("%s just said: \"%s\"", npcName(lastSpeaker), line)
	if pr.target != "player" {
		trigger = fmt.Sprintf("%s just said to %s: \"%s\". You answer %s.", npcName(lastSpeaker), npcName(lastTarget), line, npcName(pr.target))
	}
	npcRespondT(pr.speaker, pr.target, trigger, chain, turn)
}

// ---------------------------------------------------------------- narration and reactions

func narrate(e Event) {
	s := currentWorld()
	scene, _ := sceneDescription()
	line, err := chatL("default", []Msg{{Role: "user", Content: renderPrompt("narration.tmpl", map[string]any{
		"Setting": renderPrompt("setting.tmpl", nil), "World": worldContext(s), "Scene": scene, "Event": e.Text, "Events": eventLines(recentEvents("", 5)),
	})}}, "Narrator")
	if err != nil || strings.TrimSpace(line) == "" {
		return
	}
	line = cleanSpeech(line)
	publish("narration", "Narrator", line, map[string]any{"event": e.Text})
	docDialogue("[narration] " + line)
	if C().NarrationSpoken {
		sayNarrator(line)
	} else {
		showSubtitle("", line, 0x9FD8FFFF)
	}
}

func witnessReact(e Event) {
	s := currentWorld()
	if s == nil {
		return
	}
	fightOn := s.Player.Combat || combatActive("player")
	var best Ped
	bd := 1e9
	for _, id := range e.Witnesses {
		p, ok := s.ped(id)
		if !ok || p.Dead || (p.Veh && e.Importance < 3) {
			continue
		}
		skip := false
		for _, a := range e.Actors {
			if a == id {
				skip = true
			}
		}
		if skip {
			continue
		}
		// (2.1.5) fighters and (in a fight) companions don't comment on what they see: the fight reactions do that
		if combatActive(id) || (fightOn && isCompanionID(id)) {
			continue
		}
		// (1.17) the one closest to where it happened reacts (and who the player can hear)
		if s.distToPlayer(p) >= nearbyR() {
			continue
		}
		d := s.distToPlayer(p)
		if e.X != 0 || e.Y != 0 {
			d = dist(p.X, p.Y, p.Z, e.X, e.Y, e.Z)
		}
		if d < bd {
			best, bd = p, d
		}
	}
	if bd >= 1e9 || !claim(best.ID) {
		return
	}
	defer release(best.ID)
	reactAs(s, best, e.Text, false)
}

// reactAs (2.0.66): best says one short line reacting to what happened (the witness reaction; a fighter's own
// reaction to their fight with fight = true: the combat model, never the dialogue one). The caller holds claim.
func reactAs(s *Snapshot, best Ped, eventText string, fight bool) {
	if visitorHolding(best.ID, "") {
		return
	}
	if !fight && (best.Follower || best.Guard) && unpromptedHeld(best.ID, "reaction") { // (2.1.55)
		return
	}
	getNPC(best.ID)
	n := npcSnapshot(best.ID)
	scene, _ := sceneDescription()
	role := "default"
	if (fight || best.Combat || best.Flee || s.Player.Shooting) && !(n.Following || n.Guard || best.Follower || best.Guard) {
		role = "combat" // (2.0.34) not for companions
	} else if fight && companionInFight(best.ID) {
		role = "combat" // (2.1.5) a companion in a fight: the quick combat model, one short line
	}
	c := C()
	var acts []*ActionDef
	if c.ActionsEnabled && c.EmbeddedActions {
		acts = eligibleActions(s, n)
	}
	rd := map[string]any{
		"NpcID": best.ID, "Setting": renderPrompt("setting.tmpl", nil), "Name": n.Name, "Bio": bioText(n), "World": worldContext(s), "Scene": scene, "Event": reactEventText(s, best.ID, eventText),
		"ThoughtsOn": thoughtRoll(), "SelfNow": selfNow(best), "TraitsLens": traitsLens(n, 12), "TalkStyle": talkStyle(n), "SpeechStyle": speechStyleFor(n, best.ID), "Manner": mannerFor(n, best.ID), "Actions": "", "ActionNames": "",
	}
	if len(acts) > 0 {
		rd["Actions"], rd["ActionNames"] = actionListText(acts, best.ID), actionNames(acts)
	}
	line, err := chat(role, withLang(maskPlayerName(best.ID, []Msg{{Role: "user", Content: renderPrompt("reaction.tmpl", rd)}})), n.Name)
	if err != nil {
		return
	}
	line, thought := splitThought(line)
	line, tone := splitTone(line)
	line, action, params := splitAction(line)
	if len(acts) == 0 {
		action = ""
	}
	if line == "" {
		keepThought(best.ID, thought, "", "")
		if action != "" {
			runActionLLM(s, n, action, params)
		}
		return
	}
	if prev := echoesOther(best.ID, line); prev != "" { // (2.1.53) only backing up what someone else said
		docWrite("guardrail", n.Name+" would only have agreed with \""+truncate(prev, 60)+"\" (reaction): not said")
		keepThought(best.ID, thought, "", "")
		return
	}
	if prev := repeatOf(n, best.ID, line); prev != "" { // (2.0.34) no saying the same thing again
		docWrite("guardrail", n.Name+" would have repeated (reaction): "+line)
		keepThought(best.ID, thought, "", "")
		return
	}
	if role != "combat" && c.DialectPass {
		line = dialectPass(n, best.ID, line, tone)
	}
	keepThought(best.ID, thought, line, "")
	addHistory(best.ID, n.Name, line)
	addDialogue(best.ID, "", line, "reaction", false, "")
	publish("speech", n.Name, line, map[string]any{"reaction_to": eventText, "call": lastCallFor(n.Name)})
	u := sayTone(best.ID, n.Name, line, tone, n)
	if volumeOf(tone, false) == "shout" {
		go shoutHeard(best.ID, "", line)
	}
	if action != "" && !strings.EqualFold(action, "NONE") {
		go func() {
			select {
			case <-u.started:
			case <-time.After(20 * time.Second):
			}
			runActionLLM(currentWorld(), npcSnapshot(best.ID), action, params)
		}()
	}
}

// thinking: nothing on screen any more (1.5): the reply just comes. Kept for the Live Feed.
func thinking(id string, on bool) {}

// ---------------------------------------------------------------- SkyrimNet cache layout

var (
	anchorMu sync.Mutex
	anchors  = map[string]int{} // NPC key -> first history line in the cached block
)

// dialogueMessages builds the prompt in SkyrimNet's cache-friendly order: the stable system message
// (identity, profile, guidelines) [cache], the append-only conversation history [cache], then the dynamic
// user message (scene, events, memories recalled, said since you last spoke, task).
func dialogueMessages(n NPC, data map[string]any) []Msg {
	if _, ok := data["voice_lines"]; !ok {
		data["voice_lines"] = voiceLines(n, 6)
	}
	msgs := []Msg{{Role: "system", Content: renderPrompt("dialogue_system", data), Cache: true}}
	hist := n.History
	anchorMu.Lock()
	a := anchors[n.Key]
	if a > len(hist) || len(hist)-a > 40 {
		// the block only ever grows; when it gets long, start a new one (one cache miss)
		a = max(0, len(hist)-16)
		anchors[n.Key] = a
	}
	anchorMu.Unlock()
	if block := hist[a:]; len(block) > 0 {
		var lines []any
		for _, l := range block {
			lines = append(lines, map[string]any{"time": l.Time.Format("Jan 2 15:04"), "speaker": l.Speaker, "text": l.Text})
		}
		d2 := map[string]any{}
		for k, v := range data {
			d2[k] = v
		}
		d2["Lines"] = lines
		msgs = append(msgs, Msg{Role: "user", Content: renderPrompt("dialogue_history", d2), Cache: true})
		msgs = append(msgs, Msg{Role: "assistant", Content: "(I remember all of that.)"})
	}
	msgs = append(msgs, Msg{Role: "user", Content: renderPrompt("dialogue_user", data)})
	if !C().PromptCaching {
		for i := range msgs {
			msgs[i].Cache = false
		}
	}
	return msgs
}

// sinceLastSpoke: SkyrimNet's "Said and done since you last spoke" (newest max lines heard since the
// NPC's own last line).
func sinceLastSpoke(id string, max int) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	x, y, z := s.Player.X, s.Player.Y, s.Player.Z
	if p, ok := s.ped(id); ok {
		x, y, z = p.X, p.Y, p.Z
	}
	lines := heardAround(x, y, z, 40, 10*time.Minute)
	var since []DLine
	for _, d := range lines {
		if d.SpeakerID == id {
			since = since[:0]
			continue
		}
		since = append(since, d)
	}
	if len(since) > max {
		since = since[len(since)-max:]
	}
	if len(since) == 0 {
		return ""
	}
	return dialogueText(since)
}

// identityText: the structured part of a persistent NPC's bio (name, date of birth, look).
func identityText(n NPC) string {
	if n.VNID == "" && n.DOB == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s", n.Name)
	if n.Nickname != "" {
		fmt.Fprintf(&b, " (people call you %s)", n.Nickname)
	}
	if t, err := time.Parse("2006-01-02", n.DOB); err == nil {
		fmt.Fprintf(&b, ", born %s (%d years old)", t.Format("January 2, 2006"), n.Age)
	}
	b.WriteString(".")
	ap := n.Appearance
	if n.OutfitDesc != "" {
		ap.Clothing = "" // (2.0.86) said below from the outfit they actually have on
	}
	if a := appearanceText(ap); a != "not seen up close yet" {
		b.WriteString(" You look like this: " + a + ".")
	}
	if w := wearingText(n); w != "" {
		b.WriteString(" " + w)
	}
	return b.String()
}

// wearingText (2.0.86): what they have on right now, so they know it (and can talk about it, or about yours):
// the outfit kept with them (described from the game by the Vision model), else what Omnisight saw them in.
func wearingText(n NPC) string {
	st := ""
	if t := statusTagOf(n.ID); t != "" {
		st = " Right now: " + t + "." // (statustags.go) a mod's status on them: they know it too
	}
	return strings.TrimSpace(wearingText0(n) + st)
}

func wearingText0(n NPC) string {
	w := wornNames(n.Key) // (2.1.28) the game's own pieces first
	if w == "" {
		w = strings.TrimSpace(n.OutfitDesc)
	}
	if w == "" {
		w = strings.TrimSpace(n.Appearance.Clothing)
	}
	if w == "" || strings.EqualFold(w, "none") {
		return ""
	}
	return "Right now you're wearing: " + strings.TrimSuffix(w, ".") + ". You know what you have on (and why you picked it)."
}

// npcFacing: the person an NPC is facing (within maxD m, within ~35 degrees), "" if nobody.
func npcFacing(s *Snapshot, id string, maxD float64) string {
	if s == nil {
		return ""
	}
	me, ok := s.ped(id)
	if !ok {
		return ""
	}
	h := me.H * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	best, bd := "", maxD
	for _, p := range s.Peds {
		if p.ID == id || p.Dead || !p.Human {
			continue
		}
		dx, dy := p.X-me.X, p.Y-me.Y
		d := math.Hypot(dx, dy)
		if d < 0.3 || d > bd {
			continue
		}
		if (dx*fx+dy*fy)/d > math.Cos(35*math.Pi/180) {
			best, bd = p.ID, d
		}
	}
	return best
}

// detourNote (1.22): a follower off on their own for a bit.
func detourNote(n NPC) string {
	if n.DetourUntil.IsZero() || time.Now().After(n.DetourUntil) {
		return ""
	}
	return fmt.Sprintf("; you stepped away from %s for a minute to do something nearby, you'll be back with them in about %d s. They wait for you: that's normal, no tension or guilt about it, and once it's done it's done (don't do it again)", playerName(), int(time.Until(n.DetourUntil).Seconds())+1)
}

// companionNote (1.23): what being someone's companion means.
func companionNote(n NPC) string {
	if !n.Following && !n.Guard {
		return ""
	}
	// (2.0.68) spending time together is the point: no pushing food, errands or the next place on them
	return "; you're " + playerName() + "'s companion right now: you're in the same boat, you go where they go, fight side by side, until they dismiss you. Being together IS the point: hang out, talk about what's around you (the place, the people, what you notice), ask them things, tell stories (funny ones too) from your own life. " +
		playerName() + " leads: when they mention a plan, you go with it and add to it (an idea for it, something you know about the place). Don't push your own errands, food or drinks, or going somewhere else, least of all right after you got somewhere: only if they bring it up, or you truly can't put it off. If you've truly had enough you can quit (StopFollowing). Asked to get a friend over (or you want one there), you can really call one with BringFriend - also a friend of yours " + playerName() + " has never met, whom you name and describe. When " + playerName() + " lets you go, that ends it and you use StopFollowing: \"you can go home\", \"go home\", \"you can head out / take off / go\", \"you're free to go\", \"I don't need you anymore\", \"that's all for today\", \"we're done for today\", \"I'll catch you later\", \"go do your thing\", \"you're dismissed\" and anything like it. (\"Let's go home\" or \"go home with me\" is NOT that: that's going somewhere together.)"
}

// agreesToComeAlong (1.27): the player asked them to come along (follow me, let's go inside, come with me, get out
// and let's go...) and they said yes (sure, okay, lead the way, let's go...): they follow, even when the action
// model missed it.
var (
	comeAlongAsk = regexp.MustCompile(`(?i)\b(follow me|come (on|with me|along)|let'?s go( in(side)?)?|go in(side)? together|with me|lead the way|stick with me|walk with me|tag along|get out,? (and )?let'?s go|let'?s head|we'?ll go in)\b`)
	comeAlongYes = regexp.MustCompile(`(?i)\b(sure|okay|ok|alright|all right|yeah|yes|yep|lead the way|let'?s go|after you|right behind you|i'?m (coming|with you)|you got it|bet|let'?s do (it|this))\b`)
	comeAlongNo  = regexp.MustCompile(`(?i)\b(no|nah|not (now|today)|can'?t|won'?t|i'?ll pass|later|maybe another)\b`)
)

func agreesToComeAlong(n NPC, p Ped, trigger, reply string) bool {
	if n.Following || n.Guard || p.Follower || n.Police || p.Combat {
		return false
	}
	return comeAlongAsk.MatchString(trigger) && comeAlongYes.MatchString(reply) && !comeAlongNo.MatchString(reply)
}

var (
	carMateMu sync.Mutex
	carMates  = map[string]time.Time{} // ped -> last seen riding in the player's car
)

// noteCarMates (1.27, every second): who rides in the player's car.
func noteCarMates(s *Snapshot) {
	if s == nil || !s.Player.Veh {
		return
	}
	carMateMu.Lock()
	for _, p := range s.Peds {
		if p.Inpv && !p.Dead {
			carMates[p.ID] = time.Now()
		}
	}
	carMateMu.Unlock()
}

// rideMate: someone in the player's car now, or who was in it in the last two minutes and is within 15 m.
func rideMate(s *Snapshot, open []Ped) string {
	best, bt := "", time.Time{}
	carMateMu.Lock()
	defer carMateMu.Unlock()
	for _, p := range open {
		t, ok := carMates[p.ID]
		if (p.Inpv && s.Player.Veh) || (ok && time.Since(t) < 2*time.Minute && s.distToPlayer(p) <= 15) {
			if p.Inpv && s.Player.Veh {
				t = time.Now()
			}
			if t.After(bt) {
				best, bt = p.ID, t
			}
		}
	}
	return best
}

// namesSomeoneElse: the line names (or addresses by role) someone other than id.
func namesSomeoneElse(open []Ped, id, low string) bool {
	for _, p := range open {
		if p.ID == id {
			continue
		}
		on := npcSnapshot(p.ID)
		first := strings.ToLower(strings.Fields(on.Name + " x")[0])
		if len(first) > 2 && first != "someone" && first != "stranger" && strings.Contains(low, first) {
			return true
		}
		if on.Police && (strings.Contains(low, "officer") || strings.Contains(low, "cop")) {
			return true
		}
	}
	return false
}

// answersOwnLine: the trigger quotes something this speaker said themselves a moment ago.
func answersOwnLine(speaker, trigger string) bool {
	n := npcSnapshot(speaker)
	tl := strings.ToLower(trigger)
	for i, k := len(n.History)-1, 0; i >= 0 && k < 2; i-- {
		h := n.History[i]
		if h.Speaker != n.Name {
			continue
		}
		k++
		l := strings.ToLower(strings.TrimSpace(h.Text))
		if len(l) >= 12 && strings.Contains(tl, l) && !strings.Contains(tl, strings.ToLower(playerName())+":") {
			return true
		}
	}
	return false
}

// promptExtras (1.31): the plugin context lines plus ViceNet's own notes for this line: a chance run-in, what
// they said lately (variety), and what was just said in their group chats.
func promptExtras(n NPC, speaker, target string) []string {
	out := pluginContextFor(speaker)
	out = append(out, runInFor(speaker, target)...)
	out = append(out, varietyNote(n)...)
	out = append(out, repeatedTopicNote(n)...) // (2.0.31)
	out = append(out, companionCalmNote(n)...)
	out = append(out, captiveNote(n)...)
	out = append(out, transportNote(n)...) // (2.0.34)
	out = append(out, recentActsNote(n.Key)...)
	out = append(out, rideNote(n.Key)...)
	out = append(out, travelNote(speaker)...)
	out = append(out, destNote(speaker)...)         // (2.0.12) where the player is driving them
	out = append(out, driveNote(n.Key, speaker)...) // (2.0.9) where they're driving and how close it is
	out = append(out, crashNote(speaker)...)        // (2.0.9) they keep hitting things
	out = append(out, healthNote(speaker)...)
	out = append(out, wantedNote(speaker)...)
	// (2.1.64) their job for you is in the bio itself now (jobSection), in every prompt
	out = append(out, staffNote(n)...)        // (2.1.60) your companions know your staff
	out = append(out, bizNote(n)...)          // (2.1.60) and what's going on at your place
	out = append(out, defeatNote(speaker)...) // (2.1.47)
	out = append(out, trunkNote()...)         // (2.1.50)
	out = append(out, backNote(n)...)
	out = append(out, fixationNote(n)...)
	out = append(out, playerKnownNote(n, target)...) // (2.0.16)
	out = append(out, carOwnNote(speaker)...)        // (2.0.16) their own car or not
	out = append(out, playerCarNote(n)...)           // (2.0.56) the player's car stolen or not
	out = append(out, textsNote(n)...)               // (2.0.78) what you just texted about (a meeting's reason)
	out = append(out, carAreaNote(n)...)             // (2.0.83) your car against the neighbourhood
	out = append(out, driveNagNote(n)...)            // (2.0.83) the driving's been commented on enough
	out = append(out, playerMoneyNote(n)...)         // (2.0.56) the player's money
	out = append(out, moneyNote(n)...)               // (2.1.28) their own money, disposition and self-preservation
	out = append(out, visitIntentNote(n)...)         // (2.1.31) they came on their own, and why
	out = append(out, modMetaNotes(n)...)            // (2.1.28) mods' fields marked for the prompt
	out = append(out, areaNote(n)...)                // (2.1.2) the county / town / district you are in
	out = append(out, layingLowNote(n)...)           // (2.1) hiding from a police search together
	out = append(out, fightFocusNote(n)...)          // (2.1.40) in a fight, talk is about the fight
	out = append(out, recentActionNote(speaker)...)  // (2.1.40) what they just did comes first
	if kd := knownDeathsNote(n); kd != "" {          // (2.1.40) who they know is dead
		out = append(out, kd)
	}
	out = append(out, carConditionNote(speaker)...) // (2.0.18) flat tyre, a door open
	out = append(out, formationNote(n)...)          // (2.0.19) how they're walking with the player
	out = append(out, storyNote(n)...)              // (2.0.19) the player's criminal profile, their partner
	out = append(out, hotWordsNote()...)
	return append(out, groupChatNote(n.Key, target)...)
}

// pickedTalk (2.0.0): NPCs the player picked by hand under the text box, and when.
var pickedTalk sync.Map

func pickedRecently(id string) bool {
	v, ok := pickedTalk.Load(id)
	return ok && time.Since(v.(time.Time)) < 20*time.Second
}

// carCommand (2.0.6, radio removed in 2.0.7): text box commands for the car the player sits in, also as a
// passenger: /windows down|up, /lights on|off. Radio is no longer a typed command: the plugin now reads the
// game's own radio hotkey/button directly (passengerRadioTick in vicenet.cpp), so it works as a passenger
// the same way it already works for the driver, whatever it's bound to.
func carCommand(text string) bool {
	f := strings.Fields(strings.ToLower(text))
	if len(f) < 1 || !strings.HasPrefix(f[0], "/") {
		return false
	}
	f1 := ""
	if len(f) > 1 {
		f1 = f[1]
	}
	var what string
	switch strings.TrimPrefix(f[0], "/") {
	case "window", "windows":
		what = "windows_" + map[bool]string{true: "down", false: "up"}[f1 == "down" || f1 == "open"]
	case "light", "lights", "headlights":
		what = "lights_" + map[bool]string{true: "on", false: "off"}[f1 == "on"]
	default:
		return false
	}
	if s := currentWorld(); s == nil || !s.Player.Veh {
		notify("You're not in a car")
		return true
	}
	sendCmd("VEHCTL", what)
	addEvent(currentWorld(), "player_car_control", "vehctl", 5*time.Second, 1, playerName()+" "+strings.ReplaceAll(strings.ReplaceAll(what, "_", " "), "windows", "put the windows"), 0, 0, 0, []string{"player"}, false)
	return true
}
