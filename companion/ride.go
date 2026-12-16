package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// Rides (1.21). An NPC gives someone a ride in their own car (the car in their record, or a basic one for people
// from before cars were assigned):
//   1. the car: the one they're driving, else theirs spawned on the road next to them (they walk over and get in);
//      someone not in the world (a text: "come pick me up") is spawned at the wheel out of sight;
//   2. they drive to the passenger if they're far, then wait in the driver's seat; every 10 s they say something
//      to hurry them up (directed);
//   3. once the passenger sits in the car: the destination given (NPC passengers always have one), else the map
//      waypoint (the player may set it after getting in: the driver asks once and waits for it);
//   4. they drive there; on arrival they say so, and an NPC passenger gets out.

type Ride struct {
	Key        string    `json:"key"`
	Driver     string    `json:"driver"` // entity
	Name       string    `json:"name"`
	Passenger  string    `json:"passenger"` // "player" or an entity
	PassName   string    `json:"passenger_name"`
	Veh        string    `json:"vehicle"`
	DestName   string    `json:"destination,omitempty"`
	DX, DY, DZ float64   `json:"-"`
	HasDest    bool      `json:"has_destination"`
	Why        string    `json:"why,omitempty"`
	State      string    `json:"state"` // car | coming | waiting | boarding | where_to | driving | arrived | failed
	Note       string    `json:"note,omitempty"`
	Started    time.Time `json:"started"`
	waitSince  time.Time
	lastHurry  time.Time
	Own        bool // 2.0.3: the player hopped into the driver's own car (they may pick where they're going)
	lastLog    time.Time
	missSince  time.Time
	madeComp   bool
	bestD      float64
	bestAt     time.Time
	lastCmd    time.Time
	asked      bool
	Bring      string `json:"bring,omitempty"` // (2.0.68) a friend riding along in the back
	brought    bool
	// (2.0.9) where to pull over (the road in front of the destination), and how the drive's going
	pX, pY, pZ float64
	parkFor    [2]float64
	slowSince  time.Time
	lx, ly     float64
	lt         time.Time
}

var (
	rideMu sync.Mutex
	rides  = map[string]*Ride{} // driver NPC key
)

func activeRide(key string) *Ride {
	rideMu.Lock()
	defer rideMu.Unlock()
	if r := rides[key]; r != nil && r.State != "arrived" && r.State != "failed" {
		return r
	}
	return nil
}

// playerRideNow (2.0.8): the ride the player is currently in, if any - someone is already driving them
// somewhere (or about to, once a destination's settled). Used to stop ViceNet's own agenda ("something to
// do together") from pitching a brand new activity while already mid-trip to one.
func playerRideNow() (*Ride, bool) {
	rideMu.Lock()
	defer rideMu.Unlock()
	for _, r := range rides {
		if r.Passenger == "player" && (r.State == "driving" || r.State == "where_to" || r.State == "boarding") {
			return r, true
		}
	}
	return nil, false
}

// rideNagGap (1.31): how long a driver waits between reminders: the Game Master's follower check-in interval,
// at least 45 s.
func rideNagGap() time.Duration {
	g := C().GMFollowersS
	if g < 45 {
		g = 45
	}
	return time.Duration(g) * time.Second
}

// startRide: n drives passenger ("player" or an entity) to dest (nil = the map waypoint; NPC passengers need one).
func startRide(n NPC, passenger string, dest *Place, why string, bring ...string) (string, error) {
	if passenger == "player" {
		encounterHow(n.Key, "ride")
	}
	s := currentWorld()
	if s == nil {
		return "", errors.New("the game isn't connected")
	}
	if passenger != "player" && dest == nil {
		return "", errors.New("a ride for someone else needs a destination")
	}
	if r := activeRide(n.Key); r != nil {
		return "", errors.New(n.Name + " is already giving " + r.PassName + " a ride")
	}
	ensureCarAny(n.Key)
	n = npcSnapshot(n.Key)
	r := &Ride{Key: n.Key, Driver: n.ID, Name: n.Name, Passenger: passenger, PassName: npcName(passenger), State: "car", Started: time.Now(), Why: why}
	if len(bring) > 0 && passenger == "player" {
		r.Bring = strings.TrimSpace(bring[0])
	}
	if dest != nil {
		r.DestName, r.DX, r.DY, r.DZ, r.HasDest = dest.Name, dest.X, dest.Y, dest.Z, true
	}
	// someone not in the world (a text): at the wheel of their own car, out of sight
	if id, ok := inWorld(s, n); ok && id != n.ID {
		linkEntity(n.Key, id) // (1.27) they're here already under another entity: no second one
		n = npcSnapshot(n.Key)
		r.Driver = id
	}
	if _, here := s.ped(n.ID); !here || n.ID == "" {
		id, how, err := spawnVisitorInCar(n, s)
		if err != nil {
			return "", fmt.Errorf("%s couldn't be brought here: %v", n.Name, err)
		}
		linkEntity(n.Key, id)
		r.Driver = id
		travelMu.Lock()
		r.Veh = ownCars[n.Key]
		travelMu.Unlock()
		r.State = "coming"
		r.Note = how
	}
	// (2.0.3) the player already sits in their car (they hopped in): straight to where-to / driving
	if dp, ok := s.ped(r.Driver); ok && passenger == "player" && dp.Veh && dp.Drv && dp.Inpv && s.Player.Veh {
		r.State = "boarding"
	}
	rideMu.Lock()
	rides[n.Key] = r
	rideMu.Unlock()
	keepAlive(r.Driver)
	docWrite("ride", fmt.Sprintf("%s gives %s a ride (%s; %s)", n.Name, r.PassName, firstNonEmpty(r.DestName, "the map waypoint"), why))
	publish("action", n.Name, fmt.Sprintf("%s is giving %s a ride%s", n.Name, r.PassName, map[bool]string{true: " to " + r.DestName, false: ""}[r.HasDest]), nil)
	go runRide(r)
	return n.Name + " is coming with the car", nil
}

