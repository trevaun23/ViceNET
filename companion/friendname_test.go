package main

import "testing"

func TestFriendFirstName(t *testing.T) {
	for in, want := range map[string]string{"Jen": "Jen", "jen ortiz": "Jen", "my friend Jen": "Jen", "\"Marisol\"": "Marisol", "": "", "my girl": "", "D'Andre Lewis": "D'Andre", "DeShawn": "DeShawn", "JEN": "Jen"} {
		if got := friendFirstName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
