package main

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Speech turns (1.6). Every NPC line that isn't the player's own business used to start its own LLM request
// the moment it was asked for: five triggers in two seconds made five lines in parallel that then played back
// to back. Now each one is a request to speak. At most one line plays and one is being prepared; waiting
// requests are ranked, merged and expired:
//
//	P0 player     player input, Continue. Waits 30 s; never merged or capped.
//	P1 directed   direct narration not fired by a trigger, Game Master cues. Waits 15 s (cues never expire).
//	P2 urgent     anything a trigger fires. Waits 10 s; repeats of the same trigger merge.
//	P3 reaction   reactions to events, vanilla lines. Waits 8 s; reactions waiting together get one reply to the newest.
//	P4 continue   NPC-to-NPC replies. Waits 6 s; ends after max chain depth.
//
// Max recent speech per window caps P2-P4. A higher priority replaces a line still being written (it's
// dropped before it speaks), never one speaking.

const (
	P0Player = iota
	P1Directed
	P2Urgent
	P3Reaction
	P4Continuation
)

var prioNames = []string{"player", "directed", "urgent", "reaction", "continuation"}

// SpeechTurn describes a line's turn to its prompt (speech_turn) and lets it see whether it was replaced.
type SpeechTurn struct {
	Mode       string   // player, directed, urgent, reaction, continuation
	Merged     int      // requests this line answers (1 = just its own)
	Depth      int      // NPC-to-NPC replies so far
	AlsoEvents []string // the other merged requests
	cancelled  atomic.Bool
}

func (t *SpeechTurn) Cancelled() bool { return t != nil && t.cancelled.Load() }

func (t *SpeechTurn) vars() map[string]any {
	if t == nil {
		return map[string]any{"mode": "player", "merged_count": 1, "conversation_depth": 0, "also_events": []any{}}
	}
	ev := []any{}
	for _, e := range t.AlsoEvents {
		ev = append(ev, e)
	}
	return map[string]any{"mode": t.Mode, "merged_count": t.Merged, "conversation_depth": t.Depth, "also_events": ev}
}

type speakReq struct {
	prio   int
	key    string // merge key (P2: the trigger)
	text   string // what it answers (for merging)
	at     time.Time
	ttl    time.Duration // 0 = never expires
	depth  int
	run    func(t *SpeechTurn)
	also   []string
	merged int
}

var (
	turnMu      sync.Mutex
	turnQ       []*speakReq
	turnWake    = make(chan struct{}, 1)
	turnCur     *speakReq
	turnCurT    *SpeechTurn
	recentLines []time.Time
	p0Active    atomic.Int32
)

func wakeTurns() {
	select {
	case turnWake <- struct{}{}:
	default:
	}
}

// requestSpeak queues a request to speak. key merges repeats (P2); text is what it answers.
func requestSpeak(prio int, key, text string, depth int, run func(t *SpeechTurn)) {
	ttl := []time.Duration{30 * time.Second, 15 * time.Second, 10 * time.Second, 8 * time.Second, 6 * time.Second}[prio]
	if prio == P1Directed && key == "gm" {
		ttl = 0
	}
	if prio == P4Continuation && depth > C().MaxChainDepth {
		return
	}
	if prio == P0Player {
		// the player never waits behind anyone: it runs now, and replaces a line still being written
		turnMu.Lock()
		if turnCurT != nil {
			turnCurT.cancelled.Store(true)
		}
		turnMu.Unlock()
		p0Active.Add(1)
		go func() {
			defer p0Active.Add(-1)
			defer wakeTurns()
			run(&SpeechTurn{Mode: "player", Merged: 1, Depth: depth})
		}()
		return
	}
	turnMu.Lock()
	if prio == P2Urgent && key != "" {
		for _, r := range turnQ {
			if r.prio == P2Urgent && r.key == key {
				r.merged++
				r.also = append(r.also, text)
				turnMu.Unlock()
				return
			}
		}
	}
	turnQ = append(turnQ, &speakReq{prio: prio, key: key, text: text, at: time.Now(), ttl: ttl, depth: depth, run: run, merged: 1})
	// a higher priority replaces a line still being written (never one already speaking)
	if turnCur != nil && prio < turnCur.prio && turnCurT != nil {
		turnCurT.cancelled.Store(true)
	}
	turnMu.Unlock()
	wakeTurns()
}

