package main

import "testing"

func TestRPLines(t *testing.T) {
	got := rpLines([]string{"Hey *checks the", "phone again* yeah", "fine"})
	want := []string{"Hey *checks the*", "*phone again* yeah", "fine"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %q want %q", i, got[i], want[i])
		}
	}
}