// ensureCarAny: a car for anyone (people from before cars were assigned, ambient people): theirs, else a basic one
// fitting their money.
func ensureCarAny(key string) {
	withNPC(key, func(x *NPC) {
		if x.Car == nil {
			x.Car = assignCar(*x)
			if x.Car != nil && x.ModelName == "" {
				x.Car.Why = "a basic car (they were met before cars were assigned)"
			}
		}
	})
}

func rideSay(r *Ride, trig string, prio int) {
	id, to := r.Driver, r.Passenger
	requestSpeak(prio, "ride", trig, 0, func(t *SpeechTurn) { npcRespondT(id, to, trig, 1, t) })
}

func waypointNow() (float64, float64, float64, bool) {
	req, ch := newReq()
	sendCmd("WPGET", req)
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return 0, 0, 0, false
	}
	var w struct {
		Active  bool
		X, Y, Z float64
	}
	_ = json.Unmarshal(b, &w)
	return w.X, w.Y, w.Z, w.Active
}

func runRide(r *Ride) {
	defer func() {
		rideMu.Lock()
		if r.State != "arrived" {
			r.State = "failed"
		}
		comp := r.madeComp
		rideMu.Unlock()
		// (2.0.53) not when they're now following you in their car: that keeps them busy at the wheel (taking the
		// busy package away here let the on-foot follow pull Marisol out of her car into yours, 15:40:33)
		if comp && !carFollowing(r.Key) { // (2.0.38) the ride is over: they're your companion as usual (on foot with you)
			sendCmd("ACT", "unbusy", r.Driver, noID, "")
			unregisterPackage(r.Driver, BusyPackage)
		}
	}()
	if r.Passenger == "player" && r.State == "boarding" {
		rideCompanion(r) // you got straight into their car
	}
	set := func(st string) {
		rideMu.Lock()
		r.State = st
		rideMu.Unlock()
	}
	for time.Since(r.Started) < 25*time.Minute {
		time.Sleep(time.Second)
		rideMu.Lock()
		over := r.State == "failed"
		rideMu.Unlock()
		if over {
			return
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		dp, ok := s.ped(r.Driver)
		if !ok {
			// (2.0.37) out of the game's picture for 20 s: still there (far) they're sent on; gone, brought in again
			if r.missSince.IsZero() {
				r.missSince = time.Now()
			} else if time.Since(r.missSince) > 20*time.Second && r.Passenger == "player" {
				r.missSince = time.Time{}
				if e, ok := entityInfo(r.Driver); ok && e.Exists {
					sendCmd("ACT", "keep", r.Driver, noID, "") // (2.0.40) back on ViceNet's list, so the game's picture has them
					if e.Veh {
						sendCmd("ACT", "drive_car", r.Driver, noID, fmt.Sprintf("%.1f,%.1f,%.1f,10,fast", s.Player.X, s.Player.Y, s.Player.Z))
					}
					docWrite("ride", fmt.Sprintf("%s is %.0f m off (in car: %v): on their way", r.Name, math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y), e.Veh))
				} else if id, _, err := spawnVisitorInCar(npcSnapshot(r.Key), s); err == nil {
					linkEntity(r.Key, id)
					r.Driver, r.Veh = id, ""
					travelMu.Lock()
					r.Veh = ownCars[r.Key]
					travelMu.Unlock()
					set("coming")
					docWrite("ride", r.Name+" was gone from the game: brought in again in their car")
				}
			}
			continue
		}
		r.missSince = time.Time{}
		if dp.Dead {
			return
		}
		n := npcSnapshot(r.Key)
		// where the passenger is
		var px, py, pz float64
		var pass Ped
		passHere := true
		if r.Passenger == "player" {
			px, py, pz = s.Player.X, s.Player.Y, s.Player.Z
		} else if q, ok := s.ped(r.Passenger); ok {
			pass, px, py, pz = q, q.X, q.Y, q.Z
		} else {
			passHere = false
		}
		// the car they drive
		if dp.Veh && r.Veh == "" {
			for _, v := range s.Vehs {
				if v.Driver == dp.ID {
					r.Veh = v.ID
				}
			}
		}
		// (2.0.68) the friend they bring: in the back of the car, put in before it's near you (or as soon as it can be)
		if r.Bring != "" && !r.brought && dp.Veh && dp.Drv && r.Veh != "" && !aboardPlayer(s, dp) &&
			(s.distToPlayer(dp) > 60 || time.Since(r.Started) > 20*time.Second) {
			r.brought = true
			go func(n NPC, drv, veh, ask string) {
				if _, err := bringAlong(n, drv, ask, veh); err != nil {
					publish("action", n.Name, "bring a friend: "+err.Error(), nil)
				}
			}(n, dp.ID, r.Veh, r.Bring)
		}
		aboard := false
		if dp.Veh {
			if r.Passenger == "player" {
				aboard = s.Player.Veh && dp.Inpv
			} else if passHere {
				aboard = pass.Veh && pedDist(dp, pass) < 3.5
			}
		}
		d := math.Hypot(dp.X-px, dp.Y-py)
		switch r.State {
		case "car":
			// get into their own car (or stay in the one they're driving)
			// (2.0.40) at the wheel of their own car, or of the car you're both in: on with the ride. Sitting as a
			// passenger in someone else's car (yours): out, and to their own car
			mine := n.Car == nil || dp.Vmk == "" || sameModel(dp.Vmk, carMK(n.Car))
			if dp.Veh && (dp.Drv || mine) && (mine || dp.Inpv) {
				set("coming")
				continue
			}
			if dp.Veh && dp.Inpv && r.Passenger == "player" && s.Player.Veh {
				// (2.0.91) they're riding in YOUR car with you (your companion, put in your seat): you're driving,
				// so the ride is off - not "out, and to their own car" every 8 s (Kim kept getting out and being
				// put back in, 22:03)
				docWrite("ride", r.Name+" is in your car with you: the ride in their own car is off")
				rideMu.Lock()
				r.State, r.Note = "failed", "riding in the player's car"
				rideMu.Unlock()
				return
			}
			if dp.Veh {
				if time.Since(r.lastCmd) > 8*time.Second {
					r.lastCmd = time.Now()
					sendCmd("ACT", "leave_vehicle", r.Driver, noID, "")
				}
				continue
			}
			if time.Since(r.lastCmd) > 40*time.Second {
				r.lastCmd = time.Now()
				veh, how := r.Veh, "the car they came in"
				if e, ok := entityInfo(veh); veh == "" || !ok || !e.Exists || math.Hypot(e.X-dp.X, e.Y-dp.Y) > 60 {
					veh, how = ownCarNear(n)
				}
				if veh == "" {
					r.Note = "no car: " + how
					rideSay(r, "(You were going to give "+r.PassName+" a ride but you can't get your car here ("+how+"). Tell them.)", P1Directed)
					return
				}
				r.Veh = veh
				act("take_car", n, veh, "")
			}
		case "coming":
			if !passHere {
				continue
			}
			// (2.0.37) on foot (not seated after the spawn, or got out): to their car first - not walking to you
			if !dp.Veh {
				docWrite("ride", fmt.Sprintf("%s isn't in their car (%.0f m from you): getting in first", r.Name, d))
				r.lastCmd = time.Time{}
				set("car")
				continue
			}
			if time.Since(r.lastLog) > 30*time.Second {
				r.lastLog = time.Now()
				docWrite("ride", fmt.Sprintf("%s driving to you: %.0f m away", r.Name, d))
			}
			// (2.0.40) as close as the road gets: you're off the road (a plaza, a lot, behind a building) and they
			// sat at the nearest curb 60-70 m away for minutes, never "there". Within 120 m and no closer for
			// 15 s, they've arrived: they wait there (your companion, with their marker on your map) and tell you
			// where they are.
			if d < r.bestD-3 || r.bestAt.IsZero() {
				r.bestD, r.bestAt = d, time.Now()
			}
			atCurb := d <= 120 && time.Since(r.bestAt) > 15*time.Second
			if d > 18 && !atCurb {
				if time.Since(r.lastCmd) > 8*time.Second {
					r.lastCmd = time.Now()
					sendCmd("ACT", "drive_car", r.Driver, noID, fmt.Sprintf("%.1f,%.1f,%.1f,10,fast", px, py, pz))
				}
				continue
			}
			if atCurb && d > 18 {
				sendCmd("ACT", "park", r.Driver, noID, "")
				where := describeLocation(dp.X, dp.Y, 0)
				docWrite("ride", fmt.Sprintf("%s pulled up as close as the road gets: %.0f m from you (%s)", r.Name, d, where))
				if r.Passenger == "player" {
					uiToast(fmt.Sprintf("%s is waiting in their car %.0f m away (%s) - they're on your map.", r.Name, math.Round(d/5)*5, where))
				}
			}
			set("waiting")
			r.waitSince, r.lastHurry = time.Now(), time.Now().Add(-6*time.Second)
			rideCompanion(r)
			if r.Passenger != "player" && r.Veh != "" {
				sendCmd("ACT", "ride_in", r.Passenger, r.Veh, "")
			}
			reason := ""
			if strings.HasPrefix(r.Why, "the plan") && r.Passenger == "player" {
				// (1.30) a ride planned earlier: they remember what it's for and where you're going
				reason = " This is the plan you two made earlier: " + strings.TrimPrefix(r.Why, "the plan ")
				if r.HasDest {
					reason += " You're taking them to " + r.DestName + "."
				}
			} else if strings.HasPrefix(r.Why, "texted") && r.Passenger == "player" {
				if th := phoneThreadText(r.Key, 8); th != "" {
					reason = " You came because of this text conversation (newest last):\n" + th + "\nWhat you say follows from it (hurt, stranded, in trouble: check on them)."
				}
			}
			rideSay(r, fmt.Sprintf("(You just pulled up next to %s in your car to give them a ride.%s Tell them to get in.)", r.PassName, reason), P1Directed)
		case "waiting":
			if aboard {
				set("boarding")
				continue
			}
			if !dp.Veh {
				set("car") // they got out: back in first
				continue
			}
			if d > 60 && r.Passenger != "player" {
				set("coming")
				continue
			}
			// (2.0.2) you got into another car instead: they take it you're heading where the map says and
			// follow you there; the waiting is over
			if r.Passenger == "player" && s.Player.Veh && !dp.Inpv {
				rideFollowYou(r, n)
				rideSay(r, "(Instead of getting in your car, "+r.PassName+" got into another car. You figure they're heading where they marked on the map, so you follow them in your car. One short line, no complaining.)", P2Urgent)
				publish("action", r.Name, r.Name+" follows you in their car instead", nil)
				return
			}
			// (2.0.31) you walked off (more than 100 m from the car): the waiting is over. A companion follows you
			// in the car; anyone else drives off
			if r.Passenger == "player" && d > 100 {
				if n.Following || n.Guard {
					rideFollowYou(r, n)
					rideSay(r, "("+r.PassName+" walked off instead of getting in. You stop waiting and follow them in your car. One short line.)", P2Urgent)
					publish("action", r.Name, r.Name+" stopped waiting and follows you in their car", nil)
				} else {
					sendCmd("ACT", "stop_following", r.Driver, noID, "")                                     // not a companion: drives off (TASK_VEHICLE_DRIVE_WANDER)
					go func(key string) { time.Sleep(3 * time.Second); leaveByCar(npcSnapshot(key)) }(r.Key) // (2.0.46) toward their schedule
					rideSay(r, "("+r.PassName+" walked off and left you sitting in your car. You stop waiting and drive off. One short line.)", P2Urgent)
					publish("action", r.Name, r.Name+" stopped waiting in the car (you walked off)", nil)
				}
				addMemory(r.Key, r.PassName+" walked off instead of getting in your car, so you stopped waiting.")
				return
			}
			if r.Passenger != "player" && r.Veh != "" && time.Since(r.lastCmd) > 10*time.Second {
				r.lastCmd = time.Now()
				sendCmd("ACT", "ride_in", r.Passenger, r.Veh, "")
			}
			// (1.31) no nagging: a reminder only at the Game Master's follower pace (and not while you walk up)
			if time.Since(r.lastHurry) >= rideNagGap() && d > 10 {
				r.lastHurry = time.Now()
				w := int(time.Since(r.waitSince).Seconds())
				rideSay(r, fmt.Sprintf("(You're sitting in the driver's seat of your car, engine running, waiting for %s to get in as your passenger. You've been waiting %d seconds. Say something to hurry them up.)", r.PassName, w), P1Directed)
			}
			if time.Since(r.waitSince) > 4*time.Minute {
				rideSay(r, "(You waited ages in the car and "+r.PassName+" never got in. You're leaving. Tell them.)", P1Directed)
				return
			}
		case "boarding":
			if !aboard {
				set("waiting")
				continue
			}
			if r.HasDest {
				set("driving")
				r.lastCmd = time.Time{}
				rideSay(r, fmt.Sprintf("(%s is in the car. You're driving them to %s now. Say something as you pull off.)", r.PassName, r.DestName), P1Directed)
				continue
			}
			set("where_to")
		case "where_to":
			if !aboard {
				set("waiting")
				continue
			}
			if x, y, z, ok := waypointNow(); ok {
				r.DX, r.DY, r.DZ, r.HasDest = x, y, z, true
				r.DestName = describeLocation(x, y, 0)
				set("driving")
				r.lastCmd = time.Time{}
				rideSay(r, fmt.Sprintf("(%s marked where to go on the map: %s. You're driving there now. Say something.)", r.PassName, r.DestName), P1Directed)
				continue
			}
			// (2.0.3) you hopped into their car and haven't marked anywhere: after a little while they pick where
			// they're going themselves (where their day takes them) and say so
			if r.Own && r.asked && time.Since(r.lastHurry) > 25*time.Second {
				if pl, ok := ownDestination(npcSnapshot(r.Key)); ok {
					r.DX, r.DY, r.DZ, r.HasDest, r.DestName = pl.X, pl.Y, pl.Z, true, pl.Name
					set("driving")
					r.lastCmd = time.Time{}
					rideSay(r, fmt.Sprintf("(%s didn't say where to, so you're going where you were headed anyway: %s. Tell them where you're going as you pull off.)", r.PassName, pl.Name), P1Directed)
					continue
				}
			}
			if !r.asked {
				r.asked = true
				r.lastHurry = time.Now()
				ask := fmt.Sprintf("(%s is in the car. Ask them where to: they should put it on the map.)", r.PassName)
				if r.Own {
					ask = fmt.Sprintf("(%s just got into your car as your passenger. Ask where they want to go (they can mark it on the map), or say you're heading somewhere yourself.)", r.PassName)
				}
				rideSay(r, ask, P1Directed)
			} else if time.Since(r.lastHurry) > rideNagGap() {
				r.lastHurry = time.Now()
				rideSay(r, "(Still waiting for "+r.PassName+" to say where to go (mark it on the map). Say something.)", P2Urgent)
			}
		case "driving":
			if !dp.Veh {
				set("car")
				continue
			}
			// (2.0.3) the player got out on the way: the ride's over, they stop
			if r.Passenger == "player" && !aboard && !s.Player.Veh {
				sendCmd("ACT", "clear", r.Driver, noID, "")
				rideSay(r, "("+r.PassName+" got out of your car before you got to "+r.DestName+". Say something short.)", P2Urgent)
				return
			}
			// the player may move the waypoint on the way
			if r.Passenger == "player" && r.DestName != "" {
				if x, y, z, ok := waypointNow(); ok && math.Hypot(x-r.DX, y-r.DY) > 30 {
					r.DX, r.DY, r.DZ = x, y, z
					r.DestName = describeLocation(x, y, 0)
					r.lastCmd = time.Time{}
				}
			}
			// (2.0.9) aim for the road in front of the place, not the place itself (often inside the building)
			if r.parkFor != [2]float64{r.DX, r.DY} {
				dx, dy, dz := r.DX, r.DY, r.DZ
				px, py, pz := parkSpot(dx, dy, dz)
				r.pX, r.pY, r.pZ, r.parkFor = px, py, pz, [2]float64{dx, dy}
				r.lastCmd = time.Time{}
			}
			now := time.Now()
			sp := 0.0
			if !r.lt.IsZero() {
				sp = math.Hypot(dp.X-r.lx, dp.Y-r.ly) / now.Sub(r.lt).Seconds()
			}
			r.lx, r.ly, r.lt = dp.X, dp.Y, now
			if sp < 2.2 {
				if r.slowSince.IsZero() {
					r.slowSince = now
				}
			} else {
				r.slowSince = time.Time{}
			}
			slowFor := time.Duration(0)
			if !r.slowSince.IsZero() {
				slowFor = now.Sub(r.slowSince)
			}
			dd := math.Hypot(dp.X-r.DX, dp.Y-r.DY)
			traffic := trafficAround(s, dp.X, dp.Y, r.Driver)
			if closeEnough(dd, slowFor, traffic) || math.Hypot(dp.X-r.pX, dp.Y-r.pY) < 7 {
				set("arrived")
				// pull over on the street, then whoever's going in walks the rest
				sendCmd("ACT", "park", r.Driver, noID, "")
				dest := fmt.Sprintf("%.1f,%.1f,%.1f", r.DX, r.DY, r.DZ)
				if r.Passenger != "player" {
					pass := r.Passenger
					go func() {
						time.Sleep(2500 * time.Millisecond)
						sendCmd("ACT", "leave_vehicle", pass, noID, "")
						time.Sleep(3 * time.Second)
						sendCmd("ACT", "goto", pass, noID, dest)
					}()
				}
				if r.Own || r.Passenger != "player" {
					drv := r.Driver // they were going there themselves: they park and walk in too
					go func() {
						time.Sleep(3 * time.Second)
						sendCmd("ACT", "leave_vehicle", drv, noID, "")
						time.Sleep(3 * time.Second)
						sendCmd("ACT", "goto", drv, noID, dest)
					}()
				}
				rideSay(r, fmt.Sprintf("(You've arrived at %s with %s. Say so.)", r.DestName, r.PassName), P1Directed)
				addMemory(r.Key, "You gave "+r.PassName+" a ride to "+r.DestName)
				emitEvent("ride_arrived", map[string]any{"destination": r.DestName}, r.Driver, r.Passenger, EmitOpts{Text: r.Name + " drove " + r.PassName + " to " + r.DestName, Importance: 2})
				return
			}
			if time.Since(r.lastCmd) > 12*time.Second {
				r.lastCmd = time.Now()
				sendCmd("ACT", "drive_car", r.Driver, noID, fmt.Sprintf("%.1f,%.1f,%.1f,5", r.pX, r.pY, r.pZ))
			}
		}
	}
}

