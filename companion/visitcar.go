package main

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// (2.0.59) VisitPlayer by car, the way a companion leaving you goes: the visitor is spawned on foot a few hundred
// metres away (out of sight, at the side of a road), their own car is brought to the road next to them, they walk
// over and get in, and they drive to where you were when the visit was set up (Visit.Dest). A moving map icon
// shows them on the way. If you've moved on by the time they get there, they head for where you are then.

// spawnVisitorOnFootFar: the visitor on foot at the roadside, 260-400 m from the player. The car comes after
// (runVisit: travel -> their own car next to them -> take_car -> drive).
func spawnVisitorOnFootFar(n NPC, s *Snapshot, far bool) (string, string, error) {
	ensureCarAny(n.Key)
	n = npcSnapshot(n.Key)
	if n.Car == nil || carMK(n.Car) == "" {
		return "", "", errors.New("no car on record")
	}
	if n.ModelKey == "" || len(n.ModelKey) == 0 {
		return "", "", errors.New("no ped model recorded")
	}
	dists := []float64{300, 270, 340, 380}
	if far {
		dists = []float64{360, 320, 400}
	}
	var x, y, z, h float64
	ok := false
	for _, d := range dists {
		for _, turn := range []float64{0, 40, -40, 80, -80} {
			bx, by, bz := spawnBehindTurn(s, d, turn)
			if rx, ry, rz, rh, good := roadNode(bx, by, bz); good {
				if dd := math.Hypot(rx-s.Player.X, ry-s.Player.Y); dd >= 260 && dd <= 420 {
					hr := rh * math.Pi / 180
					x, y, z, h, ok = rx+math.Cos(hr)*3.5, ry+math.Sin(hr)*3.5, rz, rh, true // the curb, not the lane
					break
				}
			}
		}
		if ok {
			break
		}
	}
	if !ok {
		if rx, ry, rz, rh, good := trailSpot(s.Player.X, s.Player.Y, 260, 420, 320, math.NaN(), 0, 0); good {
			x, y, z, h, ok = rx, ry, rz, rh, true
		}
	}
	if !ok {
		return "", "", errors.New("no road 260-420 m away found")
	}
	ped, err := spawnPersonAt(n, x, y, z+0.5, h)
	if err != nil {
		return "", "", err
	}
	if !waitSeen(ped, 3*time.Second) {
		// (2.1.10) 300 m off they're often outside the game's ped list ViceNet gets, yet there: asked directly
		// before giving up (releasing a visitor who did exist left a second copy of them walking around)
		if e, ok := entityInfo(ped); !ok || !e.Exists {
			sendCmd("ACT", "release", ped, noID, "")
			return "", "", errors.New("the spawned visitor didn't show up in the game")
		}
	}
	return ped, fmt.Sprintf("on foot %.0f m away, getting their %s", math.Hypot(x-s.Player.X, y-s.Player.Y), firstNonEmpty(n.Car.Name, "car")), nil
}

// visitor map icons: up to 4 at once (VBLIP slots)
var (
	vblipMu   sync.Mutex
	vblipSlot = map[string]int{}    // visit key -> slot
	vblipSent = map[string]string{} // visit key -> "ent|name" last sent
)

// visitBlip: the visitor's moving icon, while they're on the way (not once they're your companion).
func visitBlip(v *Visit, on bool) {
	vblipMu.Lock()
	defer vblipMu.Unlock()
	slot, has := vblipSlot[v.Key]
	if !on || v.Ent == "" || v.Hostile {
		if has {
			sendCmd("VBLIP", fmt.Sprint(slot), "off")
			delete(vblipSlot, v.Key)
			delete(vblipSent, v.Key)
		}
		return
	}
	if !has {
		used := map[int]bool{}
		for _, sl := range vblipSlot {
			used[sl] = true
		}
		slot = -1
		for i := 0; i < 4; i++ {
			if !used[i] {
				slot = i
				break
			}
		}
		if slot < 0 {
			return
		}
		vblipSlot[v.Key] = slot
	}
	sig := v.Ent + "|" + v.Name
	if vblipSent[v.Key] == sig {
		return
	}
	vblipSent[v.Key] = sig
	sendCmd("VBLIP", fmt.Sprint(slot), v.Ent, v.Name)
}
