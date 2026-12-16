package main

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// Where the player is driving (2.0.12). While the player drives with someone riding along, the map waypoint is
// read every few seconds. Whenever it's set, moved or cleared, it's named locally (the nearest named place,
// else the street and district) and everyone in the car knows: where to, how far, about how long. A
// destination an NPC set for the player (ChangeDestination) keeps the name they used. The note is in their
// prompt for the whole drive, so nobody has to ask "are we just driving around?".

type playerDest struct {
	X, Y, Z float64
	Name    string
	Set     bool
	At      time.Time
}

var (
	pdMu    sync.Mutex
	pdCur   playerDest
	pdNamed = map[[2]int]string{} // rounded coords -> the name an NPC gave it (ChangeDestination)
	pdLast  playerDest            // (2.0.15) the last GPS destination, kept after the game clears it on arrival
)

// lastDest: where the GPS was last set to (within the last 20 minutes).
func lastDest() (playerDest, bool) {
	pdMu.Lock()
	defer pdMu.Unlock()
	if pdLast.Name == "" || time.Since(pdLast.At) > 20*time.Minute {
		return playerDest{}, false
	}
	return pdLast, true
}

// noteDestName: an NPC put this place on the player's map; that's what it's called.
func noteDestName(x, y float64, name string) {
	pdMu.Lock()
	pdNamed[[2]int{int(x / 10), int(y / 10)}] = name
	pdMu.Unlock()
}

func destName(x, y float64) string {
	pdMu.Lock()
	n := pdNamed[[2]int{int(x / 10), int(y / 10)}]
	pdMu.Unlock()
	if n != "" {
		return n
	}
	if p, d := nearestPlace(x, y); d < 60 && p.Name != "" {
		if p.District != "" && p.District != p.Name {
			return p.Name + " (" + p.District + ")"
		}
		return p.Name
	}
	return describeLocation(x, y, 0)
}

// runDestWatch: polls the waypoint while the player drives someone around.
func runDestWatch() {
	for {
		time.Sleep(3 * time.Second)
		s := currentWorld()
		if s == nil || !s.Player.Veh || !s.Player.Drv || !gameActive() {
			continue
		}
		riders := false
		for _, p := range s.Peds {
			if p.Inpv && !p.Drv && !p.Dead {
				riders = true
			}
		}
		if !riders {
			continue
		}
		x, y, z, ok := waypointNow()
		pdMu.Lock()
		prev := pdCur
		pdMu.Unlock()
		switch {
		case ok && (!prev.Set || math.Hypot(x-prev.X, y-prev.Y) > 25):
			name := destName(x, y)
			pdMu.Lock()
			pdCur = playerDest{x, y, z, name, true, time.Now()}
			pdLast = pdCur
			pdMu.Unlock()
			what := "set the GPS to " + name
			if prev.Set {
				what = "changed the GPS to " + name
			}
			addEventData(s, "player_destination", "dest", 5*time.Second, 1, playerName()+" "+what, s.Player.X, s.Player.Y, s.Player.Z, []string{"player"}, false, map[string]any{"destination": name})
		case !ok && prev.Set:
			pdMu.Lock()
			pdCur = playerDest{}
			pdMu.Unlock()
			addEventData(s, "player_destination", "dest", 5*time.Second, 1, playerName()+" cleared the GPS", s.Player.X, s.Player.Y, s.Player.Z, []string{"player"}, false, map[string]any{"destination": ""})
		}
	}
}

// destNote: for someone riding with the player while the player drives.
func destNote(speaker string) []string {
	s := currentWorld()
	if s == nil || !s.Player.Veh || !s.Player.Drv {
		return nil
	}
	p, ok := s.ped(speaker)
	if !ok || !p.Inpv {
		return nil
	}
	pdMu.Lock()
	d := pdCur
	pdMu.Unlock()
	if !d.Set {
		return []string{playerName() + " is driving and hasn't put anywhere on the GPS. If where you're going matters to you, ask once; otherwise you're just riding along."}
	}
	dist := math.Hypot(d.X-s.Player.X, d.Y-s.Player.Y)
	far := fmt.Sprintf("about %.1f miles away", dist/1609)
	if dist < 800 {
		far = fmt.Sprintf("about %.0f ft away", math.Round(dist*3.281/50)*50)
	}
	mins := int(math.Ceil(dist / 13 / 60)) // ~30 mph through town
	eta := fmt.Sprintf(", roughly %d min", mins)
	if dist < 300 {
		eta = ", nearly there"
	}
	return []string{fmt.Sprintf("You're riding with %s, heading to %s (on the GPS): %s%s. You know where you're going - don't ask.", playerName(), d.Name, far, eta)}
}