func rideStatus() []map[string]any {
	rideMu.Lock()
	defer rideMu.Unlock()
	var out []map[string]any
	for _, r := range rides {
		if time.Since(r.Started) < 30*time.Minute {
			out = append(out, map[string]any{"driver": r.Name, "passenger": r.PassName, "state": r.State, "destination": r.DestName, "note": r.Note})
		}
	}
	return out
}

// ---------------------------------------------------------------- cars around (GetInCar)

type carRef struct {
	ID, Label string
	V         VehInfo
}

var (
	carsMu    sync.Mutex
	carsShown = map[string][]carRef{} // NPC key -> the list they were shown
)

// carsAroundText: the cars near a person, with IDs (C1..), for their prompt.
func carsAroundText(id string) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(id)
	if !ok {
		return ""
	}
	n := npcSnapshot(id)
	travelMu.Lock()
	mine := ownCars[n.Key]
	travelMu.Unlock()
	var refs []carRef
	for _, v := range s.Vehs {
		d := math.Hypot(v.X-p.X, v.Y-p.Y)
		if v.ID == "" || d > 40 {
			continue
		}
		label := vehicleName(v.MK)
		switch {
		case v.ID == mine:
			label = "your own car (" + label + ")"
		case v.Mine:
			label = playerName() + "'s car (" + label + ")"
		case v.Driver != "":
			label += ", " + npcName(v.Driver) + " driving"
		default:
			label += ", parked"
		}
		refs = append(refs, carRef{V: v, Label: fmt.Sprintf("%s, %.0f m", label, d)})
		if len(refs) >= 6 {
			break
		}
	}
	for i := range refs {
		refs[i].ID = fmt.Sprintf("C%d", i+1)
	}
	carsMu.Lock()
	carsShown[n.Key] = refs
	carsMu.Unlock()
	var b strings.Builder
	for _, r := range refs {
		fmt.Fprintf(&b, "- %s: %s\n", r.ID, r.Label)
	}
	return strings.TrimSpace(b.String())
}

