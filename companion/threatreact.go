package main

// (2.2.50) When someone attacks the player, ViceNet's people who AREN'T companions get the game's normal response
// back, and the ones who are at least the player's friends fight the attackers. Debbie, let go a minute earlier and
// walking to her car (ViceNet's walk, its talk package, calmed next to the player), stood through a nemesis ambush:
// no fear, no help. Companions keep their own fight handling (companions_fight); this is everyone else ViceNet knows.

import (
	"fmt"
	"math"
	"sync"
	"time"
)

const (
	threatNearM  = 45.0 // people this close to the player are in it
	threatFoesM  = 90.0 // attackers this close to the player count
	defendEveryS = 8    // an ally's attack order is renewed at most this often
)

var (
	threatMu     sync.Mutex
	threatActed  = map[string]time.Time{} // ped id -> when they were last told (react / attack)
	threatWasOn  bool
	threatLogged = map[string]bool{}
)

func runThreatReact() {
	for {
		time.Sleep(time.Second)
		if !isConnected() || !gameActive() {
			continue
		}
		c := C()
		if !c.FriendsDefend && !c.BystandersReact {
			continue
		}
		threatTick(currentWorld(), c.FriendsDefend, c.BystandersReact)
	}
}

// playerAttackers: people fighting the player (or one of the player's companions) near them.
func playerAttackers(s *Snapshot) []Ped {
	comp := map[string]bool{}
	for _, p := range s.Peds {
		if p.Follower || p.Guard {
			comp[p.ID] = true
		}
	}
	var out []Ped
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Follower || p.Guard || !p.Combat {
			continue
		}
		if p.Tgt != "player" && !comp[p.Tgt] {
			continue
		}
		// (2.2.57) really attacking: shooting, swinging, aiming, or coming at them. The game leaves people flagged
		// "in combat" with the player long after a fight (your own staff too): that kept everyone around let go of,
		// and the panic going, for minutes after it was over.
		if !attackingPlayer(s, p) {
			continue
		}
		if s.distToPlayer(p) <= threatFoesM {
			out = append(out, p)
		}
	}
	return out
}

func isPlayerFriendLevel(key string) bool {
	switch relationLevel(getRelation(key, "player")) {
	case "friend", "close friend", "confidant":
		return true
	}
	return false
}

func threatTick(s *Snapshot, defend, react bool) {
	if s == nil {
		return
	}
	foes := playerAttackers(s)
	threatMu.Lock()
	defer threatMu.Unlock()
	if len(foes) == 0 {
		if threatWasOn {
			threatActed, threatLogged, threatWasOn = map[string]time.Time{}, map[string]bool{}, false
		}
		return
	}
	threatWasOn = true
	foe := map[string]bool{}
	for _, f := range foes {
		foe[f.ID] = true
	}
	now := time.Now()
	for _, q := range s.Peds {
		if q.Dead || !q.Human || q.Follower || q.Guard || q.Prot || q.Veh || foe[q.ID] {
			continue
		}
		if s.distToPlayer(q) > threatNearM {
			continue
		}
		n := npcSnapshot(q.ID)
		if n.Key == "" || n.Following || n.Guard || n.Police || n.Deceased || bizVisitorOf(q.ID) != nil {
			continue // only ViceNet's own people; a visit's crew has its own rules
		}
		if defend && isPlayerFriendLevel(n.Key) {
			if q.Combat && q.Tgt != "player" && foe[q.Tgt] {
				continue // already on one of them
			}
			if now.Sub(threatActed[q.ID]) < defendEveryS*time.Second {
				continue
			}
			var best Ped
			bd := math.MaxFloat64
			for _, f := range foes {
				if d := math.Hypot(f.X-q.X, f.Y-q.Y); d < bd {
					best, bd = f, d
				}
			}
			threatActed[q.ID] = now
			dropTalk(q.ID)
			sendCmd("ACT", "attack", q.ID, best.ID, "")
			if !threatLogged[q.ID] {
				threatLogged[q.ID] = true
				fn := npcName(best.ID)
				docWrite("combat", fmt.Sprintf("%s (your %s, not with you) takes on %s, who is after you", n.Name, relationLevel(getRelation(n.Key, "player")), fn))
				addMemory(n.Key, fmt.Sprintf("%s was attacked right near you, and you jumped in on %s's side against %s.", playerName(), playerName(), fn))
			}
			continue
		}
		if react && !threatLogged[q.ID] {
			threatLogged[q.ID] = true
			threatActed[q.ID] = now
			dropTalk(q.ID)
			near := foes[0]
			for _, f := range foes {
				if math.Hypot(f.X-q.X, f.Y-q.Y) < math.Hypot(near.X-q.X, near.Y-q.Y) {
					near = f
				}
			}
			sendCmd("ACT", "react", q.ID, near.ID, "")
			docWrite("combat", n.Name+": trouble right near them: ViceNet lets go, the game's own reactions take over")
		}
	}
}

// threatHolds: ViceNet let go of them for trouble in the last 45 s: its own walks and errands wait.
func threatHolds(id string) bool {
	threatMu.Lock()
	defer threatMu.Unlock()
	t, ok := threatActed[id]
	return ok && time.Since(t) < 45*time.Second
}
