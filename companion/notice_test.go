package main

import "testing"

func TestSameAsRecentNotice(t *testing.T) {
	recentNotes = nil
	if sameAsRecentNotice("Camila Tucker is attacking you") {
		t.Fatal("first is shown")
	}
	if !sameAsRecentNotice("Camila Tucker is attacking you.") {
		t.Fatal("same words, other title/punctuation: dropped")
	}
	if sameAsRecentNotice("Kim Pena is dead") {
		t.Fatal("something else is shown")
	}
	if sameAsRecentNotice("Megan Tucker is no longer with you") {
		t.Fatal("something else is shown")
	}
}
