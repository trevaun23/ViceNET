package main

// (2.2.41) Business visits: the real lifecycle, the player-present fast path, the outcomes from the plan, the
// initialization watchdog and the timeline.
//
// What held a visit up when you were already there (session 2026-12-25 11:25, "two hulking enforcers from Miller
// Young's crew"): they were spawned 19 s after the visit was called (the scheduler looks every 15 s and spawns on
// the tick after the announcement), shown as "stage: arrived" at once (the stage was only the name of how the scene
// starts), and then never reached you: every 3 s each of them was sent a new walk to a spot next to where you stood
// that moment, so every walk was replaced before it got going ("suspended: goto … started" every 3 s, then "no
// progress for 20 s"). Now:
//
//   - you're within 200 m when it's due: it's announced and the visitors are brought in on the same tick (the
//     scheduler looks every 5 s); the crew is made together, near the place, out of sight.
//   - they walk to YOU (the approach, once: the walk itself follows you, takes a standing spot beside you, a
//     different one for each of them; asked again only if it failed).
//   - the stages are real: Preparing Encounter, Resolving Participants, Spawning Vehicles, Spawning Visitors,
//     Visitors Approaching, Arrived (the leader is in the game, alive, within talking distance and stopped),
//     Initiating Conversation, In Conversation (their opening was really said), Awaiting Player Decision, Executing
//     Outcome, Resolved, Deferred or Failed, each with when it began.
//   - a watchdog: 15 s with nobody made, a reason; 30 s, the walk asked for again; 45 s, no car waited for; 60 s, a
//     specific reason why it isn't interactive yet (shown on the Director page), never "arrived" without them.
//   - the outcomes come from the plan (one IntelEngine call made when the visit was planned): accept, refuse,
//     negotiate, end the conversation (and any others the plan names), each with what happens, the money, the
//     relationship and the business consequence, and each tied to the quest branch that carries it out.

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
)

// bizOutcome: one way a visit can end (from the plan).
type bizOutcome struct {
	ID           string `json:"id"`                     // accept | refuse | negotiate | end (+ others the plan names)
	Label        string `json:"label"`                  // what the player does, short
	Description  string `json:"description"`            // what happens
	When         string `json:"when,omitempty"`         // accept | refuse | negotiate | delay | end
	Money        string `json:"money,omitempty"`        // the financial consequence
	Relationship string `json:"relationship,omitempty"` // the relationship consequence
	Business     string `json:"business,omitempty"`     // the business consequence
	FollowUp     string `json:"follow_up,omitempty"`
	Ends         bool   `json:"ends"`
}

type bizStage struct {
	Name  string    `json:"stage"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end,omitempty"`
}

type bizLife struct {
	mu          sync.Mutex
	Created     time.Time
	FastPath    bool
	Stages      []bizStage
	Timeline    []string // "Encounter created: 0.0s", ...
	Waiting     string
	Required    int
	Spawned     int
	CarsWanted  int
	CarsMade    int
	Retries     int
	Selected    string
	Negotiating bool
}

func newBizLife() *bizLife {
	l := &bizLife{Created: time.Now()}
	l.stage("Preparing Encounter")
	l.mark("Encounter created")
	return l
}

func (l *bizLife) mark(what string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.Timeline = append(l.Timeline, fmt.Sprintf("%s: %.1fs", what, time.Since(l.Created).Seconds()))
}

func (l *bizLife) stage(name string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.Stages); n > 0 {
		if l.Stages[n-1].Name == name {
			return
		}
		l.Stages[n-1].End = time.Now()
	}
	l.Stages = append(l.Stages, bizStage{Name: name, Start: time.Now()})
}

func (l *bizLife) cur() string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.Stages) == 0 {
		return ""
	}
	return l.Stages[len(l.Stages)-1].Name
}

func (l *bizLife) wait(why string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.Waiting = why
	l.mu.Unlock()
}

