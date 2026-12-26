package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Spawning (1.19): ViceNet.asi now creates peds and vehicles itself (ViceHook's spawner, run on VISE's tick), or
// through ViceHook's own spawnPed/spawnVehicle when ViceHook.dll is loaded too (opt-in: Settings, "Load ViceHook
// next to VISE", with ViceHook.dll in plugins\ViceNet\vicehook\).

type spawnReply struct {
	OK  bool   `json:"ok"`
	ID  string `json:"id"`
	Why string `json:"why"`
}

func spawnPedAt(mk string, x, y, z, h float64) (string, error) {
	return spawnAt("SPAWN", mk, x, y, z, h)
}

func spawnVehAt(mk string, x, y, z, h float64) (string, error) {
	return spawnAt("SPAWNVEH", mk, x, y, z, h)
}

func spawnAt(cmd, mk string, x, y, z, h float64, extra ...string) (string, error) {
	if mk == "" {
		return "", errors.New("no model key")
	}
	req, ch := newReq()
	args := []string{cmd, req, mk, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z), fmt.Sprintf("%.3f", h)}
	if len(extra) > 0 && extra[0] != "" {
		args = append(args, extra[0]) // (2.0.67) a ped's outfit key
	}
	sendCmd(args...)
	b, err := awaitReply(req, ch, 12*time.Second)
	if err != nil {
		return "", err
	}
	var r spawnReply
	_ = json.Unmarshal(b, &r)
	if !r.OK || r.ID == "" {
		if r.Why == "" {
			r.Why = "unknown"
		}
		return "", errors.New(r.Why)
	}
	docWrite("spawn", fmt.Sprintf("%s %s at %.0f,%.0f -> %s", cmd, mk, x, y, r.ID))
	return r.ID, nil
}

var (
	roadNodeMu     sync.Mutex
	roadNodeMisses int  // (2.0.6) consecutive empty/failed replies
	roadNodeDead   bool // the native faulted/doesn't exist this session: stop waiting on it
	roadNodeDeadAt time.Time
)

// roadNode: the closest road node to (x,y,z) and its heading. Once this has failed enough times in a row
// (the native isn't available on this build, or faulted and got switched off - see vicenet.cpp's nativeOk),
// it stops trying so car visits don't eat a 3s timeout per attempt; roadNodeOK reports that state.
func roadNode(x, y, z float64) (float64, float64, float64, float64, bool) {
	roadNodeMu.Lock()
	if roadNodeDead && time.Since(roadNodeDeadAt) > time.Minute {
		roadNodeDead, roadNodeMisses = false, 3 // (2.0.34b) tried again a minute later (3 more misses: off again)
	}
	dead := roadNodeDead
	roadNodeMu.Unlock()
	if dead {
		return 0, 0, 0, 0, false
	}
	// (2.0.40) the game paused (you texting them, the menu) runs no scripts, so nothing answers: that's what
	// switched the lookup off for whole sessions since 2.0.34 (a text sent -> spawn asked while paused -> six
	// timeouts). Wait for the game to run again; a timeout while it's paused doesn't count against it.
	for t0 := time.Now(); !gameActive() && time.Since(t0) < 30*time.Second; {
		time.Sleep(300 * time.Millisecond)
	}
	req, ch := newReq()
	sendCmd("NODE", req, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		if gameActive() {
			roadNodeMiss()
		}
		return 0, 0, 0, 0, false
	}
	var r struct {
		OK         bool `json:"ok"`
		X, Y, Z, H float64
	}
	_ = json.Unmarshal(b, &r)
	if !r.OK {
		// no road node there is an answer, not a failure (2.0.34's search round someone asked 8 spots)
	} else {
		roadNodeMu.Lock()
		roadNodeMisses = 0
		roadNodeMu.Unlock()
	}
	return r.X, r.Y, r.Z, r.H, r.OK
}

func roadNodeMiss() {
	roadNodeMu.Lock()
	roadNodeMisses++
	dead := roadNodeMisses >= 6
	if dead && !roadNodeDead {
		roadNodeDead, roadNodeDeadAt = true, time.Now()
		docWrite("spawn", "road-node lookup isn't answering (native unavailable or switched off this session); car visits now skip straight to a direct-line spawn")
	}
	roadNodeMu.Unlock()
}

