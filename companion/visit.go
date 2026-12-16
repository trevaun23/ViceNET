package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"
)

// Visits (1.16.2): a persistent NPC comes to see the player (or another person near the player). One sequence
// for every way a visit starts (the VisitPlayer phone action, a meeting "here", the dashboard, the GoSee
// action):
//   1. find who plays them: their own ped if it's still in the game; else an ambient ped of the same model
//      (one who is driving and out of view first: they drive up). VISE gives plugins no way to create a ped yet,
//      so when nobody of their look is around, the visit can't happen and the player is told why.
//   2. a text to the player when they set off from further away ("I'm close, be there in a minute").
//   3. in a car: drive up, stop near the target, get out. On foot: walk over (run only when it's urgent).
//   4. within shouting range: they call out to the target.
//   5. at talking distance: the visit has arrived; they stand and talk.

type Visit struct {
	Key, Name, Target, TargetName, Ent string
	Why                                string // 1.21: why they came ("texted": the phone conversation is the reason)
	Bring                              string // 1.23: a friend they bring along ("one of my girlfriends")
	brought                            bool
	Urgent                             bool
	State                              string // setting_off, driving, walking, arrived, failed
	Started                            time.Time
	texted, called, outOfCar           bool
	lastCmd                            time.Time
	By                                 string // 1.29: "car" (spawned in their car out of sight, park, get out), "foot" or "" (auto)
	chasing                            bool   // 1.29: driving after the player, who's driving
	lastShout                          time.Time
	slowSince                          time.Time
	parkX, parkY, parkZ                float64
	parkSet                            bool
	From                               string // 1.29: where they came from (their schedule)
	Hostile                            bool   // 2.0.2: they come to hurt the player
	companion                          bool   // 2.0.32: became the player's companion within 100 m
	attacked                           bool
	DestX, DestY, DestZ                float64 // 2.0.59: where they drive to: where the target was when the visit was set up
	destSet                            bool
}

var (
	visitMu sync.Mutex
	visits  = map[string]*Visit{}
)

// startVisit begins the visit sequence. target: "player" or a ped/NPC id near the player.
func startVisit(n NPC, target string, urgent bool, why string) (string, error) {
	return startVisitB(n, target, urgent, why, "")
}

// startVisitB: a visit, bringing someone along (bring: what kind of friend; "" nobody).
func startVisitB(n NPC, target string, urgent bool, why, bring string) (string, error) {
	return startVisitHow(n, target, urgent, why, bring, "")
}

// startVisitHow (1.29): by "car": they come in their own car (spawned out of sight unless they're already within
// 250 m), park near the player, get out and walk up; "foot": on foot; "": whatever fits. Whatever was asked, a
// player driving faster than 10 mph gets a visitor in a car who drives after them.
func startVisitHow(n NPC, target string, urgent bool, why, bring, by string) (string, error) {
	return startVisitFull(n, target, urgent, why, bring, by, false)
}

// startHostileVisit (2.0.2): they come after the player to hurt them: spawned further off (in their car or on
// foot), no friendly text, and they attack when they get close.
func startHostileVisit(n NPC, by, why string) (string, error) {
	return startVisitFull(n, "player", true, firstNonEmpty(why, "coming after them"), "", by, true)
}