func (l *bizLife) has(name string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.Stages {
		if s.Name == name {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- the outcomes

// bizOutcomesOf: the visit's outcomes. The plan's own (validated), else the two it always has (accept / refuse) and
// ending the conversation, from if_yes / if_no.
func bizOutcomesOf(p bizPick) []bizOutcome {
	var out []bizOutcome
	have := map[string]bool{}
	for _, o := range p.Outcomes {
		id := strings.ToLower(strings.TrimSpace(firstNonEmpty(o.ID, o.When)))
		switch id {
		case "accept", "accepted", "yes", "agree":
			id = "accept"
		case "refuse", "refused", "no", "reject":
			id = "refuse"
		case "negotiate", "negotiated", "counter":
			id = "negotiate"
		case "end", "leave", "delay", "delayed", "later", "cancelled", "end_conversation":
			id = "end"
		default:
			continue // only branches the visit can carry out
		}
		if have[id] || strings.TrimSpace(o.Description) == "" {
			continue
		}
		have[id] = true
		o.ID = id
		o.Ends = id != "negotiate"
		if o.Label == "" {
			o.Label = map[string]string{"accept": "Accept", "refuse": "Refuse", "negotiate": "Negotiate", "end": "End the conversation"}[id]
		}
		out = append(out, o)
	}
	money := func(yes bool) string {
		switch {
		case p.Amount <= 0:
			return ""
		case (p.Payer == "player") == yes:
			return fmt.Sprintf("you pay $%s", commas(p.Amount))
		case p.Payer == "them" && yes:
			return fmt.Sprintf("they pay you $%s", commas(p.Amount))
		}
		return ""
	}
	if !have["accept"] {
		out = append(out, bizOutcome{ID: "accept", Label: "Accept", Description: firstNonEmpty(p.IfYes, "they get what they came for and go"), Money: money(true), Ends: true})
	}
	if !have["refuse"] {
		rel := map[string]string{"attack": "they turn on you", "leave_angry": "they leave angry: it comes back on you"}[p.IfNoDo]
		out = append(out, bizOutcome{ID: "refuse", Label: "Refuse", Description: firstNonEmpty(p.IfNo, "they leave"), Relationship: rel, Ends: true})
	}
	if !have["end"] {
		d := "they leave without an answer"
		if p.IfNoDo == "attack" {
			d = "they don't take being brushed off: it counts as a refusal (" + firstNonEmpty(p.IfNo, "they turn on you") + ")"
		}
		out = append(out, bizOutcome{ID: "end", Label: "End the conversation", Description: d, Ends: true})
	}
	// fixed order: accept, refuse, negotiate, end
	order := map[string]int{"accept": 0, "refuse": 1, "negotiate": 2, "end": 3}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && order[out[j].ID] < order[out[j-1].ID]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

var (
	bizNegotiateRe = regexp.MustCompile(`(?i)\b(how about|what about|make it|i'?ll give you|i can do|counter|meet (me )?(in the )?middle|lower|cut (me )?a deal|negotiate|half|too (much|high|steep)|best (i can do|offer)|that'?s steep)\b`)
	bizLaterRe     = regexp.MustCompile(`(?i)\b(let me think|i'?ll think about it|think it over|come back (later|tomorrow|another time)|give me (some )?time|need (some )?time|not now|later|another time|we'?ll talk later|get back to you)\b`)
)

// bizPlayerChoice (2.2.41): what the player's own words decide, deterministically: accept / refuse (the existing
// checks), negotiate, end (put it off, send them away without an answer). "" = undecided (a greeting, a question,
// small talk, silence: never a decision).
func bizPlayerChoice(said string) string {
	t := strings.TrimSpace(said)
	if t == "" {
		return ""
	}
	if bizStrongYesRe.MatchString(t) && !bizRefusalRe.MatchString(t) && !bizNoStartRe.MatchString(t) && !gunNegRe.MatchString(t) {
		return "accept" // (2.2.52) "let's do it", "I agree", "here's the keys": a yes however short
	}
	if i, _ := lineImportance(t); i == 0 {
		return "" // a greeting, thanks, an acknowledgement
	}
	switch {
	case bizNegotiateRe.MatchString(t):
		return "negotiate"
	case bizLaterRe.MatchString(t):
		return "end"
	case bizRefusalRe.MatchString(t):
		return "refuse"
	case bizSaysYes(t) && !gunNegRe.MatchString(t):
		return "accept"
	}
	return ""
}

// bizEndTalk (2.2.41): the "end" outcome: the player sent them away without an answer. A crew that came to shake
// him down takes it as a refusal; anyone else leaves (the plan's follow-up is said in their notes).
func bizEndTalk(ev *bizEvent, why string) string {
	if ev == nil || ev.Result == nil {
		return ""
	}
	if ev.IfNoDo == "attack" {
		return bizResolve(ev, false, why+" (brushed off)")
	}
	if !ev.Result.CompareAndSwap(0, 3) {
		return ""
	}
	if ev.Life != nil {
		ev.Life.mu.Lock()
		ev.Life.Selected = "end"
		ev.Life.mu.Unlock()
		ev.Life.stage("Executing Outcome")
	}
	bizDecidedChoice(ev, "end")
	for _, id := range ev.IDs {
		addMemory(id, fmt.Sprintf("At %s, %s didn't give you an answer (%s): you left it for now.", ev.Place, playerName(), why))
	}
	emitEvent("business_event", map[string]any{"place": ev.Place, "group": ev.Group, "stage": "ended"}, ev.Leader, "player",
		EmitOpts{Text: fmt.Sprintf("At %s, %s left without an answer from %s", ev.Place, ev.Group, playerName()), Importance: 3, TTL: 20 * time.Minute})
	docWrite("intel", fmt.Sprintf("business event at %s: ended without a decision (%s)", ev.Place, why))
	return ev.Group + ": they leave without an answer"
}

// bizDecidedChoice: the quest's decision takes the outcome's branch.
func bizDecidedChoice(ev *bizEvent, choice string) {
	if ev == nil || ev.QuestID == "" {
		return
	}
	questMu.Lock()
	defer questMu.Unlock()
	q := questByID[ev.QuestID]
	if q == nil {
		return
	}
	idx := map[string]int{"accept": 1, "refuse": 2, "end": 3}[choice]
	if idx == 0 {
		return
	}
	for _, o := range q.Objectives {
		if o.ID == "decide" && pStr(o, "chosen") == "" {
			k := q.ID + "/" + o.ID
			qSigMu.Lock()
			sigOfLocked(k).Chosen = idx
			qSigMu.Unlock()
		}
	}
}

// ---------------------------------------------------------------- the watchdog (runs alongside bizWalkUp)

// bizWatchdog: the visit must be interactive within 60 s when you're there; it says what it's waiting for.
func bizWatchdog(ev *bizEvent) {
	l := ev.Life
	if l == nil {
		return
	}
	for {
		time.Sleep(time.Second)
		if ev.Result != nil && ev.Result.Load() != 0 {
			return
		}
		if l.has("Over") || l.has("Resolved") { // (2.2.52) gone already: "waiting for the leader" was shown after they'd left
			l.wait("")
			return
		}
		el := time.Since(l.Created)
		s := currentWorld()
		if s == nil {
			l.wait("the game isn't sending its state (paused, loading, or in a cutscene)")
			continue
		}
		lp, ok := s.ped(ev.Leader)
		switch {
		case !ok:
			l.wait("the leader isn't in the game (not streamed in yet)")
		case lp.Dead:
			l.wait("the leader is down")
			return
		}
		if l.has("In Conversation") || ev.Hostile {
			return
		}
		d := 1e9
		if ok {
			d = math.Hypot(lp.X-s.Player.X, lp.Y-s.Player.Y)
		}
		st := locoNow(ev.Leader)
		switch {
		case el > 15*time.Second && el < 16*time.Second && len(ev.IDs) == 0:
			l.wait("no visitor could be made yet")
		case el > 30*time.Second && el < 31*time.Second && ok && d > 6 && (st.State == "failed" || st.State == "" || st.State == "cancelled"):
			l.mu.Lock()
			l.Retries++
			l.mu.Unlock()
			for _, id := range ev.IDs {
				sendCmd("ACT", "approach", id, noID, "")
			}
			l.wait("their walk to you stopped (" + firstNonEmpty(st.Why, st.State, "no walk") + "): asked again")
		case el > 60*time.Second && el < 61*time.Second && !l.has("Arrived"):
			why := "the visitors haven't reached you"
			if ok {
				why = fmt.Sprintf("the leader is %.0f m away (walk: %s %s)", d, firstNonEmpty(st.State, "none"), st.Why)
			}
			l.wait("not interactive after 60 s: " + why)
			docWrite("intel", fmt.Sprintf("business event at %s: %s", ev.Place, l.Waiting))
		}
	}
}

// bizArrivedCheck: Arrived only when the leader is in the game, alive, within talking distance and stopped.
func bizArrivedCheck(ev *bizEvent, s *Snapshot) bool {
	if ev.Life == nil || ev.Life.has("Arrived") || s == nil {
		return ev.Life != nil && ev.Life.has("Arrived")
	}
	lp, ok := s.ped(ev.Leader)
	if !ok || lp.Dead || lp.Down {
		return false
	}
	tx, ty := s.Player.X, s.Player.Y
	if ev.Target != "" && ev.Target != "player" {
		if t, ok := s.ped(ev.Target); ok {
			tx, ty = t.X, t.Y
		}
	}
	d := math.Hypot(lp.X-tx, lp.Y-ty)
	st := locoNow(ev.Leader)
	if d <= 4 || (d <= 6 && st.State != "started" && st.State != "recovery") {
		ev.Life.stage("Arrived")
		ev.Life.mark(fmt.Sprintf("Visitors arrived (%.1f m)", d))
		ev.Life.wait("")
		return true
	}
	return false
}

// bizConversationCheck: In Conversation once their opening was really said (delivered, not queued).
func bizConversationCheck(ev *bizEvent) {
	if ev.Life == nil || ev.Life.has("In Conversation") {
		return
	}
	if !bizSaidAt(ev).IsZero() { // (2.2.44) any of them said it (the leader's opening, or their first line)
		ev.Life.stage("In Conversation")
		ev.Life.mark("Opening dialogue delivered")
		ev.Life.stage("Awaiting Player Decision")
	}
}

// ---------------------------------------------------------------- the Director page

func bizView(ev *bizEvent, s *Snapshot) map[string]any {
	l := ev.Life
	m := map[string]any{"title": "Business Visit: " + capFirst(ev.Group), "place": ev.Place, "kind": ev.Kind, "purpose": ev.Purpose, "deal": ev.Deal}
	var people []map[string]any
	for i, id := range ev.IDs {
		p := map[string]any{"name": npcName(id), "role": map[bool]string{true: "leader", false: "with them"}[id == ev.Leader || (i == 0 && ev.Leader == "")]}
		if s != nil {
			if q, ok := s.ped(id); ok {
				p["distance_m"] = math.Round(s.distToPlayer(q))
				p["down"] = q.Dead || q.Down
			}
		}
		people = append(people, p)
	}
	m["participants"] = people
	m["outcomes"] = ev.Outcomes
	if q, ok := bizQuestOf(ev); ok {
		var st []map[string]any
		for _, o := range q.Objectives {
			st = append(st, map[string]any{"id": o.ID, "description": o.Description, "status": o.Status})
		}
		m["quest"] = map[string]any{"id": q.ID, "status": q.Status, "stages": st}
	}
	if ci, ok := lastIntentByKey(intentKeyOf(ev.Leader)); ok {
		st := ci.State
		if !ci.DeliveredAt.IsZero() {
			st = "delivered"
		}
		m["intent"] = st
	}
	if l != nil {
		l.mu.Lock()
		m["stage"] = ""
		if len(l.Stages) > 0 {
			m["stage"] = l.Stages[len(l.Stages)-1].Name
		}
		m["stages"] = append([]bizStage(nil), l.Stages...)
		m["timeline"] = append([]string(nil), l.Timeline...)
		m["elapsed_s"] = math.Round(time.Since(l.Created).Seconds())
		m["waiting"] = l.Waiting
		m["required"], m["spawned"] = l.Required, l.Spawned
		m["vehicles_wanted"], m["vehicles_made"] = l.CarsWanted, l.CarsMade
		m["retries"] = l.Retries
		m["fast_path"] = l.FastPath
		m["selected_outcome"] = l.Selected
		m["negotiating"] = l.Negotiating
		l.mu.Unlock()
	}
	return m
}

var (
	storyBizMu sync.Mutex
	storyBiz   = map[int]*bizEvent{}
)

func storyBizLink(ev *bizEvent) {
	storyMu.Lock()
	id := storySeq
	storyMu.Unlock()
	storyBizMu.Lock()
	storyBiz[id] = ev
	storyBizMu.Unlock()
}

func storyBizOf(id int) *bizEvent {
	storyBizMu.Lock()
	defer storyBizMu.Unlock()
	return storyBiz[id]
}
