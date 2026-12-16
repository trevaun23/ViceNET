package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Followers and the places they go (2.0.15).
//   - A follower riding with you who gets out (LeaveVehicle) is let go of for a few minutes (a detour), so the
//     follow loop doesn't put them straight back into your car (it could drag you out of it). If you've just
//     arrived where the GPS was set, they walk over and go in; they come back to you after, or as soon as
//     you're well away from them.
//   - During any detour (a LocalInteraction), once they've reached the spot: if you're not within 6 m they come
//     back to following you; and if you walk off (more than 12 m) or go into a building they're not in, they
//     drop it and follow. So "we're going to Yuma Taco" doesn't end with them at the bins out back.

func followerArrives(s *Snapshot, n NPC) string {
	stay := 4 * time.Minute
	startDetour(n, stay, "LeaveVehicle")
	act("leave_vehicle", n, "", "")
	d, ok := lastDest()
	if !ok || math.Hypot(d.X-s.Player.X, d.Y-s.Player.Y) > 150 {
		return ""
	}
	go func() {
		time.Sleep(4 * time.Second)
		x, y, z := d.X, d.Y, d.Z
		if sp := spotsNear(d.X, d.Y, 60, 1, nil); len(sp) > 0 {
			x, y = sp[0].X, sp[0].Y
		}
		w := currentWorld()
		if w == nil {
			return
		}
		if p, ok := w.ped(n.ID); ok && z == 0 {
			z = p.Z
		}
		act("goto", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", x, y, z))
		publish("action", n.Name, n.Name+" heads into "+d.Name, nil)
		for i := 0; i < 90; i++ {
			time.Sleep(time.Second)
			w := currentWorld()
			if w == nil {
				continue
			}
			p, ok := w.ped(n.ID)
			if !ok || p.Combat || p.Flee {
				return
			}
			if math.Hypot(p.X-x, p.Y-y) < 4 {
				if iid := interiorAt(x, y, z); iid > 0 || peopleNear(w, x, y, n.ID, 12) > 0 {
					act("use_near", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", x, y, z))
				}
				addMemory(n.Key, "You got where you wanted to go: "+d.Name+".")
				return
			}
		}
	}()
	return n.Name + " gets out to go into " + d.Name
}

// startDetour: a follower / bodyguard is let go of for a while (the plugin takes them out of the follow loop).
func startDetour(n NPC, stay time.Duration, why string) {
	act("detour", n, "", fmt.Sprint(stay.Milliseconds()))
	registerPackage(n.ID, DetourPackage, 40, 0, false, "none", "", why)
	scheduleRemoval(n.ID, DetourPackage, stay)
	withNPC(n.Key, func(x *NPC) { x.DetourUntil = time.Now().Add(stay) })
	go watchDetour(n.Key, n.ID, stay)
}

// endDetour: back to following now.
func endDetour(key, id, why string) {
	sendCmd("ACT", "detour", id, noID, "end")
	unregisterPackage(id, DetourPackage)
	withNPC(key, func(x *NPC) { x.DetourUntil = time.Time{} })
	docWrite("action", npcName(id)+" back to following: "+why)
}

// watchDetour: the 6 m / 12 m / different-building rules while they're off doing something.
func watchDetour(key, id string, stay time.Duration) {
	start := time.Now()
	var arrivedAt time.Time
	var last [2]float64
	still := 0
	for time.Since(start) < stay {
		time.Sleep(time.Second)
		n := npcSnapshot(key)
		if n.DetourUntil.IsZero() || !(n.Following || n.Guard) {
			return
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(id)
		if !ok {
			return
		}
		if s.Player.Veh && !p.Veh {
			continue // you got in a car: the plugin brings them back on its own
		}
		// arrived = stopped moving (or doing the scenario) after setting off
		if math.Hypot(p.X-last[0], p.Y-last[1]) < 0.4 || p.Scen {
			still++
		} else {
			still = 0
		}
		last = [2]float64{p.X, p.Y}
		if arrivedAt.IsZero() && time.Since(start) > 3*time.Second && still >= 2 {
			arrivedAt = time.Now()
		}
		d := s.distToPlayer(p)
		pin, nin := s.Player.Interior, intOf(p)
		switch {
		case pin > 0 && nin != pin && time.Since(start) > 5*time.Second:
			endDetour(key, id, "you went inside without them")
			return
		case !arrivedAt.IsZero() && time.Since(arrivedAt) < 3*time.Second && d > 6:
			endDetour(key, id, fmt.Sprintf("you weren't with them when they got there (%.0f m)", d))
			return
		case !arrivedAt.IsZero() && d > 12:
			endDetour(key, id, fmt.Sprintf("you walked off (%.0f m)", d))
			return
		}
	}
}

// followerThingOK: for someone following you, only things near you, in the same building (inside or out).
func followerThingOK(s *Snapshot, t LocalThing) bool {
	if math.Hypot(t.X-s.Player.X, t.Y-s.Player.Y) > 10 && t.Kind != "seat" {
		return false
	}
	pin := s.Player.Interior
	if pin > 0 {
		if iid := int64(interiorAt(t.X, t.Y, t.Z)); iid > 0 && iid != pin {
			return false
		}
	}
	l := strings.ToLower(t.Label)
	for _, w := range []string{"trash", "bin", "dumpster", "garbage", "rummag", "scaveng", "beg"} {
		if strings.Contains(l, w) {
			return false // not while out with you
		}
	}
	return true
}
