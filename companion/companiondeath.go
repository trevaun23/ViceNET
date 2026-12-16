package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Companions and deaths (2.0.33): when someone dies near the player's companions (another companion, or
// anyone), the companions ALWAYS take it in: each keeps a strong memory of it, and one of them says something
// out loud right away (two deaths a moment apart make one reaction). Ambient people react through the witness
// reactions as before; the player's own people had been left out of that.

var (
	cdMu      sync.Mutex
	cdPending []string // the dead, gathered for a moment
	cdTimer   *time.Timer
)

func companionsSeeDeath(deadID string) {
	cdMu.Lock()
	cdPending = append(cdPending, deadID)
	if cdTimer == nil {
		cdTimer = time.AfterFunc(2500*time.Millisecond, flushCompanionDeaths)
	}
	cdMu.Unlock()
}

func flushCompanionDeaths() {
	cdMu.Lock()
	dead := cdPending
	cdPending, cdTimer = nil, nil
	cdMu.Unlock()
	s := currentWorld()
	if s == nil || len(dead) == 0 {
		return
	}
	var deadNames []string
	anyCompanion := false
	var dx, dy, dz float64
	for _, id := range dead {
		n := npcSnapshot(id)
		name := firstNonEmpty(n.Name, "someone")
		if p, ok := s.ped(id); ok {
			dx, dy, dz = p.X, p.Y, p.Z
			if n.Name == "" {
				name = pedLabel(p)
			}
		}
		if n.Following || n.Guard {
			anyCompanion = true
			name += " (one of your crew, out with " + playerName() + " like you)"
		}
		deadNames = append(deadNames, name)
	}
	what := strings.Join(deadNames, " and ")
	verb := "just died"
	if len(dead) == 1 {
		verb = "just died"
	}
	// the companions who are here and alive
	var comps []Ped
	isDead := map[string]bool{}
	for _, id := range dead {
		isDead[id] = true
	}
	for _, p := range s.Peds {
		if isDead[p.ID] || p.Dead || !(p.Follower || p.Guard) {
			continue
		}
		if dx != 0 || dy != 0 {
			if dist(p.X, p.Y, p.Z, dx, dy, dz) > 60 {
				continue
			}
		} else if s.distToPlayer(p) > 60 {
			continue
		}
		comps = append(comps, p)
	}
	if len(comps) == 0 {
		return
	}
	imp := 0.75
	if anyCompanion {
		imp = 0.95
	}
	for _, c := range comps {
		n := npcSnapshot(c.ID)
		mem := fmt.Sprintf("%s %s right in front of you while you were out with %s.", what, verb, playerName())
		addMemory(c.ID, mem)
		if n.Key != "" {
			storeMemory(n.Key, mem, MemoryOpts{Importance: imp, Emotion: map[bool]string{true: "grief", false: "shaken"}[anyCompanion], Tags: []string{"death", "witnessed"}, Source: "death", Actors: dead})
		}
	}
	// one of them says it out loud, now (the closest to the player)
	best := comps[0]
	for _, c := range comps[1:] {
		if s.distToPlayer(c) < s.distToPlayer(best) {
			best = c
		}
	}
	trig := fmt.Sprintf("(%s %s right next to you. React out loud NOW, in your own way: shock, grief, anger, fear, a curse, their name - whatever you really feel. One or two short sentences.)", what, verb)
	if anyCompanion {
		trig = fmt.Sprintf("(%s %s right next to you - someone who was with you and %s. This hits hard. React out loud NOW: shock, grief, rage, saying their name. One or two short sentences.)", what, verb, playerName())
	}
	id := best.ID
	requestSpeak(P1Directed, "companion-death", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
	docWrite("death", fmt.Sprintf("companions react: %s %s (%d companion(s) saw it)", what, verb, len(comps)))
}
