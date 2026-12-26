package main

import (
	"strings"
	"testing"
)

func TestPlayerAttackers(t *testing.T) {
	foe := Ped{ID: strings.Repeat("a", 32), Human: true, HP: 200, X: 10, Combat: true, Tgt: "player", Mel: true}
	stale := Ped{ID: strings.Repeat("e", 32), Human: true, HP: 200, X: 12, Combat: true, Tgt: "player", Mv: "still"} // (2.2.57) a flag the game left on
	calm := Ped{ID: strings.Repeat("b", 32), Human: true, HP: 200, X: 5}
	mate := Ped{ID: strings.Repeat("c", 32), Human: true, HP: 200, X: 3, Follower: true}
	onMate := Ped{ID: strings.Repeat("d", 32), Human: true, HP: 200, X: 20, Combat: true, Tgt: mate.ID, Mv: "run"}
	s := snap(foe, calm, mate, onMate, stale)
	got := playerAttackers(s)
	if len(got) != 2 {
		t.Fatalf("%d attackers", len(got))
	}
	threatTick(s, true, true) // nobody ViceNet knows here: nothing happens, nothing breaks
}
