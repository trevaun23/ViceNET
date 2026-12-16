package main

import (
	"os"
	"strings"
	"testing"
)

func TestParseModelName(t *testing.T) {
	pp := parseModelName("a_m_m_aa_corporate_formal_mixed_high_00")
	if pp.Kind != "ambient civilian" || pp.Gender != "male" || pp.Age != "middle-aged" || pp.Style != "corporate" || pp.Wealth != "high" {
		t.Fatalf("%+v", pp)
	}
	if w := wealthOf(NPC{ModelName: "a_f_x_aa_vagrant_mixed_mixed_low_00"}, 0); w != "none" {
		t.Fatal("vagrant should be homeless-poor, got", w)
	}
	if s := pedTypeText("s_m_x_bv_policeambient_00", true, "COP", 5); !strings.Contains(s, "service") || !strings.Contains(s, "ambient") {
		t.Fatal(s)
	}
}

func TestAddressOptions(t *testing.T) {
	f := "/mnt/user-data/uploads/mods/ViceNet/locations.txt"
	if _, err := os.Stat(f); err != nil {
		t.Skip("no place data here")
	}
	old := places
	defer func() { places = old }()
	places = nil
	if !loadPlaces(f) {
		t.Skip("couldn't load")
	}
	rich := addressOptions(NPC{Key: "k1", ModelName: "a_m_m_aa_bigshot_nightlife_mixed_high_00"}, -100, -900, 500)
	poor := addressOptions(NPC{Key: "k2", ModelName: "a_m_x_aa_vagrant_mixed_mixed_low_00"}, -100, -900, 0)
	if len(rich) < 3 || rich[0].Addr.Homeless || rich[0].Addr.X == 0 {
		t.Fatalf("rich: %+v", rich)
	}
	if !poor[0].Addr.Homeless {
		t.Fatalf("vagrant should be homeless first: %+v", poor[0])
	}
	mid := addressOptions(NPC{Key: "k3", Occupation: "bartender"}, 1768.9, 905.8, 100)
	for _, o := range mid {
		t.Log("mid", o.ID, o.Addr.Text, o.Why)
	}
	for _, o := range rich {
		t.Log(o.ID, o.Addr.Text, o.Why)
	}
	if a := pickAddress(rich, "a2"); a == nil || a.Text != rich[1].Addr.Text {
		t.Fatal("pick by id")
	}
	if d := dobFor(NPC{Key: "x", Age: 40}, "1950-01-01"); strings.HasPrefix(d, "1950") {
		t.Fatal("a DOB that doesn't fit the age is replaced:", d)
	}
}

func TestRuntimeData(t *testing.T) {
	if modelKeyOf("player_story000_00") != "6B13B6B43F959856" || modelKeyOf("AIRBUS") != "EEBAE6AD3830E800" {
		t.Fatal("murmur3 model key", modelKeyOf("player_story000_00"))
	}
	old := baseDir
	baseDir = ".."
	defer func() { baseDir = old }()
	loadRuntimeData()
	if runtimeStreet(0x0007036A) != "Corsair Key" {
		t.Skip("no runtime data:", rtStatus)
	}
	if v := vehicleInfo("A10BB1F7EDA7D841"); !strings.Contains(v, "Streamer") {
		t.Fatal(v)
	}
	t.Log(rtStatus)
	t.Log(spotsText(-1798, 2701, 0, 400, 8))
	t.Log(districtAt(-1798, 2701), enName("Posto de Gasolina 247 - Distrito Vice-Dale (oeste)"), enName("18th Avenue NO - B"))
}