func startVisitFull(n NPC, target string, urgent bool, why, bring, by string, hostile bool) (string, error) {
	if n.Deceased {
		return "", errors.New(n.Name + " is dead")
	}
	s := currentWorld()
	if s == nil || !isConnected() {
		// (2.0.30) a visit is never called off: it waits for the game and starts once it's there
		go func() {
			for i := 0; i < 2400; i++ { // up to an hour of the game being away
				time.Sleep(1500 * time.Millisecond)
				if w := currentWorld(); w != nil && isConnected() && gameState() != "paused" {
					if _, err := startVisitFull(n, target, urgent, why, bring, by, hostile); err != nil {
						docWrite("visit", n.Name+": "+err.Error())
					}
					return
				}
			}
		}()
		return n.Name + " is on the way (once the game is back)", nil
	}
	if target == "" || target == "player" {
		encounterHow(n.Key, "visit")
		// (1.23) coming over replaces any meeting somewhere else that was still open
		if m := pendingMeeting(n.Key); m != nil && m.State != "scheduled" && math.Hypot(m.X-s.Player.X, m.Y-s.Player.Y) > 60 {
			setMeeting(m, "cancelled", "replaced by a visit")
			addMemory(n.Key, "The plan changed: instead of meeting at "+m.Place+", you're going over to where "+playerName()+" is.")
		}
	}
	if target == "" {
		target = "player"
	}
	tname := playerName()
	if target != "player" {
		tname = npcName(target)
		if _, ok := s.ped(target); !ok {
			return "", errors.New(tname + " isn't near the player, so nobody would see the visit")
		}
	}
	if r := activeRide(n.Key); r != nil && target == "player" {
		// (2.0.31) waiting in the car for the player, or on the way to pick them up: the new visit replaces it
		// (they drive over to where the player is now)
		rideMu.Lock()
		r.State = "failed"
		rideMu.Unlock()
		docWrite("visit", n.Name+": stopped waiting in the car; drives over to "+tname+" instead")
	}
	visitMu.Lock()
	if v := visits[n.Key]; v != nil && v.State != "arrived" && v.State != "failed" {
		visitMu.Unlock()
		return n.Name + " is already on the way", nil
	}
	visitMu.Unlock()
	if target == "player" && s.Player.Veh && s.Player.Speed > 4.47 {
		by = "car" // you're driving: they come by car and drive after you
	}
	ent, how, err := visitorEntityFull(n, s, by, hostile)
	if err != nil {
		// (2.0.30) nobody to play them right now: the visit still happens, runVisit keeps trying to spawn them
		docWrite("visit", n.Name+": not in the world yet ("+err.Error()+"); trying again")
		ent, how = "", "being brought into the world"
	}
	v := &Visit{Key: n.Key, Name: n.Name, Target: target, TargetName: tname, Ent: ent, Urgent: urgent, State: "setting_off", Started: time.Now(), Why: why, Bring: bring, By: by, From: comingFrom(n), Hostile: hostile}
	// (2.0.59) the destination: where the player (or the person visited) is right now
	if target == "player" {
		v.DestX, v.DestY, v.DestZ, v.destSet = s.Player.X, s.Player.Y, s.Player.Z, true
	} else if t, ok := s.ped(target); ok {
		v.DestX, v.DestY, v.DestZ, v.destSet = t.X, t.Y, t.Z, true
	}
	visitMu.Lock()
	visits[n.Key] = v
	visitMu.Unlock()
	if ent != "" {
		keepAlive(ent)
	}
	ensureCar(n.Key)
	docWrite("visit", fmt.Sprintf("%s visits %s (%s; %s)", n.Name, tname, how, why))
	publish("action", n.Name, fmt.Sprintf("%s is coming to see %s (%s)", n.Name, tname, how), nil)
	go runVisit(v)
	return n.Name + " is on the way", nil
}

// visitorEntity: the ped who plays the visitor, and how they were found.
func visitorEntity(n NPC, s *Snapshot) (string, string, error) { return visitorEntityBy(n, s, "") }

func visitorEntityBy(n NPC, s *Snapshot, by string) (string, string, error) {
	return visitorEntityFull(n, s, by, false)
}

