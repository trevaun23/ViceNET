package main

import (
	"strings"
	"testing"
	"time"
)

func TestStatusTags(t *testing.T) {
	setStatusTag("ABC", "HotCofVIeNet", "topless", 0)
	setStatusTag("abc", "Other", "drunk", 0)
	if got := statusTagOf("abc"); got != "topless; drunk" && got != "drunk; topless" {
		t.Fatalf("tags: %q", got)
	}
	setStatusTag("abc", "Other", "", 0) // empty removes
	if got := statusTagOf("ABC"); got != "topless" {
		t.Fatalf("after removing one: %q", got)
	}
	setStatusTag("abc", "HotCofVIeNet", "naked", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if got := statusTagOf("abc"); got != "" {
		t.Fatalf("expired: %q", got)
	}
	setStatusTag("p1", "HotCofVIeNet", "in a scene with Jason", 0)
	if w := wearingText(NPC{ID: "p1"}); !strings.Contains(w, "Right now: in a scene with Jason.") {
		t.Fatalf("own prompt: %q", w)
	}
	setStatusTag("p1", "HotCofVIeNet", "", 0)
	if w := wearingText(NPC{ID: "p1"}); strings.Contains(w, "Right now:") {
		t.Fatalf("cleared: %q", w)
	}
}
