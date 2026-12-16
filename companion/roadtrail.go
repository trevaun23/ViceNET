package main

import (
	"math"
	"sync"
	"time"
)

// Road trail (2.0.34b): places cars have actually driven this session (your car, and NPC drivers around
// you), remembered on a 6 m grid. When the game's road-node lookup doesn't answer (it can stop answering for
// a whole session), a car is spawned on one of these instead - and when there's none close either, a little
// way off the person anyway: a car always appears.

type trailPt struct {
	x, y, z, h float64
	at         time.Time
}

var (
	trailMu sync.Mutex
	trail   = map[[2]int]trailPt{}
)

func noteRoadTrail(s *Snapshot) {
	if s == nil {
		return
	}
	add := func(x, y, z, h float64) {
		k := [2]int{int(math.Floor(x / 6)), int(math.Floor(y / 6))}
		trail[k] = trailPt{x, y, z, h, time.Now()}
	}
	trailMu.Lock()
	defer trailMu.Unlock()
	if s.Player.Veh && s.Player.Speed > 3 {
		add(s.Player.X, s.Player.Y, s.Player.Z, s.Player.H)
	}
	for _, p := range s.Peds {
		if p.Veh && p.Drv && !p.Dead && !p.Bike && p.Vs > 3 {
			add(p.X, p.Y, p.Z, p.H)
		}
	}
	if len(trail) > 20000 {
		for k, v := range trail {
			if time.Since(v.at) > 30*time.Minute {
				delete(trail, k)
			}
		}
	}
}

// trailSpot: a driven-on point between minD and maxD from (x,y), the one closest to want metres away; and,
// when awayX/awayY are given (not NaN), at least awayMin from that point (out of the player's sight).
func trailSpot(x, y, minD, maxD, want, awayX, awayY, awayMin float64) (float64, float64, float64, float64, bool) {
	trailMu.Lock()
	defer trailMu.Unlock()
	best, bestScore, found := trailPt{}, math.MaxFloat64, false
	for _, t := range trail {
		d := math.Hypot(t.x-x, t.y-y)
		if d < minD || d > maxD {
			continue
		}
		if !math.IsNaN(awayX) && math.Hypot(t.x-awayX, t.y-awayY) < awayMin {
			continue
		}
		if sc := math.Abs(d - want); sc < bestScore {
			best, bestScore, found = t, sc, true
		}
	}
	return best.x, best.y, best.z, best.h, found
}