func visitorEntityFull(n NPC, s *Snapshot, by string, hostile bool) (string, string, error) {
	if n.ID != "" {
		if id, ok := inWorld(s, n); ok {
			linkEntity(n.Key, id)
			// within 120 m (or 250 m already in a car, or you're inside): they come as they are, nobody is spawned
			if p, ok := s.ped(id); ok && (s.distToPlayer(p) <= 120 || (s.distToPlayer(p) <= 250 && (p.Veh || s.Player.Interior != 0))) {
				return id, "already around", nil
			}
		}
	}
	// (2.0.34) still in the game somewhere (an errand, out of range): THEM, never a second copy. Driving: they
	// drive over; on foot far off: brought up out of sight behind you.
	if id, how, ok := existingVisitor(n, s); ok {
		linkEntity(n.Key, id)
		withNPC(n.Key, func(x *NPC) { x.Despawned = false })
		return id, how, nil
	}
	if n.ModelKey == "" || strings.Trim(n.ModelKey, "0") == "" {
		return "", "", errors.New(n.Name + "'s look (ped model) wasn't recorded, so nobody can play them")
	}
	// (2.0.13) a story / unique character exists once: if they're anywhere in the loaded world they're moved
	// here (out of view behind the player) instead of a second copy being spawned
	if uniqueCharacter(n) {
		if id, how, done, err := moveUniqueHere(n, s, hostile); done {
			return id, how, err
		}
	}
	// (1.19) their own self, spawned: in their own car out of sight, else on foot behind the player
	ensureCar(n.Key)
	n = npcSnapshot(n.Key)
	// (2.0.31) always in their car, driving up and getting out, unless the player is inside a building (then on
	// foot). A failed car spawn is tried once more before they walk.
	if s.Player.Interior != 0 && by != "car" {
		// inside: on foot, out of sight behind the player
	} else {
		var lastErr error
		for try := 0; try < 2; try++ {
			if try > 0 {
				if w := currentWorld(); w != nil {
					s = w
				}
			}
			// (2.0.59) on foot a few hundred metres off, their car brought next to them, in, and drive over (the
			// way a companion leaving you goes); the old "spawned at the wheel" only when that can't be done
			id, how, err := spawnVisitorOnFootFar(n, s, hostile)
			if err != nil {
				docWrite("visit", n.Name+": not on foot by their car ("+err.Error()+"); spawned at the wheel instead")
				id, how, err = spawnVisitorInCarD(n, s, hostile)
			}
			if err == nil {
				linkEntity(n.Key, id)
				withNPC(n.Key, func(x *NPC) { x.Despawned = false })
				return id, how, nil
			}
			lastErr = err
			if err.Error() == "no car on record" {
				break
			}
		}
		docWrite("visit", n.Name+": no car spawn ("+lastErr.Error()+")")
	}
	{
		dist := 30.0
		if hostile {
			dist = 65 // (2.0.2) someone coming to hurt you starts further off
		}
		x, y, z := spawnBehind(s, dist)
		if id, err := spawnPersonAt(n, x, y, z, s.Player.H); err == nil {
			linkEntity(n.Key, id)
			withNPC(n.Key, func(x *NPC) { x.Despawned = false })
			return id, "spawned out of view, on foot", nil
		} else {
			docWrite("visit", n.Name+": spawn failed ("+err.Error()+"), a passer-by of the same look plays them")
		}
	}
	taken := map[string]bool{}
	for _, o := range personas() {
		if o.ID != "" {
			taken[o.ID] = true
		}
	}
	// a same-model ambient ped: driving and out of view first (they drive up), then on foot out of view
	best, bestScore := Ped{}, math.MaxFloat64
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.PC != 0 || p.Follower || p.Guard || taken[p.ID] || p.Inpv {
			continue
		}
		if !strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
			continue
		}
		d := s.distToPlayer(p)
		if d > 250 {
			continue
		}
		score := d
		if p.Veh && p.Drv {
			score -= 200 // a driver: arrives by car
		}
		if p.SX != nil && *p.SX > 0 && *p.SX < 1 && d < 30 {
			score += 100 // right in view: a stranger suddenly being them looks odd
		}
		if score < bestScore {
			best, bestScore = p, score
		}
	}
	if best.ID != "" {
		linkEntity(n.Key, best.ID)
		withNPC(n.Key, func(x *NPC) { x.Despawned = false })
		how := "a passer-by of the same look takes their place"
		if best.Veh {
			how = "they drive up (a driver of the same look takes their place)"
		}
		return best.ID, how, nil
	}
	return "", "", errors.New("they couldn't be spawned and nobody who looks like " + n.Name + " is around to play them")
}

