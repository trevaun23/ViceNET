package main

import (
	"math"
	"strings"
	"time"
)

// Who reacts first (2.0.13).
//   - Someone on another floor (upstairs, downstairs, a balcony) is close in metres but not in the room: they go
//     last, and are much less likely to chime in. "Another floor" = more than ~1.2 m up or down, and steeper than a
//     slope or ramp would be (so a hill doesn't count).
//   - Whoever the speaker is out with goes first, with a much better chance to react.
//   - People at their own workplace (the bartender, the cashier) aren't "with" the customers who stand near
//     them; only the game's own grouping or a shared car makes them someone's company there.

// otherFloor: a and b are on different levels.
func otherFloor(ax, ay, az, bx, by, bz float64) bool {
	dz := math.Abs(az - bz)
	if dz <= 1.2 {
		return false
	}
	h := math.Hypot(ax-bx, ay-by)
	return dz > 0.3*h
}

func otherFloorPed(a, b Ped) bool { return otherFloor(a.X, a.Y, a.Z, b.X, b.Y, b.Z) }

func otherFloorPlayer(s *Snapshot, p Ped) bool {
	return otherFloor(p.X, p.Y, p.Z, s.Player.X, s.Player.Y, s.Player.Z)
}

// strongTogether: the game groups them or they share a vehicle (not just standing near each other).
func strongTogether(a, b string) bool {
	togMu.Lock()
	defer togMu.Unlock()
	t, ok := togStrong[togKey(a, b)]
	return ok && time.Since(t) < 2*time.Minute
}

// atWorkNow: they're working where they stand: the game's service staff, or their usual day has them at work and
// they're within 80 m of it, or their usual day was written while they stood at their workplace.
func atWorkNow(s *Snapshot, p Ped) bool {
	if groupName(uint32(p.Grp)) == "REL_SERVICE" || groupName(uint32(p.Grp)) == "REL_BOUNCER" {
		return true
	}
	n := npcSnapshot(p.ID)
	if n.Key == "" {
		return false
	}
	if n.WorkSpot != [2]float64{} && math.Hypot(p.X-n.WorkSpot[0], p.Y-n.WorkSpot[1]) < 60 {
		if s == nil {
			return true
		}
		if it, ok := scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); !ok || it.Category == "work" {
			return true
		}
	}
	if s == nil {
		return false
	}
	if it, ok := scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); ok && strings.EqualFold(it.Category, "work") &&
		(it.LocationCoords[0] != 0 || it.LocationCoords[1] != 0) && math.Hypot(p.X-it.LocationCoords[0], p.Y-it.LocationCoords[1]) < 80 {
		return true
	}
	return false
}
