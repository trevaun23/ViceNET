package main

import "testing"

// (2.2.54) a name they don't know, called out, is left out (not "My bad, that woman.")
func TestVocativeOut254(t *testing.T) {
	cases := map[string]string{
		"My bad, Flor. Didn't see you.": "My bad. Didn't see you.",
		"Flor, chill out.":              "Chill out.",
		"Hey Flor, you good?":           "Hey, you good?",
		"Thanks, Flor":                  "Thanks",
	}
	for in, want := range cases {
		got, ok := vocativeOut(in, "Flor")
		if !ok || got != want {
			t.Fatalf("%q -> %q (want %q)", in, got, want)
		}
	}
	if _, ok := vocativeOut("Flor is cool.", "Flor"); ok {
		t.Fatal("not a vocative")
	}
	if !nameInFold("im here with flor and debbie", "Flor") || nameIn("im here with flor", "Flor") {
		t.Fatal("case")
	}
}