func runVisit(v *Visit) {
	n, _ := personaByKey(v.Key)
	failWhy := "they didn't get there in time"
	defer func() {
		visitBlip(v, false) // (2.0.59)
		visitMu.Lock()
		failed := v.State != "arrived"
		if failed {
			v.State = "failed"
		}
		visitMu.Unlock()
		if failed {
			// (1.31) a visit that doesn't happen is said, never left as "I'm here, waiting" with nobody there
			publish("action", v.Name, v.Name+"'s visit didn't happen: "+failWhy, nil)
			addMemory(v.Key, "You meant to go see "+v.TargetName+" but didn't make it ("+failWhy+"). You are NOT there waiting.")
			if v.Target == "player" && hasContact(v.Key) && !v.Hostile {
				npcTexts(v.Key, visitFailText(), "", "visit")
			}
		}
	}()
	// (2.0.30) a visit is never called off: whatever goes wrong (no spawn, a spawn the game culled, stuck on the
	// way, the game paused or gone), they're brought in again, closer, until they're there. Only their death ends it.
	var seenAt, lastTry, bestAt, lastSeen time.Time
	best := math.MaxFloat64
	tries := 0
	respawn := func(s *Snapshot, why string) {
		lastTry = time.Now()
		tries++
		pn, ok2 := personaByKey(v.Key)
		if !ok2 || pn.Deceased {
			return
		}
		// (2.0.34) the one already out there (driving over from far, on foot somewhere) is used: a respawn made a
		// second (third...) copy of the same person while the first still existed
		if v.Ent != "" {
			if e, ok := entityInfo(v.Ent); ok && e.Exists && sameModel(e.MK, pn.ModelKey) {
				if fightingNow(s, v.Ent) {
					return // (2.0.34) a fight on: they stay where they are (no moving them to you mid-shootout)
				}
				d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y)
				if e.Veh && d < 800 {
					sendCmd("ACT", "drive_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
					docWrite("visit", v.Name+": "+why+"; still driving over ("+fmt.Sprintf("%.0f", d)+" m)")
					return
				}
				if s.Player.Interior == 0 && d > 120 { // (2.0.34b) outdoors: their car comes to them, they drive over
					if veh, _ := ownCarNearAt(pn, Ped{ID: v.Ent, X: e.X, Y: e.Y, Z: e.Z}, s); veh != "" {
						sendCmd("ACT", "take_car", v.Ent, veh, "run")
						go driveOverWhenIn(pn.Key, v.Ent)
						docWrite("visit", v.Name+": "+why+"; getting in their car to drive over")
						return
					}
				}
				x, y, z := spawnBehind(s, 28)
				placePed(v.Ent, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
				visitMu.Lock()
				v.By, v.parkSet, v.outOfCar = "foot", false, true
				visitMu.Unlock()
				seenAt, best, bestAt = time.Time{}, math.MaxFloat64, time.Now()
				docWrite("visit", v.Name+": "+why+"; the same person brought up behind you")
				return
			}
		}
		dist := 28.0
		if tries > 2 {
			dist = 18 // closer each time, still behind you
		}
		var id string
		var err error
		carNow := false
		if s.Player.Interior == 0 && !v.Hostile && tries <= 2 {
			// (2.0.31) outside: in their car again (the one they came in, if it's still there)
			if cid, _, cerr := spawnVisitorOnFootFar(pn, s, false); cerr == nil { // (2.0.59) on foot by their car
				id, carNow = cid, true
			} else if cid, _, cerr := spawnVisitorInCarD(pn, s, false); cerr == nil {
				id, carNow = cid, true
			}
		}
		if carNow {
			// spawned in their car
		} else if pn.ModelKey != "" {
			x, y, z := spawnBehind(s, dist)
			id, err = spawnPersonAt(pn, x, y, z, s.Player.H)
		} else {
			err = errors.New("no ped model recorded")
		}
		if err != nil {
			// anyone who can play them (their own self within 250 m, a passer-by of the same look)
			id, _, err = visitorEntityFull(pn, s, "foot", v.Hostile)
		}
		if err != nil {
			docWrite("visit", v.Name+": "+why+"; bringing them in failed ("+err.Error()+"), trying again")
			return
		}
		if old := v.Ent; old != "" && old != id {
			sendCmd("ACT", "release", old, noID, "") // the body that never made it goes back to the game
		}
		linkEntity(v.Key, id)
		withNPC(v.Key, func(x *NPC) { x.Despawned = false })
		visitMu.Lock()
		v.Ent, v.By, v.parkSet, v.outOfCar, v.chasing = id, map[bool]string{true: "car", false: "foot"}[carNow], false, false, false
		visitMu.Unlock()
		keepAlive(id)
		seenAt, best, bestAt = time.Time{}, math.MaxFloat64, time.Now()
		docWrite("visit", v.Name+": "+why+"; brought in again "+map[bool]string{true: "in their car", false: "on foot out of sight"}[carNow])
	}
	for {
		time.Sleep(1500 * time.Millisecond)
		s := currentWorld()
		if s == nil || !isConnected() {
			continue
		}
		if st := gameState(); st == "paused" || st == "in the background" {
			continue
		}
		if pn, ok := personaByKey(v.Key); ok && pn.Deceased {
			failWhy = v.Name + " died"
			return
		}
		if v.Ent == "" {
			// (2.0.92) every 10 s, again and again, made a pile of half-made people and cars while the spawner
			// kept saying "failed" (a lag spike): now 10 s, 20 s, 40 s... up to 2 minutes between tries. The visit
			// still never gives up.
			wait := 10 * time.Second
			for k := 1; k < tries && wait < 2*time.Minute; k++ {
				wait *= 2
			}
			if wait > 2*time.Minute {
				wait = 2 * time.Minute
			}
			if time.Since(lastTry) > wait {
				respawn(s, "not in the world yet")
			}
			continue
		}
		p, ok := s.ped(v.Ent)
		if !ok || p.Dead {
			// never showed up (a spawn the game culled), gone for good (40 s unseen), or the body playing them
			// died: again. (2.0.31) one missed snapshot isn't "gone": that respawned a visitor who was driving up
			if (seenAt.IsZero() && time.Since(v.Started) > 25*time.Second && time.Since(lastTry) > 25*time.Second) ||
				(!seenAt.IsZero() && time.Since(lastSeen) > 40*time.Second && time.Since(lastTry) > 40*time.Second) || (ok && p.Dead) {
				respawn(s, "not in the game near you")
			}
			continue
		}
		lastSeen = time.Now()
		visitBlip(v, !v.companion && !p.Follower && !p.Guard) // (2.0.59) the moving map icon while on the way
		// (2.0.44) they're your companion now and sitting in your car (or on your tail as one): the visit is
		// over - nothing here tells them to get out and walk up any more (that was the in-and-out every 30 s)
		if f := npcSnapshot(v.Key); v.Target == "player" && (f.Following || f.Guard || p.Follower || p.Guard) && (p.Inpv || v.companion) {
			visitMu.Lock()
			v.State = "arrived"
			visitMu.Unlock()
			docWrite("visit", v.Name+": with you now as your companion; the visit is done")
			return
		}
		if seenAt.IsZero() {
			seenAt, bestAt = time.Now(), time.Now()
		}
		// stuck: no closer for 90 s (blocked path, wrong side of a wall, lost in traffic): brought in again
		if dd := math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y); v.Target == "player" && !v.chasing && !v.companion {
			if dd < best-3 {
				best, bestAt = dd, time.Now()
			} else if time.Since(bestAt) > 90*time.Second && dd > 100 && time.Since(lastTry) > 60*time.Second && !fightingNow(s, v.Ent) { // (2.0.33) only far off (was 6 m: companions were "teleported" next to you)
				// moved out of sight behind you (the same person, no second copy), and they walk the rest
				x, y, z := spawnBehind(s, 18)
				if p.Veh {
					sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
				}
				placePed(v.Ent, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
				visitMu.Lock()
				v.By, v.parkSet, v.outOfCar, v.lastCmd = "foot", false, true, time.Time{}
				visitMu.Unlock()
				lastTry, best, bestAt = time.Now(), math.MaxFloat64, time.Now()
				docWrite("visit", v.Name+": stuck on the way; moved out of sight behind you to walk the rest")
				continue
			}
		}
		if v.Bring != "" && !v.brought {
			v.brought = true
			go func(ent, ask string) {
				if _, err := bringAlong(n, ent, ask, ""); err != nil { // (2.0.68) someone you know, or someone new
					publish("system", n.Name, "bring a friend: "+err.Error(), nil)
				}
			}(v.Ent, v.Bring)
		}
		tx, ty, tz := s.Player.X, s.Player.Y, s.Player.Z
		if v.Target != "player" {
			t, ok := s.ped(v.Target)
			if !ok {
				continue // (2.0.30) the person they're visiting is out of range for now: they wait for them
			}
			tx, ty, tz = t.X, t.Y, t.Z
		}
		d := math.Hypot(p.X-tx, p.Y-ty)
		// (2.0.59) where they drive to: where you were when the visit was set up. Got there (or close) and you've
		// moved on more than 250 m: where you are now becomes the destination
		if !v.destSet {
			v.DestX, v.DestY, v.DestZ, v.destSet = tx, ty, tz, true
		}
		if math.Hypot(p.X-v.DestX, p.Y-v.DestY) < 60 && math.Hypot(tx-v.DestX, ty-v.DestY) > 250 {
			v.DestX, v.DestY, v.DestZ = tx, ty, tz
			v.parkSet, v.outOfCar = false, false
			docWrite("visit", v.Name+": you've moved on; heading for where you are now")
		}
		dx, dy, dz := v.DestX, v.DestY, v.DestZ
		// the text, when they set off from further away
		// (2.0.2) a hostile visit: no texts, no friendly call; close enough, they get out and attack
		if v.Hostile {
			v.texted, v.called = true, true
			if d <= 30 && !v.attacked {
				if p.Veh {
					if !v.outOfCar {
						v.outOfCar = true
						sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
					}
					continue
				}
				v.attacked = true
				v.State = "arrived"
				act("attack", npcSnapshot(v.Key), "", "")
				trig := "(You came here to hurt " + v.TargetName + " and you've found them. One short, menacing line as you go for them" + visitReason(v) + ".)"
				ent := v.Ent
				requestSpeak(P2Urgent, "visit-hostile", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, "player", trig, 1, t) })
				emitEvent("npc_visit_arrived", map[string]any{"vn_id": n.VNID, "target": v.TargetName, "hostile": true}, v.Ent, v.Target, EmitOpts{Text: v.Name + " came after " + v.TargetName + " to hurt them", Importance: 4})
				addMemory(v.Key, "You went after "+v.TargetName+" to hurt them.")
				return
			}
		}
		if !v.texted && v.Target == "player" && d > 35 && hasContact(v.Key) {
			v.texted = true
			npcTexts(v.Key, visitText(n, p.Veh), "", "visit")
		}
		v.texted = true
		// (1.29) the player is driving (faster than 10 mph): the visitor drives after them and shouts out of the
		// window to get them to pull over; once the player slows down they pull up next to them and get out
		if v.Target == "player" && p.Veh && s.Player.Veh {
			if s.Player.Speed > 4.47 {
				v.State, v.chasing, v.slowSince = "chasing", true, time.Time{}
				if time.Since(v.lastCmd) > 6*time.Second {
					v.lastCmd = time.Now()
					sendCmd("ACT", "car_follow", v.Ent, noID, "")
				}
				if d < 45 && time.Since(v.lastShout) > 14*time.Second {
					v.lastShout = time.Now()
					trig := "(You're driving right behind " + v.TargetName + ", who's driving and hasn't noticed you" + visitFrom(v) + ". SHOUT out of your window to get their attention (by name if you know it) so they pull over: short, loud.)"
					if v.Hostile {
						trig = "(You're right behind " + v.TargetName + "'s car, coming for them. SHOUT a threat out of your window: short, loud.)"
					}
					ent := v.Ent
					requestSpeak(P1Directed, "visit-chase", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, "player", trig, 1, t) })
				}
				continue
			}
			if v.chasing {
				if v.slowSince.IsZero() {
					v.slowSince = time.Now()
				}
				if time.Since(v.slowSince) < 3*time.Second {
					continue
				}
				if d > 12 && time.Since(v.lastCmd) > 5*time.Second {
					v.lastCmd = time.Now()
					sendCmd("ACT", "drive_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", tx, ty, tz))
					continue
				}
				if d <= 12 {
					v.chasing = false
					v.outOfCar, v.lastCmd = true, time.Now()
					sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
				}
				continue
			}
		}
		// (1.29) by car: a parking spot at the curb near the player, driven to and stopped at; then they get out
		if p.Veh && !v.parkSet {
			v.parkSet = true
			if x, y, z, h, ok := roadNode(dx, dy, dz); ok && math.Hypot(x-dx, y-dy) < 45 {
				hr := h * math.Pi / 180
				v.parkX, v.parkY, v.parkZ = x+math.Cos(hr)*3, y+math.Sin(hr)*3, z // the right-hand curb
			} else {
				v.parkX, v.parkY, v.parkZ = dx, dy, dz
			}
		}
		atPark := v.parkSet && math.Hypot(p.X-v.parkX, p.Y-v.parkY) < 7
		switch {
		case v.Target == "player" && !v.Hostile && !v.companion && !p.Veh && d <= 100:
			// (2.0.32) on foot within 100 m of you: they're your companion from here (the companion package, the
			// map icon); the follow brings them the rest of the way. Everyone else of the same group meet joins too.
			v.companion = true
			sendCmd("ACT", companionCmd(), v.Ent, noID, "")
			setFollowing(v.Ent, true, true)
			publish("action", v.Name, v.Name+" is with you now (companion)", nil)
			go companionGroupOf(v.Key, v.Started)
			continue
		case d <= 6 && v.companion:
			v.State = "arrived"
			arrivalLine(v)
			emitEvent("npc_visit_arrived", map[string]any{"vn_id": n.VNID, "target": v.TargetName}, v.Ent, v.Target, EmitOpts{Text: v.Name + " came to see " + v.TargetName, Importance: 3})
			addMemory(v.Key, "You went to see "+v.TargetName)
			return
		case v.companion && !p.Veh:
			continue // following you: the follow task brings them over
		case d <= 4:
			v.State = "arrived"
			// (1.21) they say something about why they came (the texts), then stay with the player
			arrivalLine(v)
			if v.Target == "player" {
				ent := v.Ent
				go func() {
					time.Sleep(4 * time.Second)
					sendCmd("ACT", companionCmd(), ent, noID, "")
					setFollowing(ent, true, true)
					publish("action", v.Name, v.Name+" is with you now (following)", nil)
				}()
			} else {
				applyTalkPackage(v.Ent, v.Target)
			}
			emitEvent("npc_visit_arrived", map[string]any{"vn_id": n.VNID, "target": v.TargetName}, v.Ent, v.Target, EmitOpts{Text: v.Name + " came to see " + v.TargetName, Importance: 3})
			addMemory(v.Key, "You went to see "+v.TargetName)
			return
		case p.Veh && d > 30 && !atPark:
			v.State = "driving"
			if time.Since(v.lastCmd) > 8*time.Second {
				v.lastCmd = time.Now()
				sendCmd("ACT", "drive_car", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f,3", v.parkX, v.parkY, v.parkZ))
			}
		case p.Veh:
			if !v.outOfCar && time.Since(v.lastCmd) > 3*time.Second {
				v.outOfCar, v.lastCmd = true, time.Now()
				sendCmd("ACT", "leave_vehicle", v.Ent, noID, "")
			}
		default:
			v.State = "walking"
			if time.Since(v.lastCmd) > 5*time.Second {
				v.lastCmd = time.Now()
				pace := ""
				if v.Urgent {
					pace = ",run"
				}
				if dd := math.Hypot(p.X-dx, p.Y-dy); dd > travelWalkMax && d > 100 {
					travel(npcSnapshot(v.Key), dx, dy, dz, v.Urgent) // (1.20) far away on foot: their own car, to the destination
				} else if d > travelWalkMax {
					travel(npcSnapshot(v.Key), tx, ty, tz, v.Urgent)
				} else if v.Target == "player" {
					sendCmd("ACT", "approach", v.Ent, noID, strings.TrimPrefix(pace, ","))
				} else {
					sendCmd("ACT", "goto", v.Ent, noID, fmt.Sprintf("%.1f,%.1f,%.1f%s", tx, ty, tz, pace))
				}
			}
		}
		// within shouting range: call out to the target
		if !v.called && d <= 22 && !p.Veh {
			v.called = true
			trig := "(You've just arrived to see " + v.TargetName + " and you can see them from here. Call out to get their attention (by name if you know it)" + visitReason(v) + ".)"
			ent, tgt := v.Ent, v.Target
			requestSpeak(P1Directed, "visit-call", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, tgt, trig, 1, t) })
		}
	}
}

