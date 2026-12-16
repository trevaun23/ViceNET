package main

import (
	"math"
	"sync"
	"time"
)

// Cars people get in and out of (2.0.10): which car (make, model, kind), and whether it looks like theirs.
// Someone who gets out of the DRIVER's seat with no sign the car was taken from anyone (nobody else got out of
// that driver's seat just before they got in, nobody was pulled out) is assumed to own it - people nearby take it
// that way, like anyone would. Colour isn't something the game reports to plugins here, so it isn't described.

type carExit struct {
	who  string
	mk   string
	x, y float64
	at   time.Time
	jkd  bool
}

var (
	csMu    sync.Mutex
	csExits []carExit           // recent driver's-seat exits
	csTook  = map[string]bool{} // ped id (or "player") -> got into the driver's seat of a car someone else just left
)

func carDesc(mk string) string {
	if v := vehicleInfo(mk); v != "" {
		return "a " + v
	}
	return "a vehicle"
}

func csNoteExit(who, mk string, x, y float64, jkd bool) {
	csMu.Lock()
	defer csMu.Unlock()
	var keep []carExit
	for _, e := range csExits {
		if time.Since(e.at) < 30*time.Second {
			keep = append(keep, e)
		}
	}
	csExits = append(keep, carExit{who, mk, x, y, time.Now(), jkd})
}

// csEnteredDriver: who just got behind the wheel; returns who had just got out of that driver's seat, if anyone.
func csEnteredDriver(who, mk string, x, y float64) string {
	csMu.Lock()
	defer csMu.Unlock()
	for _, e := range csExits {
		if e.who != who && e.mk == mk && time.Since(e.at) < 20*time.Second && math.Hypot(e.x-x, e.y-y) < 12 {
			csTook[who] = true
			return e.who
		}
	}
	delete(csTook, who)
	return ""
}

// csLeftDriver: they got out of the driver's seat; true when it looks like their own car.
func csLeftDriver(who string) bool {
	csMu.Lock()
	defer csMu.Unlock()
	took := csTook[who]
	delete(csTook, who)
	return !took
}

func whoName(id string) string {
	if id == "player" {
		return playerName()
	}
	return npcName(id)
}

// afterLeftPlayersCar (2.0.10): someone who isn't with the player (not a follower or bodyguard) got out of the
// player's car. Once they're done talking they get on with their day - their usual spot for this hour, else a
// wander - instead of standing frozen where they got out (a kept-alive character has no ambient task of its own).
func afterLeftPlayersCar(id string) {
	time.Sleep(6 * time.Second)
	for i := 0; i < 60; i++ {
		s := currentWorld()
		if s == nil {
			time.Sleep(2 * time.Second)
			continue
		}
		p, ok := s.ped(id)
		if !ok || p.Dead || p.Veh || p.Follower || p.Guard || p.Combat || p.Flee {
			return
		}
		n := npcSnapshot(id)
		if n.Following || n.Guard || n.Waiting {
			return
		}
		if hasPackage(id, TalkPackage) || p.Scen || (p.Mv != "" && p.Mv != "still") {
			time.Sleep(2 * time.Second) // still talking, sitting, or already moving: check again
			if p.Mv != "" && p.Mv != "still" && !hasPackage(id, TalkPackage) {
				return // they're on their way somewhere
			}
			continue
		}
		if n.Key != "" && leaveByCar(n) { // (2.0.46) by car, toward their schedule's place (never on foot)
			docWrite("travel", n.Name+" got out of "+playerName()+"'s car and drives off")
			return
		}
		sendCmd("ACT", "wander", id, noID, "")
		docWrite("travel", npcName(id)+" got out of "+playerName()+"'s car and wanders off")
		return
	}
}

// csPlayerTook (2.0.56): the player got behind the wheel of a car someone else had just got out of (still in it).
func csPlayerTook() bool {
	csMu.Lock()
	defer csMu.Unlock()
	return csTook["player"]
}
