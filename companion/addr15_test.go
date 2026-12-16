package main

import (
	"strings"
	"testing"
)

func TestAddresses115(t *testing.T) {
	old := baseDir
	baseDir = "../package"
	defer func() { baseDir = old }()
	loadGameData()
	loadRuntimeData()
	var obX, obY float64
	for _, p := range places {
		if p.Name == "Cortez Hotel" {
			obX, obY = p.X, p.Y
		}
	}
	tour := NPC{Key: "t1", ModelName: "a_m_m_aa_touristhigh_mixed_mixed_high_00"}
	o := addressOptions(tour, obX, obY, 300)
	for _, x := range o {
		t.Log("tourist:", x.ID, x.Addr.Text, "|", x.Why)
		if !x.Addr.Visitor {
			t.Errorf("tourist got a local home: %s", x.Addr.Text)
		}
	}
	if !strings.Contains(addressOptionsText(o), "visitor") {
		t.Error("no visitor note")
	}
	loc := NPC{Key: "l1", ModelName: "a_f_y_aa_genpop_casual_mixed_mid_00"}
	for _, k := range []string{"l1", "l2", "l3"} {
		loc.Key = k
		for _, x := range addressOptions(loc, obX, obY, 100) {
			t.Log("local:", x.ID, x.Addr.Kind, x.Addr.Text, "|", x.Why)
			if x.Addr.Visitor || (x.Addr.Kind == "hotel") {
				t.Errorf("local in a hotel: %s", x.Addr.Text)
			}
			for _, p := range places {
				if p.Name == x.Addr.Building && !x.Addr.Homeless && p.Category != "Homes & Apartments" && p.Category != "Hotels & Motels" {
					t.Errorf("home pinned at a business: %s (%s)", x.Addr.Text, p.Category)
				}
			}
		}
	}
}

func TestVoiceScore(t *testing.T) {
	a := "Fast, clipped Cuban-American Spanglish, raspy smoker's voice, swears casually, rhythm of a guy who's always selling something"
	b := "Raspy Cuban-American Spanglish, quick and clipped, swears a lot, always sounds like he's selling you something"
	c := "Slow Southern drawl, soft-spoken, polite, says ma'am and sir, long pauses"
	va := DesignedVoice{Male: true, Age: 40, Accent: accentOf(a), Words: styleWords(a)}
	sb := voiceScore(va, true, 44, accentOf(b), styleWords(b))
	sc := voiceScore(va, true, 44, accentOf(c), styleWords(c))
	sf := voiceScore(va, false, 40, accentOf(a), styleWords(a))
	t.Logf("accent a=%q b=%q c=%q; similar %.2f, different %.2f, other sex %.2f", accentOf(a), accentOf(b), accentOf(c), sb, sc, sf)
	if sb < 0.7 || sc >= 0.7 || sf != 0 {
		t.Errorf("scores: similar %.2f, different %.2f, other sex %.2f", sb, sc, sf)
	}
	if voiceScore(va, true, 75, accentOf(b), styleWords(b)) >= 0.7 {
		t.Error("a 75-year-old shouldn't share a 40-year-old's voice")
	}
}

func TestModelFit(t *testing.T) {
	n := NPC{Key: "k9", ModelName: "a_f_y_aa_touristgeneral_mixed_mixed_mid_00", Age: 56, Occupation: "line cook"}
	n.PedType = pedTypeText(n.ModelName, false, "", 0)
	fitToModel(&n)
	if n.Age < 18 || n.Age > 29 {
		t.Errorf("age %d for a young tourist", n.Age)
	}
	if n.Occupation != "tourist on vacation" {
		t.Errorf("job %q", n.Occupation)
	}
	if dob := dobFor(n, "1970-03-02"); dob == "1970-03-02" {
		t.Error("a 56-year-old date of birth was kept")
	}
	mt := modelTruth(n)
	t.Log(mt)
	if !strings.Contains(mt, "18-29") || !strings.Contains(mt, "tourist") {
		t.Error(mt)
	}
	old := NPC{Key: "o1", ModelName: "a_m_o_aa_tourist_mixed_mixed_high_00", Age: 30}
	if a := clampAge(old, old.Age); a < 55 {
		t.Errorf("older model aged %d", a)
	}
}
