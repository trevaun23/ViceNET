package main

import "testing"

func TestStripSpokenNumber(t *testing.T) {
	n := NPC{Name: "X"}
	if got := stripSpokenNumber(n, "call me at 305-555-0142 later", ""); got != "call me at later" {
		t.Fatalf("got %q", got)
	}
	if got := stripSpokenNumber(n, "it's 305-555-0142", "GiveContactToPlayer"); got != "it's 305-555-0142" {
		t.Fatalf("kept with action: %q", got)
	}
	noteAttackedPlayer("abc")
	if !attackedPlayerRecently("abc") {
		t.Fatal("attack not noted")
	}
}
