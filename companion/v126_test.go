package main

import (
	"strings"
	"testing"
)

func TestPlainThought(t *testing.T) {
	got := plainThought("I'm literally bleeding, babe, and coño my outfit is trashed.")
	for _, w := range []string{"literally", "babe", "coño"} {
		if strings.Contains(strings.ToLower(got), w) {
			t.Fatal(got)
		}
	}
	if !strings.Contains(got, "bleeding") || !strings.Contains(got, "outfit is trashed") {
		t.Fatal(got)
	}
}

func TestSocialMediaTrait(t *testing.T) {
	if _, ok := traitDef("social_media_obsessed"); !ok {
		t.Fatal("missing social media trait")
	}
	neg := 0
	for i := 0; i < 40; i++ {
		v := seededTraits(NPC{Key: "k" + string(rune('a'+i)), Name: "N", Age: 40})["social_media_obsessed"]
		if v <= 0 {
			neg++
		}
	}
	if neg < 35 {
		t.Fatalf("most people should be neutral or negative on social media: %d/40", neg)
	}
	// people with traits from before keep theirs and get the new one filled in
	if v := traitsOf(NPC{Key: "x", TraitVals: map[string]int{"friendly": 50}}); v["friendly"] != 50 || len(v) != len(traitDefs) {
		t.Fatal(v["friendly"], len(v))
	}
}

func TestBusyActs(t *testing.T) {
	for _, a := range []string{"goto", "take_car", "sit", "drive_to"} {
		if _, ok := busyActs[a]; !ok {
			t.Fatal(a)
		}
	}
	for _, a := range []string{"follow", "enter_vehicle", "face", "attack"} {
		if _, ok := busyActs[a]; ok {
			t.Fatal("following itself isn't being taken over:", a)
		}
	}
}
