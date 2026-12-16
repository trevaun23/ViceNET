package main

import (
	"strings"
	"testing"
	"time"
)

func TestSplitWhisper(t *testing.T) {
	for in, want := range map[string]string{"*whisper* get down": "get down", "/w over here": "over here", "(whispers) psst": "psst"} {
		got, w := splitWhisper(in)
		if !w || got != want {
			t.Errorf("%q -> %q %v", in, got, w)
		}
	}
	if _, w := splitWhisper("hello there"); w {
		t.Fatal("not a whisper")
	}
}

func TestSpeechTurnsMergeAndRank(t *testing.T) {
	turnMu.Lock()
	turnQ, recentLines = nil, nil
	turnMu.Unlock()
	noop := func(*SpeechTurn) {}
	requestSpeak(P3Reaction, "", "a glass broke", 0, noop)
	requestSpeak(P2Urgent, "trigger:x", "first firing", 0, noop)
	requestSpeak(P2Urgent, "trigger:x", "second firing", 0, noop)
	requestSpeak(P3Reaction, "", "a car alarm", 0, noop)
	r := nextTurn()
	if r == nil || r.prio != P2Urgent || r.merged != 2 || len(r.also) != 1 {
		t.Fatalf("urgent first, merged: %+v", r)
	}
	r = nextTurn()
	if r == nil || r.prio != P3Reaction || r.text != "a car alarm" || r.merged != 2 || r.also[0] != "a glass broke" {
		t.Fatalf("reactions: one reply to the newest: %+v", r)
	}
	if nextTurn() != nil {
		t.Fatal("queue empty")
	}
	// expiry
	turnMu.Lock()
	turnQ = []*speakReq{{prio: P4Continuation, at: time.Now().Add(-time.Minute), ttl: 6 * time.Second, run: noop}}
	turnMu.Unlock()
	if nextTurn() != nil {
		t.Fatal("expired requests are dropped")
	}
	if v := (&SpeechTurn{Mode: "urgent", Merged: 2, AlsoEvents: []string{"x"}}).vars(); v["merged_count"] != 2 {
		t.Fatal(v)
	}
}

func TestMergedEventsPrompt(t *testing.T) {
	out := renderPrompt("submodules/merged_events", map[string]any{"SpeechTurn": map[string]any{"merged_count": 2, "also_events": []any{"A car alarm went off"}}})
	if !strings.Contains(out, "A car alarm went off") {
		t.Fatal(out)
	}
}

func TestGameLineFor(t *testing.T) {
	updateConfig(func(c *Config) { c.GameLines = "short" })
	defer updateConfig(func(c *Config) { c.GameLines = "off" })
	for in, want := range map[string]string{"Yo, what's up.": "GENERIC_HI", "Thanks, man.": "GENERIC_THANKS", "Nah.": "GENERIC_NO",
		"Get the fuck outta my face, asshole.": "GENERIC_INSULT_HIGH", "I been workin' this counter nine hours, you want somethin' or not?": ""} {
		if got := gameLineFor(in, ""); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestVersionLess(t *testing.T) {
	if !versionLess("1.9.0", "1.10.0") || versionLess("1.10.0", "1.9.0") || !versionLess("", "1.0.0") || versionLess("1.10.0", "1.10.0") {
		t.Fatal("versionLess")
	}
}