// spawnBehind: a point d metres behind the camera's view of the player (out of sight).
func spawnBehind(s *Snapshot, d float64) (float64, float64, float64) {
	// (2.1.50) in a vehicle: behind the vehicle (its heading), never by the camera, which you can swing round
	// while driving: people were set down on the road in front of your car and you ran them over
	if s.Player.Veh {
		h := s.Player.H * math.Pi / 180
		return s.Player.X + math.Sin(h)*d, s.Player.Y - math.Cos(h)*d, s.Player.Z
	}
	// (1.28) behind the camera itself (it turns on its own), else behind the player's back
	if cx, cy := s.Cam.X-s.Player.X, s.Cam.Y-s.Player.Y; s.Cam.X != 0 && math.Hypot(cx, cy) > 0.5 {
		l := math.Hypot(cx, cy)
		return s.Player.X + cx/l*d, s.Player.Y + cy/l*d, s.Player.Z
	}
	h := s.Player.H * math.Pi / 180
	return s.Player.X + math.Sin(h)*d, s.Player.Y - math.Cos(h)*d, s.Player.Z
}

// aheadOfDriver (2.1.50): a spot on the road in front of you while you drive (within 300 m and 75 degrees of
// where the vehicle is heading). Nobody and no car is set down there: you'd drive straight into them.
func aheadOfDriver(s *Snapshot, x, y float64) bool {
	if s == nil || !s.Player.Veh || s.Player.Speed < 3 {
		return false
	}
	dx, dy := x-s.Player.X, y-s.Player.Y
	l := math.Hypot(dx, dy)
	if l < 0.5 || l > 300 {
		return false
	}
	h := s.Player.H * math.Pi / 180
	return (dx*-math.Sin(h)+dy*math.Cos(h))/l > 0.26
}

// spawnBehindTurn (1.31): like spawnBehind, turned by deg around the player.
func spawnBehindTurn(s *Snapshot, d, deg float64) (float64, float64, float64) {
	x, y, z := spawnBehind(s, d)
	if deg == 0 {
		return x, y, z
	}
	a := deg * math.Pi / 180
	dx, dy := x-s.Player.X, y-s.Player.Y
	return s.Player.X + dx*math.Cos(a) - dy*math.Sin(a), s.Player.Y + dx*math.Sin(a) + dy*math.Cos(a), z
}

// spawnVisitorInCar: their own car on the road out of sight, them at the wheel.
func spawnVisitorInCar(n NPC, s *Snapshot) (string, string, error) {
	return spawnVisitorInCarD(n, s, false)
}

// spawnVisitorInCarD (2.0.2): far = a hostile visit (starts further off, 150-260 m). When the player is off-road
// (no road within 45 m), the car is put by the nearest road and they walk the rest from closer by.
func spawnVisitorInCarD(n NPC, s *Snapshot, far bool) (string, string, error) {
	return spawnInCarMin(n, s, far, 0)
}

