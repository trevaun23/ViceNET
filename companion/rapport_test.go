package main

import (
	"testing"
	"time"
)

func TestSplitVibe(t *testing.T) {
	r, v, ok := splitVibe("Hey, nice ride.\nTONE: amused\nVIBE: +2")
	if !ok || v != 2 || r != "Hey, nice ride.\nTONE: amused" {
		t.Fatalf("got %q %d %v", r, v, ok)
	}
	if _, v, ok := splitVibe("Back off.\nVIBE: -3"); !ok || v != -3 {
		t.Fatalf("negative: %d %v", v, ok)
	}
	if r, _, ok := splitVibe("No vibe here."); ok || r != "No vibe here." {
		t.Fatal("no vibe line should be untouched")
	}
}

// (2.0.10) text stamps: minutes, hours (within 12), Today, weekday (within 7 days), full date.
func TestMsgStamp(t *testing.T) {
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC) // a Thursday, 8 PM
	at := func(d time.Duration) PhoneMsg { return PhoneMsg{GameAt: now.Add(-d)} }
	cases := map[string]PhoneMsg{
		"just now":              at(20 * time.Second),
		"12 min ago":            at(12 * time.Minute),
		"3 hours ago":           at(3 * time.Hour),
		"Today, 7:30 AM":        at(12*time.Hour + 30*time.Minute),
		"Tuesday, 8:00 PM":      at(48 * time.Hour),
		"Nov 30, 2026, 8:00 PM": at(10 * 24 * time.Hour),
	}
	for want, m := range cases {
		if got := msgStamp(m, now); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
