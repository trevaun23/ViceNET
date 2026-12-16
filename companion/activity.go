package main

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"
)

// What the player does (short-lived events NPCs notice) and NPCs talking through fights.

var (
	actMu       sync.Mutex
	hpRiseFrom  int
	hpRiseAt    time.Time
	lastOutfit  int64
	lastVehicle int64
)

// playerActivity: one "player_activity" event (also used by labelled scripts: "activity: bought food").
func playerActivity(activity, detail string, importance int) {
	if !C().PlayerActivities {
		return
	}
	text := playerName() + " " + activity
	if detail != "" {
		text += " (" + detail + ")"
	}
	emitEvent("player_activity", map[string]any{"activity": activity, "detail": detail}, "player", "", EmitOpts{Text: text, ShortLived: true, Importance: importance})
}

// detectActivities runs with every snapshot pair (events.go).
func detectActivities(prev, cur *Snapshot) {
	pl, pp := cur.Player, prev.Player
	actMu.Lock()
	defer actMu.Unlock()
	// clothes: the story characters' outfit hash changes when they change clothes
	if pl.Outfit != 0 && lastOutfit != 0 && pl.Outfit != lastOutfit && !pl.Combat {
		go playerActivity("changed clothes", "", 2)
	}
	if pl.Outfit != 0 {
		lastOutfit = pl.Outfit
	}
	// health going up out of a fight: eating, drinking or patching up
	if pl.HP > pp.HP && !pl.Combat && pl.MaxHP == pp.MaxHP {
		if time.Since(hpRiseAt) > 10*time.Second {
			hpRiseFrom = pp.HP
		}
		hpRiseAt = time.Now()
	} else if hpRiseFrom > 0 && time.Since(hpRiseAt) > 2*time.Second {
		if gain := pp.HP - hpRiseFrom; gain >= 15 {
			what := "ate or drank something"
			if loc := locationAt(pl.X, pl.Y, pl.Interior, 0, 0); loc.Building != "" {
				what += " at " + loc.Building
			}
			go playerActivity(what, fmt.Sprintf("+%d health", gain), 1)
		}
		hpRiseFrom = 0
	}
	// a different car than last time
	if pl.Veh && !pp.Veh && pl.VehModel != 0 && pl.VehModel != lastVehicle && lastVehicle != 0 {
		go playerActivity("got into a different vehicle", "", 1)
	}
	if pl.Veh && pl.VehModel != 0 {
		lastVehicle = pl.VehModel
	}
	// walking into a shop, bar, restaurant...
	if pl.Interior != 0 && pp.Interior == 0 {
		if loc := locationAt(pl.X, pl.Y, pl.Interior, 0, 0); loc.Building != "" {
			go playerActivity("walked into "+loc.Building, "", 1)
		}
	}
}

// labelled scripts: a label starting with "activity:" is something the player did, not a random event
func scriptActivity(label string) bool {
	l := strings.TrimSpace(label)
	if !strings.HasPrefix(strings.ToLower(l), "activity:") {
		return false
	}
	playerActivity(strings.TrimSpace(l[len("activity:"):]), "", 2)
	return true
}

// runCombatChatter: in a fight, someone says something every CombatChatterS seconds (combat role:
// short, urgent lines). Followers first, then whoever is fighting near the player.
func runCombatChatter() {
	t := time.NewTicker(2 * time.Second)
	var last time.Time
	for range t.C {
		c := C()
		s := currentWorld()
		if !c.CombatChatter || s == nil || !isConnected() || speechBusy() {
			continue
		}
		gap := time.Duration(c.CombatChatterS) * time.Second
		if gap < 4*time.Second {
			gap = 4 * time.Second
		}
		if time.Since(last) < gap {
			continue
		}
		var fighting, followers []Ped
		anyFight := s.Player.Combat || s.Player.Shooting
		for _, p := range s.Peds {
			if p.Dead || !p.Human || s.distToPlayer(p) > 35 {
				continue
			}
			if p.Combat || p.Shoot {
				anyFight = true
				fighting = append(fighting, p)
			}
			if p.Follower {
				followers = append(followers, p)
			}
		}
		if !anyFight {
			continue
		}
		pool := followers
		if len(pool) == 0 || rand.Intn(3) == 0 {
			pool = append(pool, fighting...)
		}
		if len(pool) == 0 {
			continue
		}
		// (1.16.2) up to two people shout per beat, at each other and at their enemies, not only at the player
		rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		said := 0
		for _, p := range pool {
			if said >= 2 {
				break
			}
			busyMu.Lock()
			b := busy[p.ID]
			busyMu.Unlock()
			if b {
				continue
			}
			target, situation := "player", "The fight is still going on around you"
			switch {
			case p.Follower:
				situation = "You're fighting alongside " + playerName()
				if e, ok := nearestFoe(s, p, fighting); ok && rand.Intn(2) == 0 {
					target, situation = e.ID, "You're fighting alongside "+playerName()+"; shout at this enemy"
				}
			case p.Rel >= 4:
				situation = "You're fighting " + playerName()
				if a, ok := nearestFoe(s, p, fighting); ok && rand.Intn(3) == 0 {
					target, situation = a.ID, "You're in a fight next to this person; shout at them (an order, a warning, panic)"
				}
			default:
				if a, ok := nearestFoe(s, p, fighting); ok {
					target, situation = a.ID, "Shooting and fighting all around; shout at this person"
				}
			}
			if s.Player.HP > 0 && s.Player.MaxHP > 0 && float64(s.Player.HP) < float64(s.Player.MaxHP)*0.4 {
				situation += "; " + playerName() + " is badly hurt"
			}
			last = time.Now()
			said++
			go npcRespond(p.ID, target, "*"+situation+". One quick shout, at most eight words.*", 99)
		}
	}
}

// nearestFoe: the closest other fighter to p (for combat shouts between NPCs).
func nearestFoe(s *Snapshot, p Ped, fighting []Ped) (Ped, bool) {
	best, bd := Ped{}, 25.0
	for _, q := range fighting {
		if q.ID == p.ID {
			continue
		}
		if d := math.Hypot(q.X-p.X, q.Y-p.Y); d < bd {
			best, bd = q, d
		}
	}
	return best, best.ID != ""
}