func carByRef(viewerKey, ref string) (VehInfo, bool) {
	carsMu.Lock()
	defer carsMu.Unlock()
	for _, r := range carsShown[viewerKey] {
		if strings.EqualFold(strings.TrimSpace(ref), r.ID) {
			return r.V, true
		}
	}
	return VehInfo{}, false
}

func vehicleName(mk string) string {
	loadRuntimeData()
	if v, ok := rtVehicles[strings.ToUpper(mk)]; ok && v.Name != "" {
		return v.Name
	}
	return "a car"
}

// inRide: someone driving or being picked up right now (talk packages leave them alone).
func inRide(id string) bool {
	if id == "" || id == "player" {
		return false
	}
	rideMu.Lock()
	defer rideMu.Unlock()
	for _, r := range rides {
		if r.State != "arrived" && r.State != "failed" && (r.Driver == id || r.Passenger == id) {
			return true
		}
	}
	return false
}

func rideActions() []*ActionDef {
	return []*ActionDef{
		{Name: "GiveRide", Category: "Companion", DefaultOn: true, Params: `{"destination": "optional: a place name; leave empty and they'll mark it on the map"}`,
			Description: "Give the player a ride in your car: you get in the driver's seat (your own car), wait for them to get in, then drive where they want (a place they named, or what they mark on the map).",
			Effect:      "own car, waits at the wheel (hurries them every 10 s), drives to the destination or the map waypoint", When: "not fighting",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return !p.Combat && activeRide(n.Key) == nil && !(p.Veh && p.Inpv && s.Player.Veh) /* (2.0.91) already riding in your car */
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				var dest *Place
				if d := strings.TrimSpace(prm["destination"]); d != "" && !strings.EqualFold(d, "map") {
					if pl, ok := resolvePlace(d, n.ID); ok {
						dest = &pl
					}
				}
				msg, err := startRide(n, "player", dest, "asked in person")
				if err != nil {
					publish("action", n.Name, "GiveRide: "+err.Error(), nil)
					return ""
				}
				return msg
			}},
		{Name: "GiveRideToPerson", Category: "Social", DefaultOn: true, Params: `{"passenger": "name or description of who you drive", "destination": "where to: a place name"}`,
			Description: "Drive someone else (not the player) somewhere in your car: you wait at the wheel until they're in, then drive there.",
			Effect:      "own car, the passenger gets in, drives to the destination", When: "not fighting, someone else around",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return !p.Combat && otherPeople(s, n.ID) > 0 && activeRide(n.Key) == nil
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				t, ok := findPedByDescription(s, n.ID, strings.ToLower(prm["passenger"]))
				if !ok {
					publish("action", n.Name, "GiveRideToPerson: nobody here like "+prm["passenger"], nil)
					return ""
				}
				pl, ok := resolvePlace(prm["destination"], n.ID)
				if !ok {
					publish("action", n.Name, "GiveRideToPerson: no place called "+prm["destination"], nil)
					return ""
				}
				getNPC(t.ID)
				if _, err := startRide(n, t.ID, &pl, "offered"); err != nil {
					publish("action", n.Name, "GiveRideToPerson: "+err.Error(), nil)
				}
				return ""
			}},
		{Name: "GetInCar", Category: "Movement", DefaultOn: true, Params: `{"car": "the ID from 'Cars around' (C1, C2...)", "who": "me, or the name of who gets in"}`,
			Description: "Get into a car as a passenger (or tell someone with you to): one of the cars listed under 'Cars around'.",
			Effect:      "TASK_ENTER_VEHICLE into a free passenger seat", When: "on foot, a car close by",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Combat && len(s.Vehs) > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				v, ok := carByRef(n.Key, prm["car"])
				if !ok || v.ID == "" {
					carsAroundText(n.ID)
					v, ok = carByRef(n.Key, prm["car"])
				}
				if !ok || v.ID == "" {
					publish("action", n.Name, "GetInCar: no car "+prm["car"], nil)
					return ""
				}
				who := n.ID
				if w := strings.ToLower(strings.TrimSpace(prm["who"])); w != "" && w != "me" && w != "myself" && w != "i" {
					if t, ok := findPedByDescription(s, n.ID, w); ok {
						who = t.ID
					}
				}
				sendCmd("ACT", "ride_in", who, v.ID, "")
				return ""
			}},
	}
}

