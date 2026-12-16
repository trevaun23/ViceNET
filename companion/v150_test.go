package main

import (
	"strings"
	"testing"
)

func TestSplitTone(t *testing.T) {
	for in, want := range map[string][2]string{
		"Man, what you want?\nTONE: annoyed":   {"Man, what you want?", "annoyed"},
		"Yo.\nTone: irritated":                 {"Yo.", "annoyed"},
		"[scared] Please don't shoot!":         {"Please don't shoot!", "scared"},
		"Just a line.":                         {"Just a line.", ""},
		"Get lost.\nEMOTE: shrug\nTONE: bored": {"Get lost.\nEMOTE: shrug", "bored"},
	} {
		got, tone := splitTone(in)
		if got != want[0] || tone != want[1] {
			t.Errorf("%q -> %q %q", in, got, tone)
		}
	}
	if cleanSpeech("Yo.\nTONE: bored") != "Yo." {
		t.Fatal("cleanSpeech keeps the tone line")
	}
	if toneOf("").Name == "happy" {
		t.Fatal("the default tone is not happy")
	}
	if !strings.Contains(sapiToneSpec("David", toneOf("angry")), "rate=2") {
		t.Fatal(sapiToneSpec("David", toneOf("angry")))
	}
}

func TestKnowledgeFilters(t *testing.T) {
	k := &Knowledge{ID: "x", Enabled: true, Groups: []string{"GANG"}, Places: []string{"little cuba"}}
	if !k.matches("", knowCtx{group: "AMBIENT_GANG_MEXICAN", place: "near el gato (little cuba, vice city)"}, "") {
		t.Fatal("gang in Little Cuba")
	}
	if k.matches("", knowCtx{group: "COP", place: "little cuba"}, "") {
		t.Fatal("a cop is not a gang")
	}
	o := &Knowledge{ID: "o", Enabled: true, Occupations: []string{"clerk"}}
	if !o.matches("", knowCtx{occupation: "gas station clerk"}, "") || o.matches("", knowCtx{occupation: "lawyer"}, "") {
		t.Fatal("occupation filter")
	}
	ids := map[string]bool{}
	for _, d := range defaultKnowledge() {
		if ids[d.ID] {
			t.Fatal("duplicate built-in id " + d.ID)
		}
		ids[d.ID] = true
	}
	if len(ids) < 50 {
		t.Fatalf("only %d built-in entries", len(ids))
	}
}
