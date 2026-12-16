package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTraitDefs(t *testing.T) {
	if len(traitDefs) != 55 {
		t.Fatalf("want 55 traits, got %d", len(traitDefs))
	}
	seen := map[string]bool{}
	for _, d := range traitDefs {
		if seen[d.Key] || d.Pos == "" || d.Neg == "" || d.Cat == "" {
			t.Fatalf("bad trait %+v", d)
		}
		seen[d.Key] = true
	}
	for _, k := range []string{"patient", "extroverted", "perverted", "sexual", "proper", "reckless_driver", "hot_tempered"} {
		if !seen[k] {
			t.Fatalf("missing %s", k)
		}
	}
}

func TestParseTraits(t *testing.T) {
	m := parseTraits(json.RawMessage(`{"reckless_driver": 85, "Calm": 60, "friendly": 250, "bogus": 3}`))
	if m["reckless_driver"] != 85 || m["hot_tempered"] != -60 || m["friendly"] != 100 || len(m) != 3 {
		t.Fatalf("%v", m)
	}
	f := fillTraits(NPC{Key: "k1", Name: "A", Age: 30}, m)
	if len(f) != 55 || f["reckless_driver"] != 85 {
		t.Fatalf("fill: %d", len(f))
	}
	seed := seededTraits(NPC{Key: "k2", Name: "B", Age: 40})
	if seed["friendly"] <= 0 || seed["hot_tempered"] >= 0 || seed["perverted"] >= 0 {
		t.Fatalf("most people are friendly and calm: %v", seed)
	}
	l := traitsLens(NPC{TraitVals: map[string]int{"reckless_driver": 85, "hot_tempered": -60, "frugal": 10}}, 8)
	if !strings.Contains(l, "reckless driver (+85)") || !strings.Contains(l, "calm (-60)") || strings.Contains(l, "frugal") {
		t.Fatal(l)
	}
}

func TestTalkChance(t *testing.T) {
	chatty := NPC{TraitVals: map[string]int{"talkative": 90, "extroverted": 80}}
	quiet := NPC{TraitVals: map[string]int{"talkative": -90, "extroverted": -80}}
	if !(talkChance(chatty, 0.5) > 0.7 && talkChance(quiet, 0.5) < 0.3) {
		t.Fatal(talkChance(chatty, 0.5), talkChance(quiet, 0.5))
	}
}

func TestTameFillers125(t *testing.T) {
	if l := tameFillers(NPC{Name: "A"}, "Bro, that's literally insane, bro."); strings.Count(strings.ToLower(l), "bro")+strings.Count(strings.ToLower(l), "literally") > 1 {
		t.Fatal(l)
	}
	n := NPC{Name: "A", History: []Line{{Speaker: "A", Text: "Yeah bro, chill."}}}
	if l := tameFillers(n, "Okay bro, high key whatever."); strings.Contains(strings.ToLower(l), "bro") || strings.Contains(strings.ToLower(l), "high key") {
		t.Fatal(l)
	}
	if l := tameFillers(NPC{Name: "A"}, "My bro Mike is coming."); !strings.Contains(l, "bro Mike") {
		t.Fatal("not a form of address: kept", l)
	}
}

func TestPhonePages(t *testing.T) {
	for _, p := range []page{pgPhone, pgThread, pgGroup, pgAddNum} {
		if !isPhonePage(p) {
			t.Fatal(p)
		}
	}
	if isPhonePage(pgType) {
		t.Fatal("text box isn't the phone")
	}
}