func init() { actionDefs = append(actionDefs, rideActions()...) }

// lastPlayerText: the player's last text to them.
func lastPlayerText(key string) string {
	th := thread(key)
	for i := len(th) - 1; i >= 0; i-- {
		if th[i].From == "player" {
			return th[i].Text
		}
	}
	return ""
}

// onHopIn (2.0.3): the player got into the car of one of ViceNet's drivers as a passenger. The driver gives them
// a ride: to the map waypoint if one is set, else they ask, and if the player doesn't say they go where they
// were headed. They know where they're driving (rideNote, in their prompt).
func onHopIn(driver string) {
	var s *Snapshot
	for i := 0; i < 24; i++ { // up to 12 s to sit down
		time.Sleep(500 * time.Millisecond)
		if w := currentWorld(); w != nil && w.Player.Veh {
			if p, ok := w.ped(driver); ok && p.Inpv {
				s = w
				break
			}
		}
	}
	n := npcSnapshot(driver)
	if s == nil || n.Key == "" || activeRide(n.Key) != nil {
		return
	}
	var dest *Place
	if x, y, z, ok := waypointNow(); ok {
		dest = &Place{X: x, Y: y, Z: z, Name: describeLocation(x, y, 0)}
	}
	if _, err := startRide(n, "player", dest, "you got into their car"); err != nil {
		docWrite("ride", n.Name+": no ride ("+err.Error()+")")
		return
	}
	rideMu.Lock()
	if r := rides[n.Key]; r != nil {
		r.Own = true
	}
	rideMu.Unlock()
}