func visitFailText() string {
	return []string{"ugh can't make it after all, something came up. sorry", "change of plans, can't come by rn. my bad", "not gonna make it, sorry. another time?"}[rand.Intn(3)]
}

func visitText(n NPC, driving bool) string {
	lines := []string{"I'm close, be there in a minute", "almost there", "pulling up in a sec", "on my way, nearly there", "around the corner, don't go anywhere"}
	if !driving {
		lines = []string{"I'm close, be there in a minute", "almost there, walking over", "nearly there", "round the corner, don't go anywhere"}
	}
	return lines[rand.Intn(len(lines))]
}

func visitStatus() []map[string]any {
	visitMu.Lock()
	defer visitMu.Unlock()
	var out []map[string]any
	for _, v := range visits {
		if time.Since(v.Started) < 10*time.Minute {
			out = append(out, map[string]any{"name": v.Name, "target": v.TargetName, "state": v.State, "started": v.Started})
		}
	}
	return out
}

// visitReason: what brought them, for their lines: the phone conversation when they came because of texts.
func visitReason(v *Visit) string {
	if v.Target != "player" {
		return ""
	}
	th := phoneThreadText(v.Key, 8)
	if strings.TrimSpace(th) == "" {
		return ""
	}
	loc := ""
	if s := currentWorld(); s != nil {
		loc = locationAt(s.Player.X, s.Player.Y, s.Player.Interior, s.Player.Street, s.Player.Cross).Text()
	}
	return ". You came over to where " + v.TargetName + " is (" + firstNonEmpty(loc, "here") + "): THAT is the plan you two settled on; any other place mentioned earlier in the texts was replaced by it. The text conversation (newest last):\n" + th + "\nWhat you say follows from the newest messages (if they were hurt, in trouble, stranded: check on them first). Don't bring up going somewhere else unless the newest texts say so"
}

