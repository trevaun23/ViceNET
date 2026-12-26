package main

// (2.2.36) Business visits as quests.
//
// IntelEngine still decides when a visit happens, which place, who comes, why, what they want, their mood, the
// terms and the two endings (bizPick: Purpose, Deal, IfYes, IfNo, IfNoDo, Amount, Payer). The world side of it
// stays in bizevents.go: spawning them, the drive, walking up, a fight with your staff, the fight if they turn on
// you, leaving in their car.
//
// The stages and the decision are now a quest (template business_protection_visit), started at once (no phone
// offer: it's an encounter, not a job), quiet (the visit's own notice is the one notice), and saved like any
// quest:
//
//	1 BusinessVisitStage arrive   they're here and their opening (with the actual demand) was really said to you
//	2 SpeakToNPC                  the demand talked over (topic: the purpose)
//	3 MakeDecision                accept / refuse, judged from YOUR words (or BizAgreed / BizRefused, checked
//	                              against what you said: an NPC can't decide for you)
//	4a BusinessVisitStage yes     the yes ending: the money moves as agreed (recorded once, with names)
//	4b BusinessVisitStage no      the no ending: they leave angry, or turn on you (a planned outcome until then)
//	5 EndVisit-like stage depart  they've gone
//
// bizResolve (once per visit: its CompareAndSwap) is the only place an ending happens, whoever reaches it first:
// the quest's decision, or the visitor's action once it's been checked. A visit whose quest couldn't be made (quests
// turned off) runs as before.

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	bizQuestMu sync.Mutex
	bizByQuest = map[string]*bizEvent{} // quest id -> its live visit
)

const encounterSource = "intelengine:visit"

func encounterQuest(q Quest) bool { return strings.HasPrefix(q.Source, encounterSource) }

// bizVisitQuest (2.2.45): a business visit's quest. The visit moves its people and makes their opening; the quest
// only mirrors the stages. (2.2.44 let the quest send the leader to "the job site where you were found working" at
// the decision, and call out to you a second time.)
func bizVisitQuest(q Quest) bool {
	return encounterQuest(q) && q.TemplateID == "business_protection_visit"
}

// bizQuestOf: the visit's quest, if it has one.
func bizQuestOf(ev *bizEvent) (Quest, bool) {
	if ev == nil || ev.QuestID == "" {
		return Quest{}, false
	}
	return questCopy(ev.QuestID)
}