// ownDestination (2.0.3): where the driver is headed on their own: their usual spot for this hour (if it isn't
// right here), else home.
func ownDestination(n NPC) (Place, bool) {
	s := currentWorld()
	if s == nil {
		return Place{}, false
	}
	if it, ok := scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); ok && it.LocationName != "" {
		x, y, z := it.LocationCoords[0], it.LocationCoords[1], it.LocationCoords[2]
		if x == 0 && y == 0 {
			if pl, ok := resolvePlace(it.LocationName, n.ID); ok {
				x, y, z = pl.X, pl.Y, pl.Z
			}
		}
		if (x != 0 || y != 0) && math.Hypot(x-s.Player.X, y-s.Player.Y) > 150 {
			return Place{X: x, Y: y, Z: z, Name: it.LocationName}, true
		}
	}
	for _, it := range scheduleOf(n) {
		if it.Category == "home" && it.LocationName != "" {
			x, y, z := it.LocationCoords[0], it.LocationCoords[1], it.LocationCoords[2]
			if (x != 0 || y != 0) && math.Hypot(x-s.Player.X, y-s.Player.Y) > 150 {
				return Place{X: x, Y: y, Z: z, Name: it.LocationName}, true
			}
		}
	}
	return Place{}, false
}

// travelNote (2.0.8): for someone riding along, not driving, while another companion drives the player
// somewhere: they get the same "already committed to this trip" grounding the driver gets from rideNote, so
// they don't pitch a different plan or destination mid-ride either.
func travelNote(speakerID string) []string {
	s := currentWorld()
	if s == nil || !s.Player.Veh || s.Player.Drv {
		return nil
	}
	sp, ok := s.ped(speakerID)
	if !ok || !sp.Inpv {
		return nil
	}
	for _, q := range s.Peds {
		if q.Inpv && q.Drv && q.ID != speakerID {
			if r := activeRide(memKey(q.ID)); r != nil && r.DestName != "" {
				return []string{npcName(q.ID) + " is driving everyone to " + r.DestName + " right now. Stick with that: conversation, catching up, whatever's on your mind is fine, but this isn't the moment to propose going somewhere else or doing something different - that can wait until you get there."}
			}
		}
	}
	return nil
}

