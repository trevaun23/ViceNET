package main

import (
	"strings"
	"testing"
	"time"
)

func TestParseWhen(t *testing.T) {
	now := time.Date(2026, 6, 1, 18, 30, 0, 0, time.UTC) // 6:30 PM
	cases := []struct {
		in    string
		ok    bool
		h, m  int
		dayAd int
	}{
		{"9 PM", true, 21, 0, 0},
		{"at 9", true, 21, 0, 0},
		{"see you at 9:30 tonight", true, 21, 30, 0},
		{"in 2 hours", true, 20, 30, 0},
		{"in an hour", true, 19, 30, 0},
		{"tomorrow at noon", true, 12, 0, 1},
		{"tomorrow morning", true, 9, 0, 1},
		{"now", false, 0, 0, 0},
		{"omw", false, 0, 0, 0},
		{"", false, 0, 0, 0},
		{"at 7am", true, 7, 0, 1},
		{"tonight", true, 21, 0, 0},
	}
	for _, c := range cases {
		got, ok := parseWhen(c.in, now)
		if ok != c.ok {
			t.Errorf("%q: ok=%v want %v (%v)", c.in, ok, c.ok, got)
			continue
		}
		if ok && (got.Hour() != c.h || got.Minute() != c.m || got.Day() != now.Day()+c.dayAd) {
			t.Errorf("%q: got %v", c.in, got)
		}
	}
}

func TestMannerLawyerVsCook(t *testing.T) {
	law := mannerFor(NPC{Occupation: "Corporate lawyer at a top-tier downtown firm", Male: false, Age: 38}, "x")
	if !strings.Contains(law, "concise") || !strings.Contains(law, "doesn't flash") || !strings.Contains(law, "less than the men") {
		t.Fatalf("lawyer manner: %s", law)
	}
	if !strings.Contains(law, "aren't your thing") {
		t.Fatalf("lawyer shouldn't care about followers: %s", law)
	}
	cook := mannerFor(NPC{Occupation: "line cook at a diner", Male: true, Age: 30}, "x")
	if !strings.Contains(cook, "Work comes up often") || !strings.Contains(cook, "tips") {
		t.Fatalf("cook manner: %s", cook)
	}
	if s := speechStyleFor(NPC{Occupation: "corporate lawyer", Male: false}, ""); !strings.Contains(s, "educated") {
		t.Fatalf("lawyer fallback style: %s", s)
	}
}

func TestUITextLimits(t *testing.T) {
	s := uiText(strings.Repeat("é", 300) + "|\x01")
	if len(s) > 250 || strings.ContainsAny(s, "|\x01") {
		t.Fatalf("bad ui text (%d bytes)", len(s))
	}
}

func TestHeartsAffairAndReveal(t *testing.T) {
	hrtMu.Lock()
	hrtLoaded = true
	old := hrt.Pairs
	hrt.Pairs = map[string]*hrtPair{}
	hrtSet("npcA", "player", "dating", "test")
	side := hrtSet("npcB", "player", "hookup", "test")
	if !side.Secret {
		hrtMu.Unlock()
		t.Fatal("a hookup while dating someone else should be a secret affair")
	}
	before := hrtGet("npcA", "player").Affection
	hrtRevealLocked("player", "", "test")
	after := hrtGet("npcA", "player").Affection
	secret := side.Secret
	cheated := hrtCheated["npcA"]
	hrt.Pairs = old
	hrtMu.Unlock()
	if secret || after >= before || !cheated {
		t.Fatalf("reveal: secret=%v affection %v->%v cheated=%v", secret, before, after, cheated)
	}
}

func TestGroupMentionsAndMembers(t *testing.T) {
	g := &PhoneGroup{ID: "x", Name: "crew", Members: []string{"kA", "kB"}}
	_ = g
	if got := uiText("@"); got != "@" {
		t.Fatal(got)
	}
	if s := grSimilar("yo what's good with you today man", "yo what's good with you today"); s < 0.72 {
		t.Fatalf("near-copy not caught: %v", s)
	}
	if s := grSimilar("I'm heading to the bar", "the rain is crazy out here"); s > 0.3 {
		t.Fatalf("different lines look alike: %v", s)
	}
	if l := tameFillers(NPC{Name: "Trish"}, "Literally, babe, it's literally so hot, babe."); strings.Count(strings.ToLower(l), "literally")+strings.Count(strings.ToLower(l), "babe") > 1 {
		t.Fatalf("fillers not tamed: %q", l)
	}
	w := friendWantFrom("a_f_y_aa_tourist_mixed_mixed_mid_00", "bring one of your girlfriends")
	if w.gender != "f" || w.age != "y" {
		t.Fatalf("girlfriend: %+v", w)
	}
	w = friendWantFrom("a_f_m_aa_genpop_casual_mixed_mid_00", "bring one of your older sugar daddies")
	if w.gender != "m" || w.age != "o" || w.wealth != "high" {
		t.Fatalf("sugar daddy: %+v", w)
	}
	w = friendWantFrom("a_f_y_aa_genpop_casual_mixed_mid_00", "an older guy")
	if w.gender != "m" || w.age != "m" {
		t.Fatalf("older guy from a young woman: %+v", w)
	}
}

func TestPhoneNumbers(t *testing.T) {
	n := NPC{Key: "pn1", Quick: &QuickBio{Home: &Address{Text: "Apt 3, Collins Ave, Ocean Beach"}}}
	c := areaCodeFor(n)
	if c != "786" && c != "305" && c != "645" {
		t.Fatalf("Ocean Beach code %s", c)
	}
	g := NPC{Key: "pn2", Quick: &QuickBio{Home: &Address{Text: "a trailer, Port Gellhorn"}}}
	if c := areaCodeFor(g); c != "850" && c != "448" && c != "813" && c != "656" && c != "727" {
		t.Fatalf("Port Gellhorn code %s", c)
	}
	in := NPC{ModelName: "a_m_y_aa_touristinternational_mixed_mixed_mid_00"}
	for i := 0; i < 50; i++ {
		if onTheList(areaCodeFor(in)) {
			t.Fatal("international visitor got a Leonida code")
		}
	}
	if formatPhone("3055550134") != "(305) 555-0134" {
		t.Fatal(formatPhone("3055550134"))
	}
}
