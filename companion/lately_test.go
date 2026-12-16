package main

import (
	"testing"
	"time"
)

func TestMemoryJunk(t *testing.T) {
	for _, s := range []string{"Max 25 words. Holding that gun like he just did something.", "Under 25 words. Max 25 words ## Mood excited", "## Examples - \"That guy\""} {
		if !memoryJunk(s) {
			t.Errorf("not junk: %q", s)
		}
	}
	for _, s := range []string{"I remember the moment Jason walked into the store with the gun out.", "We hit the gas station on 5th — clean, three stars, and we got away."} {
		if memoryJunk(s) {
			t.Errorf("junk: %q", s)
		}
	}
}

func TestLatelyFor(t *testing.T) {
	memMu.Lock()
	old := memories["lately-test"]
	now := time.Now()
	memories["lately-test"] = []*Memory{
		{ID: 1, Content: "I remember robbing the liquor store with Jason.", Source: "segment", Importance: 0.85, Time: now.Add(-2 * time.Hour)},
		{ID: 2, Content: "I thought: he's quiet.", Source: "event", Importance: 0.35, Tags: []string{"thought"}, Time: now.Add(-time.Minute)},
		{ID: 3, Content: "Old news from two days ago.", Source: "segment", Importance: 0.9, Time: now.Add(-48 * time.Hour)},
		{ID: 4, Content: "We got away from the cops on the bridge.", Source: "segment", Importance: 0.8, Time: now.Add(-30 * time.Minute)},
	}
	memMu.Unlock()
	defer func() { memMu.Lock(); memories["lately-test"] = old; memMu.Unlock() }()
	got := latelyFor("lately-test", []Recalled{{ID: 4}}, 4)
	if len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("got %+v", got)
	}
	got = latelyFor("lately-test", nil, 4)
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 4 {
		t.Fatalf("order: %+v", got)
	}
}