// arrivalLine: right there with them: the first thing they say in person.
func arrivalLine(v *Visit) {
	trig := "(You just walked up to " + v.TargetName + " in person" + visitFrom(v) + visitReason(v) + ". Say what you'd say right now.)"
	ent, tgt := v.Ent, v.Target
	requestSpeak(P1Directed, "visit-arrive", trig, 0, func(t *SpeechTurn) { npcRespondT(ent, tgt, trig, 1, t) })
}

// visitFrom (1.29): where they came from (their usual day at the hour they set off).
func visitFrom(v *Visit) string {
	if v.From == "" {
		return ""
	}
	return ", coming from " + v.From
}

// visitOf: their current (or last) visit.
func visitOf(key string) *Visit {
	visitMu.Lock()
	defer visitMu.Unlock()
	return visits[key]
}

// hostileToPlayer (2.0.2): someone who'd come after the player: an enemy, or someone who really dislikes them.
func hostileToPlayer(n NPC) bool {
	r := getRelation(n.Key, "player")
	return relationLevel(r) == "enemy" || r.Affinity <= -20
}

// uniqueCharacter (2.0.13): a story / cutscene / unique character (cs_jada_watts...) or a named game character:
// there's only one of them, so they're moved, never duplicated.
func uniqueCharacter(n NPC) bool {
	// (2.1.10) a game character id alone (PCHash) doesn't make them one of a kind: plenty of ordinary people the
	// game made (dancers, bank tellers) carry one. Only a known story character's does. Treating Wanda Washington
	// (a dancer) as unique moved any dancer of her model into her place instead of spawning her.
	return n.GameName != "" || (n.PCHash != "" && knownCharacter(parsePC(n.PCHash)) != "") || nonAmbientModel(n.ModelName)
}