// createBizQuest: the quest for a business visit at your place (called as the visit is set up).
func createBizQuest(ev *bizEvent, pick bizPick) {
	if ev == nil || ev.Target != "player" || !C().QuestsEnabled {
		return
	}
	leader := npcSnapshot(ev.Leader)
	// (2.2.41) visitors made for the visit have no ViceNet ID (they aren't persistent): the live person stands in,
	// so every visit at your place runs as a quest (before: none of those did)
	actor := firstNonEmpty(leader.VNID, leader.Key, ev.Leader)
	if actor == "" {
		return
	}
	group := firstNonEmpty(pick.Group, "visitors")
	q := &Quest{TemplateID: "business_protection_visit", Title: capFirst(group) + " at " + ev.Place, Category: "business",
		Summary: pick.Purpose, GiverID: actor, GiverKey: leader.Key, GiverName: leader.Name, Source: encounterSource + ":business",
		OfferDurationGameMinutes: 60}
	endWords := "they leave without an answer"
	for _, o := range ev.Outcomes {
		if o.ID == "end" {
			endWords = o.Description
		}
	}
	yesWords, noWords := firstNonEmpty(pick.IfYes, "they get what they came for and go"), firstNonEmpty(pick.IfNo, "they leave")
	q.Objectives = []*QuestObjective{
		{ID: "arrive", Type: "BusinessVisitStage", Description: "They come to you and say what they want", Params: map[string]any{"stage": "arrive"}},
		// (2.2.44) heard from what was really said, by any of them (2.2.41's SpeakToNPC waited on the ID the leader had
		// when they turned up: once they became persistent it never finished, and the quest stuck there)
		{ID: "talk", Type: "BusinessVisitStage", Description: "Hear them out: " + pick.Purpose + " (talk to any of them)", Params: map[string]any{"stage": "hear"}},
		{ID: "decide", Type: "MakeDecision", Description: "Accept, refuse or send them off", Params: map[string]any{"actorId": actor, "options": []any{"accept", "refuse", "end"}},
			OnDecision: map[string]string{"accept": "outcome_yes", "refuse": "outcome_no", "end": "outcome_end"}},
		{ID: "outcome_yes", Type: "BusinessVisitStage", Description: "You agreed: " + yesWords, Params: map[string]any{"stage": "yes"}, OnSuccess: "depart", OutcomeID: "accepted"},
		{ID: "outcome_no", Type: "BusinessVisitStage", Description: "You refused: " + noWords, Params: map[string]any{"stage": "no"}, OnSuccess: "depart", OutcomeID: "refused"},
		{ID: "outcome_end", Type: "BusinessVisitStage", Description: "You sent them off without an answer: " + endWords, Params: map[string]any{"stage": "end"}, OnSuccess: "depart", OutcomeID: "ended"},
		{ID: "depart", Type: "BusinessVisitStage", Description: "They leave", Params: map[string]any{"stage": "depart"}, EndsQuest: true},
	}
	c, err := createQuest(q, encounterSource+":business")
	if err != nil {
		docWrite("quests", "business visit at "+ev.Place+": no quest for it ("+err.Error()+"); it runs as before")
		return
	}
	bizQuestMu.Lock()
	bizByQuest[c.ID] = ev
	bizQuestMu.Unlock()
	ev.QuestID = c.ID
	retagIntent(ev.Leader, func(ci *convIntent) { ci.QuestID, ci.ObjectiveID = c.ID, "arrive" })
	startEncounterQuest(c.ID)
}

// startEncounterQuest: straight to in progress (an encounter isn't offered or accepted), quietly.
func startEncounterQuest(id string) {
	questMu.Lock()
	q := questByID[id]
	if q == nil || q.Status != QDraft {
		questMu.Unlock()
		return
	}
	q.setStatus(QInProgress, "an encounter: it's happening")
	q.StartedAt, q.DecidedAt = time.Now(), time.Now()
	startObjectiveLocked(q, 0)
	saveQuestsLocked()
	cq := copyQuest(q)
	questMu.Unlock()
	questEvent("quest_started", cq, string(QDraft), "encounter")
	uiDirty()
}

func bizOfQuest(qid string) *bizEvent {
	bizQuestMu.Lock()
	defer bizQuestMu.Unlock()
	return bizByQuest[qid]
}

