package main

import (
	"sync"
	"time"
)

// Bio budget (2.0.31): in a packed bar or club, everyone in range got a quick bio at once (30 calls in one
// second). Now at most 10 bios (quick or full) start in any 5 minutes; the rest wait until the window has room.
// The person the player talks to is the exception: theirs is always made.

var (
	bioBudgetMu sync.Mutex
	bioStarts   []time.Time
	playerTalk  = map[string]time.Time{} // NPC key/entity -> when the player last spoke to them
	bioHeldLog  time.Time
)

const (
	bioBudgetN      = 10
	bioBudgetWindow = 5 * time.Minute
)

// markPlayerTalk: the player just spoke to this person (their bio isn't held back).
func markPlayerTalk(id string) {
	if id == "" || id == "player" || id == noID {
		return
	}
	n := npcSnapshot(id)
	bioBudgetMu.Lock()
	playerTalk[id] = time.Now()
	if n.Key != "" {
		playerTalk[n.Key] = time.Now()
	}
	bioBudgetMu.Unlock()
}

// bioAllowed: may a bio for this person start now? Takes a slot when yes.
func bioAllowed(id, key string) bool {
	bioBudgetMu.Lock()
	defer bioBudgetMu.Unlock()
	now := time.Now()
	keep := bioStarts[:0]
	for _, t := range bioStarts {
		if now.Sub(t) < bioBudgetWindow {
			keep = append(keep, t)
		}
	}
	bioStarts = keep
	talked := false
	for _, k := range []string{id, key} {
		if t, ok := playerTalk[k]; ok && now.Sub(t) < 2*time.Minute {
			talked = true
		}
	}
	max := C().BioBudget
	if max <= 0 {
		max = bioBudgetN
	}
	if !talked && len(bioStarts) >= max {
		if now.Sub(bioHeldLog) > time.Minute {
			bioHeldLog = now
			logf("bios: %d started in the last 5 minutes; the rest wait (the person you talk to always gets one)", len(bioStarts))
		}
		return false
	}
	bioStarts = append(bioStarts, now)
	return true
}
