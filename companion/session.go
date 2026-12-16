package main

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// Session continuity (1.29): when the game is closed and started again, the people who were following you,
// guarding you or waiting for you come back: they're brought back next to you (out of sight first, then they
// walk up) and pick up where they left off (following / bodyguard). Followers are persistent characters, so
// their record, memories and the follower state survive the restart. A persistent follower the game drops
// during play (despawned, not dead) is brought back the same way instead of being let go.

var (
	restoreMu   sync.Mutex
	restoreBusy bool
	lostRetry   = map[string]time.Time{}
)

// restoreCompanions: run on every game connection; waits until you're in the game.
func restoreCompanions() {
	restoreMu.Lock()
	if restoreBusy {
		restoreMu.Unlock()
		return
	}
	restoreBusy = true
	restoreMu.Unlock()
	defer func() { restoreMu.Lock(); restoreBusy = false; restoreMu.Unlock() }()
	// in the game, with a player in the world, for a few seconds (loading screens, the intro)
	stable := 0
	for t0 := time.Now(); time.Since(t0) < 15*time.Minute; time.Sleep(time.Second) {
		s := currentWorld()
		if s != nil && gameActive() && (s.Player.X != 0 || s.Player.Y != 0) {
			stable++
		} else {
			stable = 0
		}
		if stable >= 6 {
			break
		}
	}
	if stable < 6 {
		return
	}
	var back []string
	// (2.1) a companion who couldn't be brought in on the first go (the spawner answered "failed" at startup:
	// nobody showed up near you) is tried again: 4 more rounds, 10 s apart
	var missing []NPC
	for _, n := range personas() {
		if !(n.Following || n.Guard) || n.VNID == "" {
			continue
		}
		if restoreOne(n) {
			back = append(back, n.Name)
		} else {
			missing = append(missing, n)
		}
		time.Sleep(2 * time.Second)
	}
	for round := 0; round < 4 && len(missing) > 0; round++ {
		time.Sleep(10 * time.Second)
		var still []NPC
		for _, n := range missing {
			cur, ok := personaByKey(n.Key)
			if !ok || !(cur.Following || cur.Guard) || cur.Deceased {
				continue
			}
			if restoreOne(cur) {
				back = append(back, cur.Name)
				logf("restore %s: brought in on try %d", cur.Name, round+2)
			} else {
				still = append(still, cur)
			}
			time.Sleep(2 * time.Second)
		}
		missing = still
	}
	if len(back) > 0 {
		uiToast(fmt.Sprintf("Back with you: %s", joinNames(back)))
		publish("action", "", "Picked up where you left off: "+joinNames(back)+" are with you again", nil)
	}
}

var regroupBusy bool

// regroupAfterRespawn (2.0.74): after you're busted or wasted the game puts you back at a police station or
// hospital. Once you're up and standing there (alive, not being arrested, in the same spot for 4 s), every
// follower and bodyguard is brought to you the same way as when you load into the game (restoreOne: next to
// you, out of sight first, then they walk up, and their follow / bodyguard package again). Companions who
// died stay dead. Only when the game actually moved you (100 m+); after a quick get-up where you fell, nothing.
func regroupAfterRespawn(why string, x0, y0 float64) {
	restoreMu.Lock()
	if regroupBusy {
		restoreMu.Unlock()
		return
	}
	regroupBusy = true
	restoreMu.Unlock()
	defer func() { restoreMu.Lock(); regroupBusy = false; restoreMu.Unlock() }()
	var lx, ly float64
	stable := 0
	for t0 := time.Now(); stable < 4; time.Sleep(time.Second) {
		if time.Since(t0) > 5*time.Minute {
			return
		}
		s := currentWorld()
		if s == nil || !gameActive() || s.Player.PDead || s.Player.Arr || (s.Player.X == 0 && s.Player.Y == 0) {
			stable = 0
			continue
		}
		if math.Hypot(s.Player.X-lx, s.Player.Y-ly) < 5 {
			stable++
		} else {
			stable = 0
		}
		lx, ly = s.Player.X, s.Player.Y
	}
	if math.Hypot(lx-x0, ly-y0) < 100 {
		return
	}
	var back []string
	for _, n := range personas() {
		if !(n.Following || n.Guard) || n.VNID == "" || n.Deceased {
			continue
		}
		if s := currentWorld(); s != nil {
			if e, ok := inWorld(s, n); ok {
				if p, ok := s.ped(e); ok && p.Dead {
					continue
				}
			}
		}
		if restoreOne(n) {
			back = append(back, n.Name)
		}
		time.Sleep(2 * time.Second)
	}
	if len(back) > 0 {
		docWrite("companions", "after "+why+": "+joinNames(back)+" brought to you")
		publish("action", "", joinNames(back)+" caught up with you after you were "+why, nil)
	}
}

// restoreOne: bring one follower / bodyguard back next to the player and set them following again.
func restoreOne(n NPC) bool {
	s := currentWorld()
	if s == nil {
		return false
	}
	id := ""
	if e, ok := inWorld(s, n); ok {
		id = e
		if p, ok := s.ped(e); ok && s.distToPlayer(p) > 40 {
			r, err := recallPersona(n.VNID, true)
			if err != nil {
				return false
			}
			id = r.Entity
		}
	} else {
		r, err := recallPersona(n.VNID, true)
		if err != nil {
			logf("restore %s: %v", n.Name, err)
			return false
		}
		id = r.Entity
	}
	if id == "" {
		return false
	}
	time.Sleep(1500 * time.Millisecond)
	x := npcSnapshot(id)
	if n.Captive {
		sendCmd("ACT", "follow", x.ID, noID, "") // (2.0.31) still held at gunpoint: the plain follower package
	} else if n.Guard {
		act("bodyguard", x, "", "")
	} else {
		act("follow", x, "", "")
	}
	setFollowing(id, true, n.Guard)
	addMemory(n.Key, "You're with "+playerName()+" again, picking up where you left off.")
	return true
}

// companionDropped: a persistent follower the game dropped (not dead) comes back; others are let go.
func companionDropped(id string) bool {
	n := npcSnapshot(id)
	if n.VNID == "" || !(n.Following || n.Guard) {
		return false
	}
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(id); ok && p.Dead {
			return false
		}
	}
	restoreMu.Lock()
	if t, ok := lostRetry[n.Key]; ok && time.Since(t) < 3*time.Minute {
		restoreMu.Unlock()
		return false // dropped again right away: let them go
	}
	lostRetry[n.Key] = time.Now()
	restoreMu.Unlock()
	go func() {
		time.Sleep(3 * time.Second)
		if restoreOne(npcSnapshot(n.Key)) {
			publish("action", n.Name, n.Name+" was dropped by the game and is back with you", nil)
		}
	}()
	return true
}

func joinNames(l []string) string {
	switch len(l) {
	case 0:
		return ""
	case 1:
		return l[0]
	}
	out := l[0]
	for i := 1; i < len(l)-1; i++ {
		out += ", " + l[i]
	}
	return out + " and " + l[len(l)-1]
}