// rideNote (2.0.3): for the driver's prompt: who they're driving and where (so they know where they're going).
func rideNote(key string) []string {
	r := activeRide(key)
	if r == nil {
		return nil
	}
	rideMu.Lock()
	defer rideMu.Unlock()
	switch {
	case r.State == "driving" && r.DestName != "":
		how := ""
		if s := currentWorld(); s != nil {
			if p, ok := s.ped(r.Driver); ok {
				how = " It's " + proximityText(math.Hypot(p.X-r.DX, p.Y-r.DY), trafficAround(s, p.X, p.Y, r.Driver)) + "; you'll park on the street nearby, not drive up to the door."
			}
		}
		return []string{fmt.Sprintf("You're driving %s to %s right now (you know the way).%s If they want to go somewhere else, use SetRideDestination.", r.PassName, r.DestName, how)}
	case r.State == "where_to" || r.State == "boarding":
		return []string{fmt.Sprintf("%s is in your car as your passenger and you haven't settled where you're going yet: ask, or pick where you're headed (SetRideDestination).", r.PassName)}
	}
	where := ""
	if r.Passenger == "player" && (r.State == "car" || r.State == "coming") {
		// (2.0.37) the truth about how far off they are: they said "I'm right here" from 200 m away, on foot
		if s := currentWorld(); s != nil {
			if p, ok := s.ped(r.Driver); ok {
				d := math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y)
				car := "driving over"
				if !p.Veh {
					car = "still getting into your car"
				}
				where = fmt.Sprintf(" You are NOT there yet: you're %s, about %.0f m away. Don't say you've arrived or that you're right there until you pull up.", car, math.Round(d/10)*10)
			} else {
				where = " You are NOT there yet: still on your way. Don't say you've arrived or that you're right there."
			}
		}
	}
	return []string{fmt.Sprintf("You're giving %s a ride%s.%s", r.PassName, map[bool]string{true: " to " + r.DestName, false: ""}[r.DestName != ""], where)}
}