// bizDecisionOK (2.2.36): BizAgreed / BizRefused only stand when the player really said so (their last line to the
// visitor, within 2 minutes, or the visit's quest decision). A no also stands when they've stalled for 3 minutes
// after hearing the demand. The NPC can't declare that the player accepted.
func bizDecisionOK(ev *bizEvent, yes bool, forced bool) (bool, string) {
	if forced && !bizSaidAt(ev).IsZero() { // (2.2.44) even your own words wait until you've heard what they want
		return true, ""
	}
	if q, ok := bizQuestOf(ev); ok {
		for _, o := range q.Objectives {
			if o.ID == "decide" {
				if c := pStr(o, "chosen"); c != "" {
					return (c == "accept") == yes, ""
				}
			}
		}
	}
	if bizSaidAt(ev).IsZero() { // (2.2.44) not before they've said what they came for
		return false, "they haven't told " + playerName() + " what they want yet: say it first"
	}
	said, at := bizLastPlayerLine(ev) // (2.2.44) said to any of them
	if time.Since(at) < 2*time.Minute && said != "" {
		if yes && bizSaysYes(said) && !gunNegRe.MatchString(said) {
			return true, ""
		}
		if !yes && bizRefusalRe.MatchString(said) {
			return true, ""
		}
	}
	// (2.2.52) anything the player said to any of them since they made their pitch: a yes stands unless a no came
	// after it ("alright, fine. Let's do it. I agree to $5000", then "well, we doing this or what?")
	if yes {
		var lines []playerLine
		for _, id := range append([]string{ev.Leader}, ev.IDs...) {
			lines = append(lines, playerLinesToSince(id, bizSaidAt(ev).Add(-5*time.Second))...)
		}
		sort.Slice(lines, func(i, j int) bool { return lines[i].at.Before(lines[j].at) })
		agreed := false
		for _, l := range lines {
			switch {
			case bizRefusalRe.MatchString(l.text) || bizSaysNo(l.text):
				agreed = false
			case bizSaysYes(l.text) && !gunNegRe.MatchString(l.text):
				agreed = true
			}
		}
		if agreed {
			return true, ""
		}
	}
	if !yes {
		if ci, ok := lastIntentByKey(intentKeyOf(ev.Leader)); ok && !ci.DeliveredAt.IsZero() && time.Since(ci.DeliveredAt) > 3*time.Minute {
			return true, "" // heard it 3 minutes ago and never agreed: stalling counts as no
		}
	}
	if yes {
		return false, playerName() + " hasn't agreed (nothing they said was a yes)"
	}
	return false, playerName() + " hasn't refused (nothing they said was a no)"
}

// bizDecided: an ending happened (bizResolve): the quest's decision follows it, so the quest takes that branch.
func bizDecided(ev *bizEvent, yes bool) {
	if ev == nil || ev.QuestID == "" {
		return
	}
	questMu.Lock()
	defer questMu.Unlock()
	q := questByID[ev.QuestID]
	if q == nil {
		return
	}
	for _, o := range q.Objectives {
		if o.ID == "decide" && pStr(o, "chosen") == "" {
			if o.Params == nil {
				o.Params = map[string]any{}
			}
			k := q.ID + "/" + o.ID
			qSigMu.Lock()
			if yes {
				sigOfLocked(k).Chosen = 1
			} else {
				sigOfLocked(k).Chosen = 2
			}
			qSigMu.Unlock()
		}
	}
}

// recordBizPayment: a business visit's money, as a quest transaction (names, once).
func recordBizPayment(ev *bizEvent, toPlayer bool, status string) {
	if ev == nil || ev.QuestID == "" || ev.Amount <= 0 {
		return
	}
	leader := npcSnapshot(ev.Leader)
	t := QuestTransaction{ID: "tx-" + ev.QuestID + "-outcome", QuestID: ev.QuestID, ObjectiveID: "outcome_yes", Kind: "money", Amount: ev.Amount, Currency: "USD",
		Reason: ev.Purpose, Status: status, At: time.Now()}
	if toPlayer {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = leader.VNID, firstNonEmpty(leader.Name, ev.Group), "player", playerName()
	} else {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = "player", playerName(), leader.VNID, firstNonEmpty(leader.Name, ev.Group)
	}
	putTxn(t)
	if q, ok := questCopy(ev.QuestID); ok && txnDone(status) {
		txnMemories(q, t)
	}
}

