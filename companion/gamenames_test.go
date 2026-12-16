package main

import "testing"

func TestGameNameFor(t *testing.T) {
	for _, c := range []struct {
		m, f, l string
		ok      bool
	}{
		{"cs_jada_watts", "Jada", "Watts", true},
		{"csb_cassie", "Cassie", "", true},
		{"u_m_y_tony_ramos_01", "Tony", "Ramos", true},
		{"ig_bartender_01", "", "", false},
		{"cs_cop_02", "", "", false},
		{"a_f_x_aa_daywearelegant_mixed_mixed_high_00", "", "", false},
		{"s_m_y_cop_01", "", "", false},
	} {
		f, l, ok := gameNameFor(c.m)
		if f != c.f || l != c.l || ok != c.ok {
			t.Errorf("%s: got %q %q %v", c.m, f, l, ok)
		}
	}
}

func TestOlderPopAge(t *testing.T) {
	n := NPC{Key: "k1", ModelName: "a_f_x_aa_daywearelegant_mixed_mixed_high_00", Group: "OLDER_POP", Age: 21}
	if a := clampAge(n, n.Age); a < 50 {
		t.Errorf("OLDER_POP got age %d", a)
	}
}

func TestPostureSocial(t *testing.T) {
	if postureSocial("lite stand joh makeitrain far") < 3 {
		t.Error("twerking should be very social")
	}
	if placeSocial("Bar Jack of Hearts", "") != 2 {
		t.Error("a bar should be very social")
	}
	if placeSocial("Barber Shop", "social") != 1 {
		t.Error("barber is not a bar")
	}
	n := NPC{Key: "x", FirstSocial: 4, FirstDoing: "lite stand joh makeitrain far"}
	v := socialFloor(n, map[string]int{"talkative": -50, "extroverted": -40, "friendly": 0})
	if v["talkative"] < 50 || v["extroverted"] < 50 {
		t.Errorf("floor not applied: %v", v)
	}
	if otherFloor(0, 0, 0, 3, 0, 3.5) != true || otherFloor(0, 0, 0, 20, 0, 2) != false {
		t.Error("otherFloor")
	}
}

func TestArchetypeBounds(t *testing.T) {
	n := NPC{Key: "v1", ModelName: "a_f_x_aa_vagrant_mixed_mixed_low_00"}
	if archetypeOf(n) != "vagrant" {
		t.Fatalf("vagrant model: %q", archetypeOf(n))
	}
	g := NPC{Key: "g1", ModelName: "g_m_y_something_01", Group: "REL_GANG_KINGFISHERS"}
	v := traitsOf(g)
	if v["hot_tempered"] < 55 || v["friendly"] > -10 || v["patient"] > -45 {
		t.Errorf("gang traits not aligned: hot %d friendly %d patient %d", v["hot_tempered"], v["friendly"], v["patient"])
	}
	g.TraitsByHand, g.TraitVals = true, map[string]int{"hot_tempered": -80}
	if traitsOf(g)["hot_tempered"] != -80 {
		t.Error("hand-set traits were changed")
	}
}