func init() {
	actionDefs = append(actionDefs, &ActionDef{Name: "SetRideDestination", Category: "Rides", DefaultOn: true,
		Params:      `{"place": "where you're driving: a business, landmark, street or district (what the passenger asked for, or where you're headed)"}`,
		Description: "You're driving and the player is your passenger: set (or change) where you're driving the two of you, and go there.",
		Effect:      "your ride's destination is set and you drive there (TASK_VEHICLE_DRIVE_TO_COORD)", When: "you're driving, the player is in your car",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Veh && p.Drv && p.Inpv && s.Player.Veh },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			pl, ok := resolvePlace(strings.TrimSpace(prm["place"]), n.ID)
			if !ok {
				publish("action", n.Name, "SetRideDestination: no place called "+prm["place"], nil)
				return ""
			}
			if pl.Z == 0 {
				pl.Z = s.Player.Z
			}
			if r := activeRide(n.Key); r != nil {
				rideMu.Lock()
				r.DX, r.DY, r.DZ, r.HasDest, r.DestName = pl.X, pl.Y, pl.Z, true, pl.Name
				r.lastCmd = time.Time{}
				if r.State == "where_to" || r.State == "boarding" {
					r.State = "driving"
				}
				rideMu.Unlock()
			} else if _, err := startRide(n, "player", &pl, "they set off for "+pl.Name); err != nil {
				return ""
			} else {
				rideMu.Lock()
				if r := rides[n.Key]; r != nil {
					r.Own = true
				}
				rideMu.Unlock()
			}
			_ = setWaypoint(pl.X, pl.Y, pl.Z)
			return n.Name + " is driving you to " + pl.Name
		}})
}

// rideCompanion (2.0.38): someone who came to pick you up is your companion from the moment they pull up (the
// companion package, like a meet-up or a visit). While the ride lasts they're kept at the wheel of their own car
// (the busy package: the follow loop would pull them out to walk after you, or into your car).
func rideCompanion(r *Ride) {
	if r.Passenger != "player" || r.madeComp {
		return
	}
	r.madeComp = true
	makeCompanion(r.Driver, "picked you up")
	sendCmd("ACT", "busy", r.Driver, noID, "1800000,3000")
	registerPackage(r.Driver, BusyPackage, 40, 0, false, "none", "", "ride")
}

// rideFollowYou (2.0.41): they follow you in their car - a companion with the full FollowInCar (behind your car,
// back in after a crash, unstuck), anyone else with the one-off follow.
func rideFollowYou(r *Ride, n NPC) {
	if f := npcSnapshot(r.Key); f.Following || f.Guard || n.Following || n.Guard {
		startCarFollow(f)
		return
	}
	sendCmd("ACT", "car_follow", r.Driver, noID, "")
}

// aboardPlayer: the player is in the car this driver drives.
func aboardPlayer(s *Snapshot, dp Ped) bool { return s.Player.Veh && dp.Inpv }
