package main

import (
	"sync"
	"time"
)

// (2.2.52) An HP drop alone isn't someone hitting them. Near a gang spot, men who'd just come into range lost
// health with nobody near them (the game setting their health as they spawn, or something out of sight), and
// each was told they'd been "hit, hard (a punch or a blow), out of nowhere": "AYE, my jaw! Who the fuck just hit
// me?", squaring up to Jason, who hadn't touched anyone. A hit now needs something the game shows: you damaged
// them, a car, a shot just now, a stun or knock-down, or someone right next to them fighting. And none in their
// first 10 seconds in range.

var (
	pedSeenMu sync.Mutex
	pedSeenAt = map[string]time.Time{}
)

// notePedsSeen: when each ped first came into range (forgotten a minute after they leave).
func notePedsSeen(s *Snapshot) {
	now := time.Now()
	pedSeenMu.Lock()
	defer pedSeenMu.Unlock()
	cur := map[string]bool{}
	for _, p := range s.Peds {
		cur[p.ID] = true
		if _, ok := pedSeenAt[p.ID]; !ok {
			pedSeenAt[p.ID] = now
		}
	}
	for id, t := range pedSeenAt {
		if !cur[id] && now.Sub(t) > time.Minute {
			delete(pedSeenAt, id)
		}
	}
	if len(pedSeenAt) > 4000 {
		pedSeenAt = map[string]time.Time{}
	}
}

func justArrived(id string) bool {
	pedSeenMu.Lock()
	defer pedSeenMu.Unlock()
	t, ok := pedSeenAt[id]
	return !ok || time.Since(t) < 10*time.Second
}

// hurtHasCause: what the game shows that could have hurt them, this moment.
func hurtHasCause(s *Snapshot, p Ped) bool {
	if p.Dmg || p.Hitv || p.Stun || p.Ragdoll || p.Down || p.Wr {
		return true
	}
	if time.Since(lastAnyShot) < 2*time.Second {
		return true
	}
	if s == nil {
		return false
	}
	for _, o := range s.Peds {
		if o.ID == p.ID || o.Dead {
			continue
		}
		if (o.Mel || o.Shoot || (o.Combat && o.Tgt == p.ID)) && pedDist(o, p) <= 4 {
			return true
		}
	}
	if s.Player.Combat || s.Player.Shooting {
		dx, dy, dz := s.Player.X-p.X, s.Player.Y-p.Y, s.Player.Z-p.Z
		if dx*dx+dy*dy+dz*dz <= 16 {
			return true
		}
	}
	return false
}
