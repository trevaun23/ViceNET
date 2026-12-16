package main

import "testing"

func TestV128(t *testing.T) {
	if defaultConfig().DialectPass {
		t.Fatal("the Universal Translator is off by default")
	}
	if fxAmount(nil, "x") != 1 {
		t.Fatal("no world: full effect")
	}
	n := NPC{Name: "Ana", TraitVals: map[string]int{"talkative": 80}}
	if talkStyle(n) == "" || traitsLens(n, 12) == "" {
		t.Fatal("traits for the dialogue prompt")
	}
}
