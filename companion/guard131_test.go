package main

import (
	"testing"
	"time"
)

func TestGuardrails131(t *testing.T) {
	n := NPC{Name: "Rico", History: []Line{{Time: time.Now(), Speaker: "Rico", Text: "Look, the block's been hot all week, trust me."}}}
	if got := varyOpener(n, "Look, I got somewhere to be."); got != "I got somewhere to be." {
		t.Fatalf("opener: %q", got)
	}
	if got := varyOpener(n, "Man, I got somewhere to be."); got != "Man, I got somewhere to be." {
		t.Fatalf("new opener kept: %q", got)
	}
	if repeatOf(n, "x", "Nah, the block's been hot lately, so chill.") == "" {
		t.Fatal("catchphrase run not caught")
	}
	if repeatOf(n, "x", "You want tacos? I know a spot on Ocean.") != "" {
		t.Fatal("false repeat")
	}
}
