package main

import "testing"

func TestErrorMute(t *testing.T) {
	a := "ViceNet AI error: openrouter: Post \"https://openrouter.ai/api\": dial tcp: lookup openrouter.ai: no such host"
	b := "ViceNet speech-to-text: dial tcp 1.2.3.4:443: i/o timeout"
	if errorRepeat(a) {
		t.Fatal("first shows")
	}
	if !errorRepeat(a) || !errorRepeat(b) {
		t.Fatal("network errors muted")
	}
	if errorRepeat("Carmen is with you (companion)") || errorRepeat("Carmen is with you (companion)") {
		t.Fatal("not an error: never muted")
	}
	c1, c2 := "ViceNet AI error: 503 from model x/y", "ViceNet AI error: 502 from model z/w"
	if errorRepeat(c1) || !errorRepeat(c2) {
		t.Fatal("same error, other numbers")
	}
}