// moveUniqueHere: finds the one copy of them in the loaded world and puts it out of view behind the player.
// done=false: they aren't around anywhere, so spawning them makes no duplicate.
func moveUniqueHere(n NPC, s *Snapshot, hostile bool) (string, string, bool, error) {
	var found Ped
	ok := false
	if n.ID != "" {
		if id, in := inWorld(s, n); in {
			found, ok = s.ped(id)
		}
	}
	if !ok {
		for _, p := range s.Peds {
			if p.Dead || !p.Human || p.Follower || p.Guard || p.Inpv {
				continue
			}
			if strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
				found, ok = p, true
				break
			}
		}
	}
	if !ok {
		return "", "", false, nil
	}
	if found.Prot || found.Conv && found.PC != 0 {
		return "", "", true, errors.New(n.Name + " is tied up in the story right now (a mission character): they can't come")
	}
	dist := 30.0
	if hostile {
		dist = 65
	}
	x, y, z := spawnBehind(s, dist)
	sendCmd("ACT", "clear", found.ID, noID, "")
	placePed(found.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	linkEntity(n.Key, found.ID)
	withNPC(n.Key, func(x *NPC) { x.Despawned = false })
	docWrite("visit", fmt.Sprintf("%s: moved from %.0f m away instead of spawned (there's only one of them)", n.Name, s.distToPlayer(found)))
	return found.ID, "moved in from elsewhere (not spawned: there's only one of them)", true, nil
}

