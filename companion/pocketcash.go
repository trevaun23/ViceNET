package main

import (
	"hash/fnv"
	"strings"
	"sync"
	"sync/atomic"
)

var gameHourNow atomic.Int32 // the game's hour, set from each snapshot (-1 before the first)

func init() { gameHourNow.Store(-1) }

// Pocket cash and a starting drink level (2.0.34). The game's own ped money can't be read safely in this build
// (GET_PED_MONEY faults, 1.3.1), so every snapshot showed $0 and every NPC was stone sober. Now each person
// carries a believable, stable amount for who they are (wealth from their model and job), plus what was
// Bucked to or from them; and some people are already a few drinks in when you meet them (late at night, a
// party type, a bartender), the rest sober.

var (
	cashMu    sync.Mutex
	cashCache = map[string]cashEntry{}
)

type cashEntry struct {
	wealth string
	base   int64
}

func idRoll(id, salt string) float64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(salt + "|" + id))
	return float64(h.Sum64()%1000000) / 1000000
}

// pocketCashFor: what this person has on them, from a stable roll for their wealth.
func pocketCashFor(id string, wealth string) int64 {
	r := idRoll(id, "cash")
	r2 := idRoll(id, "cash2")
	var lo, hi float64
	switch wealth {
	case "none":
		lo, hi = 0, 18
	case "low":
		lo, hi = 3, 90
	case "high":
		lo, hi = 60, 1400
	default:
		lo, hi = 12, 320
	}
	if r2 < 0.12 && wealth != "none" { // cards only: a few bucks at most
		return int64(r * 9)
	}
	return int64(lo + (hi-lo)*r*r) // skewed low: most carry little, some carry a wad
}

// pocketCash: carried cash for a ped id (Bucked money included), cached per wealth.
func pocketCash(id string) int64 {
	if id == "" {
		return 0
	}
	wealth, bucked := "mid", 0
	npcMu.Lock()
	if n := lookup(id); n != nil {
		wealth, bucked = wealthOf(*n, 0), n.Bucked
	}
	npcMu.Unlock()
	cashMu.Lock()
	e, ok := cashCache[id]
	if !ok || e.wealth != wealth {
		e = cashEntry{wealth: wealth, base: pocketCashFor(id, wealth)}
		if len(cashCache) > 4000 {
			cashCache = map[string]cashEntry{}
		}
		cashCache[id] = e
	}
	cashMu.Unlock()
	v := e.base + int64(bucked)
	if v < 0 {
		v = 0
	}
	return v
}

// drunkStart: how drunk someone is when ViceNet first notes it (0 for most). Late night and party people more.
func drunkStart(n NPC) float64 {
	h := int(gameHourNow.Load()) // (no world lock: this runs under the NPC lock)
	chance := 0.06
	switch {
	case h >= 22 || (h >= 0 && h < 4):
		chance = 0.30
	case h >= 18:
		chance = 0.14
	case h >= 4 && h < 11:
		chance = 0.03
	}
	low := strings.ToLower(n.Occupation + " " + strings.Join(n.Traits, " "))
	for _, w := range []string{"party", "partier", "drinker", "alcohol", "bartender", "bouncer", "club", "dj", "reckless", "hedonist", "spring break", "tourist", "wild"} {
		if strings.Contains(low, w) {
			chance += 0.15
			break
		}
	}
	if strings.Contains(low, "sober") || strings.Contains(low, "recovering") || strings.Contains(low, "religious") {
		chance = 0.01
	}
	if chance > 0.6 {
		chance = 0.6
	}
	if idRoll(n.ID, "drunk") >= chance {
		return 0
	}
	r := idRoll(n.ID, "drunk2")
	return float64(int(8 + 62*r*r)) // mostly tipsy/buzzed, now and then properly drunk
}