// spawnInCarMin (2.0.49): the same, never closer than minD to the player (0 = as before).
func spawnInCarMin(n NPC, s *Snapshot, far bool, minD float64) (string, string, error) {
	ensureCarAny(n.Key)
	n = npcSnapshot(n.Key)
	if n.Car == nil || carMK(n.Car) == "" {
		return "", "", errors.New("no car on record")
	}
	mk := carMK(n.Car)
	carName := firstNonEmpty(n.Car.Name, "car")
	// (2.0.31) their car from earlier this session, still out there and empty (a spawn whose driver failed,
	// the car they parked): they get back in it instead of a second copy being spawned
	if old := ownCarEnt(n); old != "" {
		if e, ok := entityInfo(old); ok && e.Exists && e.Drv == "" && (e.MK == "" || strings.EqualFold(strings.TrimLeft(e.MK, "0"), strings.TrimLeft(mk, "0"))) {
			if d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y); d >= math.Max(35, minD) && d <= 320 {
				if ped, err := spawnPersonAt(n, e.X+2, e.Y+2, e.Z+0.5, 0); err == nil && waitSeen(ped, 3*time.Second) {
					sendCmd("INTOVEH", ped, old, "-1")
					return ped, "drives up in their own " + carName, nil
				} else if err == nil {
					sendCmd("ACT", "release", ped, noID, "")
				}
			}
		}
	}
	// the car and the driver are spawned at the same time (each spawn can take seconds: one after the other
	// doubled the wait); a car whose driver didn't come is kept as theirs for the next try, never spawned twice
	pair := func(x, y, z, h, px, py, pz float64) (string, string, error) {
		type res struct {
			id  string
			err error
		}
		vc, pc := make(chan res, 1), make(chan res, 1)
		go func() { id, err := spawnVehAt(mk, x, y, z, h); vc <- res{id, err} }()
		go func() { id, err := spawnPersonAt(n, px, py, pz, h); pc <- res{id, err} }()
		vr, pr := <-vc, <-pc
		if vr.err != nil {
			if pr.err == nil {
				sendCmd("ACT", "release", pr.id, noID, "")
			}
			return "", "", vr.err
		}
		noteOwnCar(n.Key, vr.id)
		go fitOwnCar(n, vr.id) // (2.0.20); (2.0.67) looks.go
		if pr.err != nil {
			return vr.id, "", pr.err
		}
		return vr.id, pr.id, nil
	}
	// (2.0.21) an ordinary car in the traffic, out of sight, makes room: their own car takes its exact spot,
	// heading and speed, so it comes out of the real traffic flow instead of appearing on an empty road
	if C().TakeoverCars {
		mn, mx := 70.0, 200.0
		if far {
			mn, mx = 140, 280
		}
		mn = math.Max(mn, minD)
		if tc, ok := takeTrafficCar(mn, mx); ok && !aheadOfDriver(s, tc.X, tc.Y) {
			if veh, ped, err := pair(tc.X, tc.Y, tc.Z+0.3, tc.H, tc.X+2, tc.Y+2, tc.Z+0.5); err == nil {
				if waitSeen(ped, 3*time.Second) {
					sendCmd("INTOVEH", ped, veh, "-1")
					if tc.Sp > 2 {
						sp := tc.Sp
						go func() { time.Sleep(400 * time.Millisecond); sendCmd("FWDSPEED", veh, fmt.Sprintf("%.1f", sp)) }()
					}
					docWrite("spawn", fmt.Sprintf("%s took the place of a traffic car %.0f m away", n.Name, math.Hypot(tc.X-s.Player.X, tc.Y-s.Player.Y)))
					return ped, "drives up in their own " + carName + " out of the traffic", nil
				}
				sendCmd("ACT", "release", ped, noID, "")
			}
		}
	}
	var x, y, z, h float64
	ok := false
	dists := []float64{110, 80, 140, 60, 180}
	if far {
		dists = []float64{180, 150, 220, 260}
	}
	if minD > 0 {
		dists = []float64{minD + 20, minD + 50, minD + 90}
	}
	for _, d := range dists {
		for _, turn := range []float64{0, 40, -40} {
			bx, by, bz := spawnBehindTurn(s, d, turn)
			if rx, ry, rz, rh, good := roadNode(bx, by, bz); good && !aheadOfDriver(s, rx, ry) && math.Hypot(rx-s.Player.X, ry-s.Player.Y) >= math.Max(50, minD) && math.Hypot(rx-s.Player.X, ry-s.Player.Y) <= 260 {
				x, y, z, h, ok = rx, ry, rz, rh, true
				break
			}
		}
		if ok {
			break
		}
	}
	if !ok {
		// (2.0.34b) a car always: no road node answered, so a spot cars have driven on this session, out of
		// sight (50-260 m off); none of those either: behind you at 110 m, as before 2.0.34
		if rx, ry, rz, rh, good := trailSpot(s.Player.X, s.Player.Y, math.Max(50, minD), 260, math.Max(120, minD+20), math.NaN(), 0, 0); good && !aheadOfDriver(s, rx, ry) {
			x, y, z, h, ok = rx, ry, rz, rh, true
			docWrite("spawn", n.Name+": no road node answered; car starts on a road you've driven")
		} else {
			bx, by, bz := spawnBehind(s, math.Max(110, minD+10))
			x, y, z, h, ok = bx, by, bz, s.Player.H, true
			docWrite("spawn", n.Name+": no road node answered and no driven road known; car starts behind you")
		}
	}
	veh, ped, err := pair(x, y, z+0.5, h, x+2, y+2, z+0.5)
	if err != nil {
		return "", "", err
	}
	if !waitSeen(ped, 3*time.Second) {
		if e, ok := entityInfo(ped); !ok || !e.Exists { // (2.1.10) far off but there: kept, not a second copy
			sendCmd("ACT", "release", ped, noID, "") // left to the game to clean up; the car stays theirs
			return "", "", errors.New("the spawned driver didn't show up in the game")
		}
	}
	seatDriver(n.Name, ped, veh)
	return ped, "drives up in their own " + carName, nil
}