// spawnPersonAt (2.0.13): spawns this person at a spot, unless they're a unique character who's already somewhere
// in the loaded world: then that one copy is moved there (no duplicate Jada Watts).
func spawnPersonAt(n NPC, x, y, z, h float64) (string, error) {
	if uniqueCharacter(n) {
		if s := currentWorld(); s != nil {
			for _, p := range s.Peds {
				if p.Dead || !p.Human || p.Follower || p.Guard || p.Inpv || p.Prot {
					continue
				}
				if (n.ID != "" && p.ID == n.ID) || strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) {
					sendCmd("ACT", "clear", p.ID, noID, "")
					placePed(p.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
					docWrite("visit", n.Name+": moved here instead of spawned (there's only one of them)")
					return p.ID, nil
				}
			}
		}
	}
	return spawnAt("SPAWN", n.ModelKey, x, y, z, h, outfitFor(n)) // (2.0.67) in their own outfit
}

func sameModel(a, b string) bool {
	return a == "" || b == "" || strings.EqualFold(strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0"))
}

// existingVisitor (2.0.34): this person's own entity, if the game still has it (anywhere): used as is.
func existingVisitor(n NPC, s *Snapshot) (string, string, bool) {
	if n.ID == "" {
		return "", "", false
	}
	e, ok := entityInfo(n.ID)
	if !ok || !e.Exists || !sameModel(e.MK, n.ModelKey) {
		return "", "", false
	}
	d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y)
	switch {
	case d <= 120 || (d <= 250 && (e.Veh || s.Player.Interior != 0)):
		return n.ID, "already around", true
	case e.Veh:
		sendCmd("ACT", "drive_car", n.ID, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
		return n.ID, fmt.Sprintf("drives over (%.0f m away)", d), true
	}
	// (2.0.34b) on foot far off, you outdoors: their car is brought to where THEY are, they get in and drive
	// over (no moving them anywhere). Inside a building, or no car: brought up out of sight behind you.
	if s.Player.Interior == 0 {
		if veh, _ := ownCarNearAt(n, Ped{ID: n.ID, X: e.X, Y: e.Y, Z: e.Z}, s); veh != "" {
			sendCmd("ACT", "take_car", n.ID, veh, "run")
			go driveOverWhenIn(n.Key, n.ID)
			return n.ID, fmt.Sprintf("gets in their car and drives over (%.0f m away)", d), true
		}
	}
	x, y, z := spawnBehind(s, 30)
	placePed(n.ID, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	return n.ID, "brought up out of sight (they were far off)", true
}

// driveOverWhenIn: once they're at the wheel, they drive to the player (the visit loop keeps it going).
func driveOverWhenIn(key, id string) {
	for t0 := time.Now(); time.Since(t0) < 90*time.Second; time.Sleep(2 * time.Second) {
		e, ok := entityInfo(id)
		if !ok || !e.Exists {
			return
		}
		if e.Veh {
			if s := currentWorld(); s != nil {
				sendCmd("ACT", "drive_car", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f,8,fast", s.Player.X, s.Player.Y, s.Player.Z))
			}
			return
		}
	}
}
