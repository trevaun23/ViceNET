package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
)

// (2.0.83) The player's car as the neighbourhood sees it, and companions not nagging about the driving.
//
// Where a car shows up says as much as the car: a supercar pulling up in a poor area is rare and impressive (or
// marks you as a dealer or a target), a beater rolling into a rich one gets looked down on. People nearby who aren't
// with you get that, for as long as you're in the car or it's parked near where you got out (3 minutes).
//
// Driving nags: after you get in, your companions may say something about your speed or a red light once or twice;
// then that's said, and only real things (a crash, a near miss, the cops) get a reaction for the rest of the ride.

var (
	carViewMu   sync.Mutex
	lastCarMK   string
	lastCarTier string
	lastCarAt   time.Time
	lastCarX    float64
	lastCarY    float64
	wasInCar    bool
	driveNags   int
)

// notePlayerCar: every snapshot (events.go): the car you're in, and a fresh ride when you get in.
func notePlayerCar(s *Snapshot) {
	carViewMu.Lock()
	defer carViewMu.Unlock()
	if s.Player.Veh {
		if !wasInCar {
			driveNags = 0 // a new ride
		}
		wasInCar = true
		lastCarMK, lastCarTier, lastCarAt, lastCarX, lastCarY = s.Player.Vmk, playerCarTier(s), time.Now(), s.Player.X, s.Player.Y
		return
	}
	wasInCar = false
}

// playerCarTier: low | mid | high, from ViceNet's car list by model, else the game's vehicle class; a wreck is low.
func playerCarTier(s *Snapshot) string {
	tier := ""
	if v, ok := rtVehicles[normKey(s.Player.Vmk)]; ok && v.Name != "" {
		name := strings.ToLower(v.Name)
		for t, list := range carTiers {
			for _, c := range list {
				if c.model == name {
					switch t {
					case "beater", "truck":
						tier = "low"
					case "high", "super":
						tier = "high"
					default:
						tier = "mid"
					}
				}
			}
		}
	}
	if tier == "" && s.Player.VInfo != nil && s.Player.VInfo.Cls != nil {
		switch *s.Player.VInfo.Cls {
		case 5, 6, 7:
			tier = "high"
		case 0, 10, 11, 12, 13, 20:
			tier = "low"
		default:
			tier = "mid"
		}
	}
	if vi := s.Player.VInfo; vi != nil && vi.HP != nil {
		hp := *vi.HP
		if hp > 1.5 {
			hp /= 100
		}
		if hp < 0.35 {
			tier = "low"
		}
	}
	return tier
}

// carAreaNote: for someone near you (40 m) who isn't one of yours: your car against the neighbourhood.
func carAreaNote(n NPC) []string {
	if isCompanionNPC(n) {
		return nil
	}
	s := currentWorld()
	if s == nil {
		return nil
	}
	_, d, ok := nearPlayer(n)
	if !ok || d > 40 {
		return nil
	}
	carViewMu.Lock()
	mk, tier, at, cx, cy := lastCarMK, lastCarTier, lastCarAt, lastCarX, lastCarY
	carViewMu.Unlock()
	if tier == "" || mk == "" {
		return nil
	}
	if !s.Player.Veh && (time.Since(at) > 3*time.Minute || math.Hypot(s.Player.X-cx, s.Player.Y-cy) > 60) {
		return nil
	}
	dist := districtAt(cx, cy)
	area := districtWealth[dist]
	if dist == "" || area == "" {
		return nil
	}
	car := carDesc(mk)
	pn := playerName()
	verb := "is in"
	if !s.Player.Veh {
		verb = "just pulled up in"
	}
	switch {
	case area == "low" && tier == "high":
		return []string{fmt.Sprintf("%s %s %s. Around %s nobody has a car like that: it stands out, it's the talk of the block. People here are impressed, curious or jealous, and some figure they're a dealer, a baller or a mark.", pn, verb, car, dist)}
	case area == "mid" && tier == "high":
		return []string{fmt.Sprintf("%s %s %s: a flashy car for %s, people notice it.", pn, verb, car, dist)}
	case area == "high" && tier == "low":
		return []string{fmt.Sprintf("%s %s %s. In %s that looks out of place: people here look down on it, and on whoever drives it (the help, lost, broke, up to no good).", pn, verb, car, dist)}
	}
	return nil
}

var driveNagRe = regexp.MustCompile(`(?i)red light|slow (it )?down|speed|too fast|reckless|drive like|driving like|kill us|ease up|easy on the|brakes|lights? (was|were) red|ran (that|the) light`)

// countDriveNag: a companion's line in your car about how you drive.
func countDriveNag(id, text string) {
	s := currentWorld()
	if s == nil || !s.Player.Veh || !driveNagRe.MatchString(text) {
		return
	}
	if p, ok := s.ped(id); !ok || !p.Inpv {
		return
	}
	carViewMu.Lock()
	driveNags++
	carViewMu.Unlock()
}

func driveNagged() bool {
	carViewMu.Lock()
	defer carViewMu.Unlock()
	return driveNags >= 2
}

// driveNagNote: for a companion riding with you once the driving's been commented on twice.
func driveNagNote(n NPC) []string {
	if !isCompanionNPC(n) || !driveNagged() {
		return nil
	}
	if p, _, ok := nearPlayer(n); !ok || !p.Inpv {
		return nil
	}
	return []string{"You've already said your piece about " + playerName() + "'s driving this ride: don't bring up the speed or the red lights again. A crash, a near miss or the cops is different."}
}