// nextTurn picks the request to prepare now (nil = none ready).
func nextTurn() *speakReq {
	turnMu.Lock()
	defer turnMu.Unlock()
	now := time.Now()
	live := turnQ[:0]
	for _, r := range turnQ {
		if r.ttl == 0 || now.Sub(r.at) < r.ttl {
			live = append(live, r)
		}
	}
	turnQ = live
	if len(turnQ) == 0 {
		return nil
	}
	sort.SliceStable(turnQ, func(i, j int) bool {
		if turnQ[i].prio != turnQ[j].prio {
			return turnQ[i].prio < turnQ[j].prio
		}
		return turnQ[i].at.Before(turnQ[j].at)
	})
	r := turnQ[0]
	// a story conversation is playing: nothing but the player's own business talks over it
	if storyTalking() && r.prio > P0Player {
		return nil
	}
	// the cap on triggers, reactions and replies
	if r.prio >= P2Urgent {
		c := C()
		win := time.Duration(c.RecentSpeechWinS) * time.Second
		k := recentLines[:0]
		for _, t := range recentLines {
			if now.Sub(t) < win {
				k = append(k, t)
			}
		}
		recentLines = k
		if c.MaxRecentSpeech > 0 && len(recentLines) >= c.MaxRecentSpeech {
			return nil
		}
	}
	turnQ = turnQ[1:]
	// reactions waiting together: one reply to the newest, the others listed
	if r.prio == P3Reaction {
		var rest []*speakReq
		var others []*speakReq
		for _, q := range turnQ {
			if q.prio == P3Reaction {
				others = append(others, q)
			} else {
				rest = append(rest, q)
			}
		}
		if len(others) > 0 {
			newest := others[len(others)-1]
			for _, q := range append([]*speakReq{r}, others[:len(others)-1]...) {
				newest.also = append(newest.also, q.text)
				newest.merged += q.merged
			}
			r = newest
			turnQ = rest
		}
	}
	if r.prio >= P2Urgent {
		recentLines = append(recentLines, now)
	}
	return r
}

// runTurns: the scheduler. One request is prepared at a time, and the next isn't prepared while more than one
// line is waiting to be played.
func runTurns() {
	tick := time.NewTicker(250 * time.Millisecond)
	for {
		select {
		case <-turnWake:
		case <-tick.C:
		}
		for {
			if len(speechQ) > 1 || p0Active.Load() > 0 {
				break // one playing, one ready (or the player's line being written): wait
			}
			r := nextTurn()
			if r == nil {
				break
			}
			t := &SpeechTurn{Mode: prioNames[r.prio], Merged: r.merged, Depth: r.depth, AlsoEvents: r.also}
			turnMu.Lock()
			turnCur, turnCurT = r, t
			turnMu.Unlock()
			func() {
				defer func() {
					if e := recover(); e != nil {
						logf("speech turn: %v", e)
					}
				}()
				r.run(t)
			}()
			turnMu.Lock()
			turnCur, turnCurT = nil, nil
			turnMu.Unlock()
		}
	}
}

// purgeTurns: PurgeDialogue: drop every waiting request and the line being written.
func purgeTurns() {
	turnMu.Lock()
	turnQ = nil
	if turnCurT != nil {
		turnCurT.cancelled.Store(true)
	}
	turnMu.Unlock()
}

func turnsStatus() map[string]any {
	turnMu.Lock()
	defer turnMu.Unlock()
	var q []map[string]any
	for _, r := range turnQ {
		q = append(q, map[string]any{"priority": "P" + string(rune('0'+r.prio)) + "-" + prioNames[r.prio], "text": truncate(r.text, 80), "merged": r.merged, "waiting_s": int(time.Since(r.at).Seconds())})
	}
	cur := ""
	if turnCur != nil {
		cur = prioNames[turnCur.prio] + ": " + truncate(turnCur.text, 80)
	}
	return map[string]any{"waiting": q, "preparing": cur}
}

// storyTalking: the game is playing a scripted (story) conversation right now.
func storyTalking() bool {
	s := currentWorld()
	return s != nil && s.Player.Conv
}