// seatDriver (2.0.37): puts a just-spawned driver at the wheel and checks it took (a pause or a busy frame
// dropped it once, and the "driver" was left standing beside the car, walking to you from 200 m away).
func seatDriver(name, ped, veh string) {
	for try := 0; try < 4; try++ {
		sendCmd("INTOVEH", ped, veh, "-1")
		for t0 := time.Now(); time.Since(t0) < 1500*time.Millisecond; time.Sleep(250 * time.Millisecond) {
			if e, ok := entityInfo(ped); ok && e.Veh {
				return
			}
		}
		for !gameActive() { // paused (the phone, the menu): the game runs no scripts, so wait
			time.Sleep(500 * time.Millisecond)
		}
	}
	docWrite("spawn", name+": couldn't be seated in their car after 4 tries; they'll walk to it and get in")
}

// waitSeen: the ped is in ViceNet.asi's snapshot within d.
func waitSeen(ped string, d time.Duration) bool {
	for t0 := time.Now(); time.Since(t0) < d; time.Sleep(250 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if _, ok := w.ped(ped); ok {
				return true
			}
		}
	}
	return false
}

// ViceHook next to VISE (opt-in): ViceHook.dll in plugins\ViceNet\vicehook\ is loaded by ViceNet.asi.
func viceHookPath() string { return filepath.Join(baseDir, "vicehook", "ViceHook.dll") }

func maybeLoadViceHook() {
	if !C().LoadViceHook {
		return
	}
	p := viceHookPath()
	if _, err := os.Stat(p); err != nil {
		logf("ViceHook: %s not found (put ViceHook.dll there to use it)", p)
		return
	}
	sendCmd("LOADVH", p)
}

// inWorld (1.27): this person is already in the game nearby: their entity, any entity linked to their record, or
// a ped with their first name and their look within 200 m. Nobody is spawned twice.
func inWorld(s *Snapshot, n NPC) (string, bool) {
	if s == nil {
		return "", false
	}
	if n.ID != "" {
		if p, ok := s.ped(n.ID); ok && !p.Dead {
			return p.ID, true
		}
	}
	first := strings.ToLower(strings.Fields(firstNonEmpty(n.First, n.Name) + " x")[0])
	for _, p := range s.Peds {
		if p.Dead || !p.Human {
			continue
		}
		o := npcSnapshot(p.ID)
		if o.Key != "" && o.Key == n.Key {
			return p.ID, true
		}
		if len(first) > 1 && o.Key != "" && strings.ToLower(strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0]) == first &&
			n.ModelKey != "" && strings.EqualFold(strings.TrimLeft(p.MK, "0"), strings.TrimLeft(n.ModelKey, "0")) && s.distToPlayer(p) < 200 {
			return p.ID, true
		}
	}
	return "", false
}

// interiorAt (1.28): whether the game has a walk-in interior at that spot (-1: couldn't tell).
func interiorAt(x, y, z float64) int {
	req, ch := newReq()
	sendCmd("INTERIOR", req, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return -1
	}
	var r struct {
		ID int `json:"id"`
	}
	if json.Unmarshal(b, &r) != nil {
		return -1
	}
	return r.ID
}

// roadSide (2.2.48): the game's own point at the side of the road nearest (x,y,z) (GET_POSITION_BY_SIDE_OF_ROAD):
// the kerb on any width of road. ok=false: no answer (old ViceNet.asi, the game paused, nothing there).
var roadSideOff atomic.Bool

func roadSide(x, y, z float64) (float64, float64, float64, bool) {
	if roadSideOff.Load() || !gameActive() {
		return 0, 0, 0, false
	}
	req, ch := newReq()
	sendCmd("ROADSIDE", req, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	b, err := awaitReply(req, ch, 2*time.Second)
	if err != nil {
		roadSideOff.Store(true) // an asi without ROADSIDE never answers: not asked again this run
		docWrite("spawn", "the game's roadside lookup didn't answer: cars are parked by the road's nodes only")
		return 0, 0, 0, false
	}
	var r struct {
		OK      bool `json:"ok"`
		X, Y, Z float64
	}
	_ = json.Unmarshal(b, &r)
	return r.X, r.Y, r.Z, r.OK
}
