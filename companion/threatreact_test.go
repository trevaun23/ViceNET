package main

import (
	"strings"
	"testing"
)

func TestPlayerAttackers(t *testing.T) {
	foe := Ped{ID: strings.Repeat("a", 32), Human: true, HP: 200, X: 10, Combat: true, Tgt: "player"}
	calm := Ped{ID: strings.Repeat("b", 32), Human: true, HP: 200, X: 5}
	mate := Ped{ID: strings.Repeat("c", 32), Human: true, HP: 200, X: 3, Follower: true}
	onMate := Ped{ID: strings.Repeat("d", 32), Human: true, HP: 200, X: 20, Combat: true, Tgt: mate.ID}
	s := snap(foe, calm, mate, onMate)
	got := playerAttackers(s)
	if len(got) != 2 {
		t.Fatalf("%d attackers", len(got))
	}
	threatTick(s, true, true) // nobody ViceNet knows here: nothing happens, nothing breaks
}
