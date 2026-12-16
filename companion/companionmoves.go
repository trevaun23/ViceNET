package main

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// Companion moves (2.0.31): follow the player in their own car (whether the player drives or walks), back to
// following on foot, take the car the player is looking at for them, and following at gunpoint (the plain
// follower package, as before 2.0.16, for someone made to come along).

type carFollowState struct {
	since, lastBusy, lastCmd, lastCar time.Time
	lastExit                          time.Time
	mode                              string // "car" (getting to their car), "after_car", "after_foot", "park"
	stopped                           bool
	playerInCar                       bool
	wpX, wpY                          float64
	wpAt, wpSeen                      time.Time
	dismount                          bool
	// (2.0.34) stuck on the way to you: where they were, since when they haven't got anywhere
	sX, sY                       float64
	sAt, stuckSince, lastUnstick time.Time
	unsticks                     int
	wasIn                        bool
}

var (
	carFollowMu sync.Mutex
	carFollow   = map[string]*carFollowState{} // NPC key -> following in their car
)

func carFollowing(key string) bool {
	carFollowMu.Lock()
	defer carFollowMu.Unlock()
	_, ok := carFollow[key]
	return ok
}

func startCarFollow(n NPC) {
	carFollowMu.Lock()
	if _, ok := carFollow[n.Key]; ok {
		carFollowMu.Unlock()
		return
	}
	st := &carFollowState{since: time.Now(), mode: "car"}
	carFollow[n.Key] = st
	carFollowMu.Unlock()
	go runCarFollow(n.Key, st)
}

func stopCarFollow(key string) {
	carFollowMu.Lock()
	st := carFollow[key]
	delete(carFollow, key)
	carFollowMu.Unlock()
	if st != nil {
		st.stopped = true
	}
}

