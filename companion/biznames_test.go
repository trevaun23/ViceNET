package main

import "testing"

func TestBizMadeUpNames(t *testing.T) {
	texts := []string{"I'm Carla Mendoza with Metro Insurance, this is Luis.", "Carla slams the file shut and Jason gets blacklisted."}
	got := bizMadeUpNames(texts, map[string]bool{"jason": true})
	if len(got) != 2 || got[0] != "Carla" || got[1] != "Luis" {
		t.Fatal(got)
	}
	out := bizSwapNames(texts[0], map[string]string{"Carla": "Errol", "Luis": "Dwayne"})
	if out != "I'm Errol with Metro Insurance, this is Dwayne." {
		t.Fatal(out)
	}
	if m, k := nameSex("Carla"); !k || m {
		t.Fatal("Carla")
	}
	if m, k := nameSex("Errol"); !k || !m {
		t.Fatal("Errol")
	}
}