func init() {
	regObj(&objHandler{Name: "BusinessVisitStage", Phase: 5, Desc: "A stage of a business visit at your place (made by IntelEngine; the visit itself runs in the world).",
		Params: []objParam{{"stage", "string", "arrive, yes, no or depart", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			switch pStr(o, "stage") {
			case "arrive", "hear", "yes", "no", "end", "depart":
				return nil
			}
			return errors.New("stage: arrive, hear, yes, no, end or depart")
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			ev := bizOfQuest(q.ID)
			if ev == nil {
				// after a restart the visit isn't in the world any more: it ended there
				if time.Since(q.StartedAt) > 2*time.Minute {
					return objResult{Failed: true, Reason: "the visit ended while ViceNet was closed"}
				}
				return objResult{Progress: "on their way"}
			}
			res := int32(0)
			if ev.Result != nil {
				res = ev.Result.Load()
			}
			switch pStr(o, "stage") {
			case "arrive":
				if ci, ok := lastIntentByKey(intentKeyOf(ev.Leader)); ok && !ci.DeliveredAt.IsZero() {
					return objResult{Done: true}
				}
				if !bizSaidAt(ev).IsZero() { // (2.2.44) any of them said it to you
					return objResult{Done: true}
				}
				if res != 0 || ev.Hostile {
					return objResult{Done: true} // it went straight to an ending (a fight first)
				}
				if ev.bizNear() {
					return objResult{Progress: "they're telling you why they came"}
				}
				return objResult{Progress: "they're at " + ev.Place}
			case "hear": // (2.2.44) they've said what they want and you've answered any of them (or it's been decided)
				if res != 0 || ev.Hostile {
					return objResult{Done: true}
				}
				said := bizSaidAt(ev)
				if !said.IsZero() && bizPlayerAnsweredAfter(ev, said) {
					return objResult{Done: true}
				}
				if said.IsZero() {
					return objResult{Progress: "let them say what they came for"}
				}
				return objResult{Progress: "answer them: talk to any of them (ask, haggle, agree or refuse)"}
			case "yes":
				switch res {
				case 0:
					go bizResolve(ev, true, "you accepted")
					return objResult{Progress: "settling it"}
				case 1:
					return objResult{Done: true}
				default:
					return objResult{Failed: true, Reason: "it didn't go through (you didn't have the money)"}
				}
			case "no":
				if res == 0 {
					go bizResolve(ev, false, "you refused")
					return objResult{Progress: "they take it badly"}
				}
				return objResult{Done: true}
			case "end": // (2.2.41) sent off without an answer
				if res == 0 {
					go bizEndTalk(ev, "you ended the conversation")
					return objResult{Progress: "they're leaving it for now"}
				}
				return objResult{Done: true}
			case "depart":
				gone := true
				if s != nil {
					for _, id := range ev.IDs {
						if p, ok := s.ped(id); ok && !p.Dead && pedDistXY(p, ev.X, ev.Y) < 40 {
							gone = false
						}
					}
				}
				if gone || time.Since(q.StartedAt) > 30*time.Minute {
					return objResult{Done: true}
				}
				if ev.Hostile {
					return objResult{Progress: "they turned on you"}
				}
				return objResult{Progress: "they're leaving"}
			}
			return objResult{}
		}})
}

func pedDistXY(p Ped, x, y float64) float64 {
	dx, dy := p.X-x, p.Y-y
	return math.Sqrt(dx*dx + dy*dy)
}

// ---- the player's last line to someone (for checking a decision an NPC reports)

var (
	lastToMu sync.Mutex
	lastTo   = map[string]struct {
		text string
		at   time.Time
	}{}
)

func notePlayerLineTo(target, text string) {
	if target == "" {
		return
	}
	lastToMu.Lock()
	k := intentKeyOf(target)
	lastTo[k] = struct {
		text string
		at   time.Time
	}{text, time.Now()}
	l := append(recentTo[k], playerLine{text, time.Now()})
	if len(l) > 8 {
		l = l[len(l)-8:]
	}
	recentTo[k] = l
	lastToMu.Unlock()
}

// (2.2.52) the last few lines, not only the last: "I agree to $5000" then "well, we doing this or what?" is a yes
type playerLine struct {
	text string
	at   time.Time
}

var recentTo = map[string][]playerLine{} // (lastToMu)

// playerLinesToSince: what the player said to them since t, oldest first.
func playerLinesToSince(target string, t time.Time) []playerLine {
	lastToMu.Lock()
	defer lastToMu.Unlock()
	var out []playerLine
	for _, x := range recentTo[intentKeyOf(target)] {
		if x.at.After(t) {
			out = append(out, x)
		}
	}
	return out
}

func lastPlayerLineTo(id string) (string, time.Time) {
	lastToMu.Lock()
	defer lastToMu.Unlock()
	v := lastTo[intentKeyOf(id)]
	return v.text, v.at
}

func bizQuestNote(ev *bizEvent) string {
	if ev == nil || ev.QuestID == "" {
		return ""
	}
	return fmt.Sprintf(" (quest %s)", ev.QuestID)
}

// encounterBranches (2.2.36): a visit template's decision branches: the first option goes on to the next step (the
// help, the deal), any other ends the visit (its EndVisit step), which ends the quest.
func encounterBranches(q *Quest) {
	endID := ""
	for _, o := range q.Objectives {
		if o.Type == "EndVisit" {
			endID = o.ID
			o.EndsQuest = true
		}
	}
	for i, o := range q.Objectives {
		if o.ID == "" {
			o.ID = fmt.Sprintf("objective_%d", i+1)
		}
	}
	for i, o := range q.Objectives {
		if o.Type != "MakeDecision" || i+1 >= len(q.Objectives) || endID == "" {
			continue
		}
		opts := decisionOptions(o)
		if len(opts) < 2 {
			continue
		}
		o.OnDecision = map[string]string{opts[0]: q.Objectives[i+1].ID}
		for _, op := range opts[1:] {
			o.OnDecision[op] = endID
		}
	}
}

// ---- (2.2.44) what was really said at a visit, by any of them

var (
	bizTalkMu  sync.Mutex
	bizSaid    = map[*bizEvent]time.Time{} // the first line one of them said to you
	bizAnswers = map[*bizEvent][]time.Time{}
)

// bizNoteDialogue: a visitor's line to you, or yours to one of them.
func bizNoteDialogue(e Event) {
	var ref string
	switch e.Type {
	case "dialogue":
		if e.Target != "player" {
			return
		}
		ref = e.Originator
	case "dialogue_player":
		ref = e.Target
	default:
		return
	}
	// the entity without side effects (apiPerson makes an NPC record for anyone in the world: not for every line)
	id := ref
	if strings.HasPrefix(ref, "vn:") {
		id = ""
		for _, n := range personas() {
			if n.VNID == ref[3:] {
				id = n.ID
			}
		}
	}
	if id == "" {
		return
	}
	ev := bizVisitorOf(id)
	if ev == nil {
		return
	}
	bizTalkMu.Lock()
	defer bizTalkMu.Unlock()
	if e.Type == "dialogue" {
		if bizSaid[ev].IsZero() {
			bizSaid[ev] = time.Now()
		}
		return
	}
	bizAnswers[ev] = append(bizAnswers[ev], time.Now())
	if len(bizAnswers[ev]) > 20 {
		bizAnswers[ev] = bizAnswers[ev][len(bizAnswers[ev])-20:]
	}
}

func bizSaidAt(ev *bizEvent) time.Time {
	bizTalkMu.Lock()
	t := bizSaid[ev]
	bizTalkMu.Unlock()
	if t.IsZero() && ev != nil {
		if ci, ok := lastIntentByKey(intentKeyOf(ev.Leader)); ok && !ci.DeliveredAt.IsZero() {
			t = ci.DeliveredAt
		}
	}
	return t
}

func bizPlayerAnsweredAfter(ev *bizEvent, t time.Time) bool {
	bizTalkMu.Lock()
	defer bizTalkMu.Unlock()
	for _, a := range bizAnswers[ev] {
		if a.After(t) {
			return true
		}
	}
	return false
}

// bizLastPlayerLine: your last line to any of them (the decision can be said to any of the group).
func bizLastPlayerLine(ev *bizEvent) (string, time.Time) {
	var said string
	var at time.Time
	for _, id := range append([]string{ev.Leader}, ev.IDs...) {
		if t, a := lastPlayerLineTo(id); a.After(at) {
			said, at = t, a
		}
	}
	return said, at
}

// bizChosen: the decision the visit really reached ("accept", "refuse", "end"), for the quest's decision step.
func bizChosen(ev *bizEvent) string {
	if ev == nil || ev.Result == nil {
		return ""
	}
	switch ev.Result.Load() {
	case 1:
		return "accept"
	case 2:
		return "refuse"
	case 3:
		return "end"
	}
	return ""
}

// bizQuestCatchUp (2.2.44): a visit decided before its quest reached the decision (you answered right away): the
// steps before it are done, and the decision step takes the branch the visit took. Before, the decision step reset
// the choice when it came up, and the quest stuck at "Hear them out" while they left.
func bizQuestCatchUp(q *Quest, o *QuestObjective) (objResult, bool) {
	if !encounterQuest(*q) || q.TemplateID != "business_protection_visit" {
		return objResult{}, false
	}
	ev := bizOfQuest(q.ID)
	ch := bizChosen(ev)
	if ch == "" {
		return objResult{}, false
	}
	switch o.ID {
	case "arrive", "talk":
		return objResult{Done: true}, true
	case "decide":
		if o.Params == nil {
			o.Params = map[string]any{}
		}
		o.Params["chosen"] = ch
		return objResult{Done: true}, true
	}
	return objResult{}, false
}

// bizSaysYes (2.2.52): the player takes the deal, however they put it ("let's do it", "I agree", "yeah sure, here's
// the keys", "sounds good", "I'm in"). Only bizAgreeRe's few phrases ("deal", "I'll pay") counted before.
var bizYesRe = regexp.MustCompile(`(?i)\b(yes|yeah|yea|yep|yup|sure|ok(ay)?|alright|aight|fine|deal|agreed?|i agree|i accept|accepted|let'?s (do (it|this)|go( with it)?|make it happen)|do it|go ahead|i'?m (in|down)|count me in|sounds (good|great|fair)|works for me|you got (it|a deal|yourself a deal)|take (it|the deal|the offer|the money)|here'?s (the|your|my) (money|cash|keys?)|i'?ll (pay|do it|take it|sign)|we have a deal|we'?re doing (it|this)|it'?s a deal|why not|bet)\b`)
var bizNoStartRe = regexp.MustCompile(`(?i)^\W*(no|nah|nope|not|never|don'?t|i (won'?t|refuse|decline|pass)|pass)\b`)

var bizStrongYesRe = regexp.MustCompile(`(?i)\b(deal|agreed|i agree|i accept|accepted|let'?s (do (it|this)|make it happen)|go ahead|i'?m (in|down)|count me in|sounds (good|great|fair)|works for me|you got (it|a deal|yourself a deal)|take (the deal|the offer|the money)|here'?s (the|your|my) (money|cash|keys?)|i'?ll (pay|do it|take it|sign)|we have a deal|we'?re doing (it|this)|it'?s a deal)\b`)
var bizHedgeRe = regexp.MustCompile(`(?i)\b(but|what|why|how|who|maybe|depends|if you|first)\b`)

// a plain "yeah", "sure", "fine" counts when it isn't a question or hedged ("ok, what do you want?" isn't a yes)
func bizSaysYes(said string) bool {
	if bizNoStartRe.MatchString(said) || bizRefusalRe.MatchString(said) {
		return false
	}
	if bizAgreeRe.MatchString(said) || bizStrongYesRe.MatchString(said) {
		return true
	}
	return bizYesRe.MatchString(said) && !strings.Contains(said, "?") && !bizHedgeRe.MatchString(said)
}

func bizSaysNo(said string) bool { return bizNoStartRe.MatchString(said) }