// runCarFollow: they keep to their car and stay with the player. The plugin's follow loop leaves them alone
// (the busy package, 1 km leash); a fight ends that (the game's combat AI takes over) and it's taken up again
// once the fight is over.
func runCarFollow(key string, st *carFollowState) {
	defer func() {
		n := npcSnapshot(key)
		if n.ID != "" {
			sendCmd("ACT", "unbusy", n.ID, noID, "")
			unregisterPackage(n.ID, BusyPackage)
		}
	}()
	for !st.stopped {
		time.Sleep(1500 * time.Millisecond)
		n := npcSnapshot(key)
		if !(n.Following || n.Guard) || n.Deceased {
			stopCarFollow(key)
			return
		}
		s := currentWorld()
		if s == nil || !gameActive() {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok {
			continue // (2.0.55) out of the game's picture: they keep driving to you (no moving their car any more)
		}
		if p.Dead {
			continue
		}
		if p.Combat || s.Player.Combat {
			st.lastBusy = time.Time{} // a fight: the combat AI has them; the busy package is taken up again after
			continue
		}
		if time.Since(st.lastBusy) > 60*time.Second || !hasPackage(n.ID, BusyPackage) { // (2.0.53) at once if something took it
			st.lastBusy = time.Now()
			sendCmd("ACT", "busy", n.ID, noID, "600000,3000") // (2.0.42) leash 3 km: the catch-up below brings them back
			registerPackage(n.ID, BusyPackage, 40, 0, false, "none", "", "car_follow")
		}
		d := math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y)
		if !p.Veh {
			// (2.0.38) out of the car without being told (the game's own reaction to a crash): straight back in,
			// and no "stuck" judgement from where they were before
			st.sAt, st.stuckSince, st.unsticks = time.Time{}, time.Time{}, 0
			if st.wasIn {
				st.wasIn, st.lastCar = false, time.Time{}
				docWrite("companion", n.Name+": got out of their car on their own (a crash?): back in and after you")
			}
			// to their car (their own, parked or brought here), then in at the wheel
			if time.Since(st.lastCar) > 30*time.Second {
				st.lastCar = time.Now()
				st.mode = "car"
				if veh, why := ownCarNear(n); veh != "" {
					sendCmd("ACT", "car_follow", n.ID, veh, "")
				} else {
					docWrite("companion", n.Name+": FollowInCar: no car for them ("+why+"); trying again in 30 s")
				}
			}
			continue
		}
		if !st.wasIn {
			st.wasIn, st.mode = true, "car" // just (back) in: the drive order goes out on this tick
		}
		// (2.0.34) in a car that isn't theirs (riding with you, or any other): out, and to THEIR car. Riding in
		// yours while you drive, they get out at your next stop.
		mk := ""
		if n.Car != nil {
			mk = carMK(n.Car)
		}
		// (2.0.46) at the wheel of their own car with you aboard as the passenger: they're driving you - nothing
		// to do here (the 2.0.34 check read "you're both in the same car" as "they're in your car" and put them
		// out of their own car the moment you got in: the "hijack")
		ownCar := mk == "" || p.Vmk == "" || sameModel(p.Vmk, mk)
		if p.Drv && ownCar && p.Inpv {
			continue
		}
		if (p.Inpv && !p.Drv) || !ownCar || !p.Drv {
			if p.Inpv && s.Player.Veh && s.Player.Speed > 2 {
				continue
			}
			if time.Since(st.lastExit) > 8*time.Second {
				st.lastExit, st.lastCar, st.mode = time.Now(), time.Time{}, "car"
				sendCmd("ACT", "leave_vehicle", n.ID, noID, "")
			}
			continue
		}
		// (2.0.33) where your map pin is, remembered while you drive: the game takes the pin away when you get
		// there, so asking for it when you got out found nothing (2.0.32 never let them out)
		if s.Player.Veh && time.Since(st.wpAt) > 5*time.Second {
			if wx, wy, _, ok := waypointNow(); ok {
				st.wpX, st.wpY, st.wpSeen = wx, wy, time.Now()
			}
			st.wpAt = time.Now()
		}
		if st.playerInCar && !s.Player.Veh && !st.wpSeen.IsZero() && time.Since(st.wpSeen) < 15*time.Minute &&
			math.Hypot(s.Player.X-st.wpX, s.Player.Y-st.wpY) <= 200 {
			st.dismount = true // you got out at your destination: once they're within 200 m of it too, they walk
		}
		if s.Player.Veh {
			st.dismount = false
		}
		if st.dismount && math.Hypot(p.X-st.wpX, p.Y-st.wpY) <= 200 {
			stopCarFollow(key)
			sendCmd("ACT", "unbusy", n.ID, noID, "")
			unregisterPackage(n.ID, BusyPackage)
			sendCmd("ACT", "park", n.ID, noID, "")
			go func(id string) {
				time.Sleep(2 * time.Second)
				sendCmd("ACT", "leave_vehicle", id, noID, "")
			}(n.ID)
			publish("action", n.Name, n.Name+" parks and follows you on foot (you're there)", nil)
			return
		}
		st.playerInCar = s.Player.Veh
		// (2.0.36) crashed or wedged: no more than 3 m in 30 s while you're 20+ m off - they back up for a moment,
		// then get the drive order again (behind your car). Tried again every 20 s while it lasts. (2.0.60: was 4 s;
		// they drive normally now and wait at red lights, which isn't being stuck)
		if d > 60 || (d > 20 && s.Player.Speed > 2) {
			if st.sAt.IsZero() || math.Hypot(p.X-st.sX, p.Y-st.sY) > 3 {
				st.sX, st.sY, st.sAt, st.stuckSince = p.X, p.Y, time.Now(), time.Time{}
			} else if time.Since(st.sAt) > 30*time.Second && time.Since(st.lastUnstick) > 20*time.Second {
				if st.stuckSince.IsZero() {
					st.stuckSince = st.sAt
				}
				st.lastUnstick, st.lastCmd, st.unsticks = time.Now(), time.Now(), st.unsticks+1
				ms := []string{"1800", "2600", "1200"}[st.unsticks%3]
				sendCmd("ACT", "unstick", n.ID, noID, ms)
				go func(id string, wait string) {
					w, _ := strconv.Atoi(wait)
					time.Sleep(time.Duration(w+300) * time.Millisecond)
					sendCmd("ACT", "drive_after", id, noID, carFollowTimes())
				}(n.ID, ms)
				docWrite("companion", fmt.Sprintf("%s: stuck in their car (%.0f m behind you): backing up, then after you again", n.Name, d))
				continue
			}
		} else {
			st.sAt, st.stuckSince, st.unsticks = time.Time{}, time.Time{}, 0
		}
		switch {
		// (2.0.55) you on foot: they pull up and stop within 50 m of you (ViceNet.asi brakes them there); driving
		// again once you're more than 60 m off. You getting out sends the new destination at once (mode change).
		case s.Player.Veh || d > 60 || (d > 50 && st.mode != "park"):
			// (2.0.32) after you, quick and skilled (TASK_VEHICLE_FOLLOW): it was the law-abiding escort before,
			// which crawled behind you
			mode := map[bool]string{true: "after_car", false: "after_foot"}[s.Player.Veh]
			if st.mode != mode || time.Since(st.lastCmd) > 15*time.Second {
				st.mode, st.lastCmd = mode, time.Now()
				sendCmd("ACT", "drive_after", n.ID, noID, carFollowTimes())
			}
		case d <= 50:
			if st.mode != "park" {
				st.mode, st.lastCmd = "park", time.Now()
				sendCmd("ACT", "park", n.ID, noID, "")
			}
		}
	}
}

