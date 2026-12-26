package main

import (
	"strings"
	"testing"
)

func TestBizFollowFor(t *testing.T) {
	ev := &bizEvent{Outcomes: []bizOutcome{
		{ID: "accept", FollowUp: "meet their boss Rafi at the marina tonight to shake on it"},
		{ID: "refuse", FollowUp: "none"},
		{ID: "end", FollowUp: ""},
	}}
	if bizFollowFor(ev, "accept") == "" || bizFollowFor(ev, "refuse") != "" || bizFollowFor(ev, "end") != "" {
		t.Fatal("follow-ups")
	}
	sh := &intelShape{FollowUp: true, Seed: "meet Rafi at the marina"}
	if p := sh.promptText(); p == "" || !strings.Contains(p, "meet Rafi at the marina") {
		t.Fatal(p)
	}
}
