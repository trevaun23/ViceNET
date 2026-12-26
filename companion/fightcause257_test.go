package main

import (
	"testing"
	"time"
)

// (2.2.57) a combat flag isn't an attack; a fight with the player has a reason, or it isn't one
func TestFightCause257(t *testing.T) {
	s := snap()
	s.Player.X, s.Player.Y = 0, 0
	stale := Ped{ID: "p1", Human: true, Combat: true, Tgt: "player", X: 5, Mv: "still"}
	if attackingPlayer(s, stale) {
		t.Fatal("a combat flag on someone standing still isn't an attack")
	}
	coming := stale
	coming.Mv = "run"
	if !attackingPlayer(s, coming) {
		t.Fatal("in combat with the player and coming at them is")
	}
	swing := Ped{ID: "p2", Human: true, Mel: true, Tgt: "player", X: 2}
	if !attackingPlayer(s, swing) {
		t.Fatal("swinging at them is")
	}
	lastPlayerShot = time.Time{}
	if why, real := fightCause(s, Ped{ID: "p3", Human: true, X: 3}, false); real || why != "" {
		t.Fatalf("standing near isn't a reason: %q", why)
	}
	if why, real := fightCause(s, Ped{ID: "p3", Human: true, X: 3}, true); !real || why == "" {
		t.Fatal("a hit is")
	}
	s.Player.Aim, s.Player.Armed = "p4", true
	if _, real := fightCause(s, Ped{ID: "p4", Human: true, X: 3}, false); !real {
		t.Fatal("a gun on them is")
	}
	s.Player.Aim, s.Player.Armed = "", false
	if why, real := fightCause(s, Ped{ID: "p5", Human: true, X: 3, Rel: 5}, false); !real || why == "" {
		t.Fatal("the game's own hate (a gang on its ground) is")
	}
}