func init() {
	actionDefs = append(actionDefs,
		&ActionDef{Name: "FollowInCar", Category: "Companion", DefaultOn: true,
			Description: "You're with the player and they asked you to follow them in YOUR car: get in your car and drive after them, whether they drive or walk (you pull up near them when they're on foot). A fight comes first.",
			Effect:      "gets in their own car (spawned nearby if it isn't), escorts the player's car or drives to where the player is on foot; combat AI takes over in a fight",
			When:        "following the player, not fighting",
			eligible:    func(p Ped, n NPC, s *Snapshot) bool { return (n.Following || p.Follower) && !p.Combat },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				if r := activeRide(n.Key); r != nil { // (2.0.53) following you now, not driving you
					rideMu.Lock()
					r.State = "failed"
					r.Note = "follows you in their car instead"
					rideMu.Unlock()
				}
				startCarFollow(n)
				addMemory(n.Key, "You're following "+playerName()+" in your own car.")
				return n.Name + " follows you in their car"
			}},
		&ActionDef{Name: "FollowOnFoot", Category: "Companion", DefaultOn: true,
			Description: "You're with the player and they want you on foot with them: they said to get out of the car (\"get out\", \"hop out\", \"we're here\", \"let's walk\", \"park it, come on\") or asked you to follow on foot. Get out of the car you're in (yours or theirs) and walk with them. Pick this whenever they tell you to get out of the car.",
			Effect:      "ends any ride / following in their car, gets out of the vehicle, back to following the player on foot",
			When:        "following the player",
			eligible:    func(p Ped, n NPC, s *Snapshot) bool { return n.Following || p.Follower },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				followOnFoot(n, "asked")
				return n.Name + " gets out and follows you on foot"
			}},
		&ActionDef{Name: "WaitInCar", Category: "Companion", DefaultOn: true,
			Description: "You're with the player and they asked you to wait in the car: get back into the last car you were in and wait there until they come back or call you (ComeAlong).",
			Effect:      "gets into the last vehicle they were in (their own at the wheel, the player's as a passenger) and waits there, out of the follow loop",
			When:        "following the player, not waiting, not fighting",
			eligible:    func(p Ped, n NPC, s *Snapshot) bool { return (n.Following || p.Follower) && !n.Waiting && !p.Combat },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				stopCarFollow(n.Key)
				sendCmd("ACT", "board_last_car", n.ID, noID, "")
				withNPC(n.Key, func(x *NPC) { x.Waiting = true })
				registerPackage(n.ID, WaitPackage, 35, 0, true, "none", "player", "WaitInCar")
				return n.Name + " waits in the car"
			}},
		&ActionDef{Name: "HijackCarForPlayer", Category: "Crime", DefaultOn: true, Experimental: true,
			Description: "Take the car the player is looking at for them: run over, pull out whoever's driving (if anyone) and bring it to the player.",
			Effect:      "TASK_ENTER_VEHICLE with jacking on the vehicle the player looks at; then drives it over to the player and stops",
			When:        "on foot, not fighting, the player is looking at a car",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return !p.Veh && !p.Combat && s.Player.Look != nil && s.Player.Look.T == 2 && s.Player.Look.ID != ""
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				if s.Player.Look == nil || s.Player.Look.T != 2 {
					return ""
				}
				veh := s.Player.Look.ID
				act("jack_car", n, veh, "run")
				go bringCarToPlayer(n.Key, veh)
				go emitEvent("carjacking", map[string]any{"for": playerName()}, n.ID, "", EmitOpts{Text: n.Name + " is taking a car for " + playerName(), ShortLived: true, Importance: 4})
				return n.Name + " goes to take that car for you"
			}},
		&ActionDef{Name: "ForcedToFollow", Category: "Crime", DefaultOn: true,
			Description: "The player is holding you at gunpoint and makes you come with them: you follow them, scared and unwilling (no fighting for them, no friendship). Only when you're actually being forced.",
			Effect:      "the plain follower package (as before 2.0.16): follows the player without joining their side; ends with StopFollowing (let go)",
			When:        "not following, not police, the player is holding a weapon",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return !(n.Following || p.Follower) && !n.Police && s.Player.Armed
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				sendCmd("ACT", "follow", n.ID, noID, "") // the old follower package, not the bodyguard
				withNPC(n.ID, func(x *NPC) { x.Following, x.Guard, x.Captive, x.Waiting = true, false, true, false })
				followMu.Lock()
				followChanged[n.ID] = time.Now()
				followMu.Unlock()
				go companionPackages(n.ID, true, false)
				addMemory(n.Key, playerName()+" is forcing you to go with them at gunpoint.")
				return n.Name + " is made to follow you at gunpoint"
			}},
	)
}

