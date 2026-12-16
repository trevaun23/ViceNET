package main

import "testing"

func TestLooksHelpers(t *testing.T) {
	if got := nearestColorName([]int{14, 10, 12}); got != "black" {
		t.Fatalf("near black: %q", got)
	}
	if got := nearestColorName(nil); got != "unknown colour" {
		t.Fatalf("no paint: %q", got)
	}
	c := func(i int) *int { return &i }
	if !ownableClass(c(0), false) || !ownableClass(c(12), false) || ownableClass(c(18), false) || !ownableClass(c(18), true) || ownableClass(c(14), true) || ownableClass(nil, true) {
		t.Fatal("ownable classes")
	}
	n := NPC{Key: "k1", Police: true}
	pc := policeCarFor(n)
	if pc == nil || !pc.Police || len(pc.Preset) != 8 || pc.PoliceParts == "" || carMK(pc) == "" {
		t.Fatalf("police car: %+v", pc)
	}
	if outfitFor(NPC{Outfit: "00112233445566778899aabb", OutfitMK: "00AB", ModelKey: "ab"}) == "" {
		t.Fatal("outfit for the same model")
	}
	if outfitFor(NPC{Outfit: "00112233445566778899aabb", OutfitMK: "00AB", ModelKey: "cd"}) != "" {
		t.Fatal("outfit of another model")
	}
}

func TestBringAndParts(t *testing.T) {
	if !looksLikeName("Jen") || !looksLikeName("Marco Diaz") || looksLikeName("one of my girlfriends") || looksLikeName("an older guy") {
		t.Fatal("looksLikeName")
	}
	names, other := partNames("805d8f10:4e51be6b,5fbd8e4d:1,1324c9da:2,0151fe4d:3")
	if len(names) != 2 || names[0] != "livery" || names[1] != "rims" || other != 2 {
		t.Fatalf("partNames: %v %d", names, other)
	}
}
