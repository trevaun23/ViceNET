package main

import (
	"testing"
	"time"
)

// (2.2.52) health going down with nobody near and nothing the game shows isn't someone hitting them.
func TestHurtNeedsCause(t *testing.T) {
	lastAnyShot = time.Time{}
	p := Ped{ID: "gang1", Human: true, HP: 150, X: 0}
	s := &Snapshot{Peds: []Ped{p, {ID: "far", Human: true, Mel: true, X: 30}}}
	s.Player.X = 40
	if hurtHasCause(s, p) {
		t.Fatal("nobody near, nothing shown: no cause")
	}
	s.Peds[1].X = 2
	if !hurtHasCause(s, p) {
		t.Fatal("someone fighting right beside them is a cause")
	}
	s.Peds[1].X = 30
	p.Dmg = true
	if !hurtHasCause(s, p) {
		t.Fatal("the game says you damaged them")
	}
	p.Dmg = false
	lastAnyShot = time.Now()
	if !hurtHasCause(s, p) {
		t.Fatal("a shot just now")
	}
	lastAnyShot = time.Time{}
	notePedsSeen(s)
	if !justArrived("gang1") {
		t.Fatal("just came into range")
	}
	pedSeenMu.Lock()
	pedSeenAt["gang1"] = time.Now().Add(-time.Minute)
	pedSeenMu.Unlock()
	if justArrived("gang1") {
		t.Fatal("in range a minute")
	}
}
