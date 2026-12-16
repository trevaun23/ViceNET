package main

import (
	"strings"
	"testing"
)

func TestLivingWorldTriggers(t *testing.T) {
	ents, err := llwFiles.ReadDir("llw/triggers")
	if err != nil || len(ents) != 15 {
		t.Fatalf("%d triggers, %v", len(ents), err)
	}
	off := 0
	for _, e := range ents {
		b, _ := llwFiles.ReadFile("llw/triggers/" + e.Name())
		tr, err := parseTrigger(string(b))
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		if !tr.Enabled {
			off++
		}
	}
	if off != 6 {
		t.Fatalf("%d off", off)
	}
}

func TestLivingWorldPrompt(t *testing.T) {
	src := defaultPrompts["submodules/world_awareness"]
	s, err := renderString("wa", src, map[string]any{})
	if err != nil || strings.Contains(s, "grudges") {
		t.Fatalf("without the script: %v %q", err, s)
	}
	s, err = renderString("wa", src, map[string]any{"street_reputation": "Rep: 10", "street_rumors": "Rumor X"})
	if err != nil || !strings.Contains(s, "grudges") || !strings.Contains(s, "Rumor X") {
		t.Fatalf("with: %v %q", err, s)
	}
}