// bringCarToPlayer: once they're at the wheel of the car they took, they drive it over to the player and stop.
func bringCarToPlayer(key, veh string) {
	t0 := time.Now()
	driving := false
	var last time.Time
	for time.Since(t0) < 3*time.Minute {
		time.Sleep(1500 * time.Millisecond)
		n := npcSnapshot(key)
		s := currentWorld()
		if s == nil || n.ID == "" {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead || p.Combat {
			if ok && p.Dead {
				return
			}
			continue
		}
		if !p.Veh || !p.Drv {
			if driving {
				return // got out (or were pulled out)
			}
			continue
		}
		driving = true
		d := math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y)
		if d <= 10 {
			sendCmd("ACT", "park", n.ID, noID, "")
			noteCarTaken(n, veh)
			return
		}
		if time.Since(last) > 6*time.Second {
			last = time.Now()
			sendCmd("ACT", "drive_car", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f,10,fast", s.Player.X, s.Player.Y, s.Player.Z))
		}
	}
}

func noteCarTaken(n NPC, veh string) {
	addMemory(n.Key, "You took a car for "+playerName()+" and brought it to them.")
	trig := "(You just stole a car for " + playerName() + " and pulled up next to them in it. One short line.)"
	requestSpeak(P1Directed, "hijack-done", trig, 0, func(t *SpeechTurn) { npcRespondT(n.ID, "player", trig, 1, t) })
}

// captiveNote: someone held at gunpoint knows it.
func captiveNote(n NPC) []string {
	if !n.Captive {
		return nil
	}
	return []string{playerName() + " is forcing you to go with them at gunpoint. You're scared and you don't want to be here; you do what you're told (for now), and you're not on their side."}
}

// carSpotBehind (2.0.34): a road node out of view behind the player, 60-110 m off.
func carSpotBehind(s *Snapshot) (float64, float64, float64, bool) {
	for _, d := range []float64{80, 110, 60} {
		for _, turn := range []float64{0, 35, -35} {
			bx, by, bz := spawnBehindTurn(s, d, turn)
			if x, y, z, _, ok := roadNode(bx, by, bz); ok {
				if dd := math.Hypot(x-s.Player.X, y-s.Player.Y); dd >= 45 && dd <= 160 {
					return x, y, z, true
				}
			}
		}
	}
	return 0, 0, 0, false
}

// (2.0.55) farCarCatchUp is gone: a companion's car is never moved to you any more (you asked: no teleports).
// They keep driving after you on a set destination; on foot you, they stop within 50 m of you.

// followOnFoot (2.0.49): out of the car and on foot with the player. Ends following in their car, any ride
// (it would keep them at the wheel), waiting in the car and the busy package, then gets them out. If you're
// still getting out yourself, they're told again once you're out (the game's group follow can sit them back in
// a car you're in for a moment).
func followOnFoot(n NPC, why string) {
	stopCarFollow(n.Key)
	if r := activeRide(n.Key); r != nil {
		rideMu.Lock()
		r.State = "failed"
		r.Note = "you told them to get out"
		rideMu.Unlock()
	}
	withNPC(n.Key, func(x *NPC) { x.Waiting = false })
	unregisterPackage(n.ID, WaitPackage)
	unregisterPackage(n.ID, BusyPackage)
	sendCmd("ACT", "unbusy", n.ID, noID, "")
	sendCmd("ACT", "leave_vehicle", n.ID, noID, "")
	docWrite("companion", fmt.Sprintf("%s: out of the car, following you on foot (%s)", n.Name, why))
	go func(key string) {
		for i := 0; i < 20; i++ { // 20 s
			time.Sleep(time.Second)
			s := currentWorld()
			f := npcSnapshot(key)
			if s == nil || f.ID == "" || (!f.Following && !f.Guard) || carFollowing(key) {
				return
			}
			p, ok := s.ped(f.ID)
			if !ok || p.Dead {
				return
			}
			if !p.Veh {
				if i >= 4 {
					return
				}
				continue
			}
			if !s.Player.Veh && i%3 == 2 { // you're out and they're still in: again
				sendCmd("ACT", "leave_vehicle", f.ID, noID, "")
			}
		}
	}(n.Key)
}

// getOutRe (2.0.49): the player telling whoever's in the car with them to get out.
var getOutRe = regexp.MustCompile(`(?i)\b(get|hop|step|jump|climb) out\b|\bwe(?:'| a)?re here\b|\bout of the (car|truck|ride|whip)\b|\blet'?s walk\b|\bon foot\b|\bwalk with me\b`)
var getOutNotRe = regexp.MustCompile(`(?i)\b(don'?t|do not|stay in|no need to)\b[^.!?]{0,12}\b(get|hop|step|jump|climb|out)\b|\bget out of (here|my)\b`)

// getOutCommand (2.0.49): "get out, we're here" makes the companions in a car around you (the one you're in, or
// theirs close by) get out and follow on foot - right away, not only if the AI picks FollowOnFoot. The line still
// goes to them as usual for their answer.
func getOutCommand(target, text string) {
	if !getOutRe.MatchString(text) || getOutNotRe.MatchString(text) {
		return
	}
	if c := C(); c.Actions != nil {
		if a, ok := c.Actions["FollowOnFoot"]; ok && !a.Enabled {
			return
		}
	}
	s := currentWorld()
	if s == nil {
		return
	}
	for _, n := range allNPCs() {
		if !n.Following && !n.Guard {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || !p.Veh || p.Dead || p.Combat {
			continue
		}
		if target != "" && target != noID && target != groupTarget && target != n.ID && !p.Inpv {
			continue // you spoke to someone else: only who's in the car with you
		}
		if !p.Inpv && s.distToPlayer(p) > 60 {
			continue
		}
		followOnFoot(n, "you told them to get out")
	}
}

// carFollowTimes (2.0.50): seconds between new destinations for a companion following in their car - within
// 100 m, within 300 m, further off (Settings → Companions).
func carFollowTimes() string {
	c := C()
	clamp := func(v, d int) int {
		if v < 1 || v > 120 {
			return d
		}
		return v
	}
	return fmt.Sprintf("%d,%d,%d", clamp(c.CarFollowNearS, 5), clamp(c.CarFollowMidS, 10), clamp(c.CarFollowFarS, 20))
}
