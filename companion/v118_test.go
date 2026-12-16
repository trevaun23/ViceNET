package main

import (
	"strings"
	"testing"
)

func TestNames118(t *testing.T) {
	n := &NPC{First: "Rosa", Middle: "Elena", Last: "Martinez", Name: "Rosa"}
	applyName(n)
	if n.Name != "Rosa" {
		t.Fatal(n.Name)
	}
	n.Spoken = 2
	applyName(n)
	if n.Name != "Rosa Elena Martinez" {
		t.Fatal(n.Name)
	}
	old := &NPC{Name: "Manny Moore", History: []Line{{Speaker: "Manny Moore"}, {Speaker: "Jason"}, {Speaker: "Manny Moore"}}}
	splitNameParts(old)
	applyName(old)
	if old.First != "Manny" || old.Last != "Moore" || old.Spoken != 2 || old.Name != "Manny Moore" {
		t.Fatalf("%+v", old)
	}
	mid := 0
	for i := 0; i < 2000; i++ {
		if strings.HasPrefix(middleNameRule(), "Give them a middle name (") {
			mid++
		}
	}
	if mid < 400 || mid > 750 {
		t.Fatal("middle-name share", mid)
	}
}

func TestSchedule118(t *testing.T) {
	home := &Address{Text: "Apt 3B, Palm Court, Little Cuba", X: 100, Y: 200, District: "Little Cuba"}
	o := schedOpts{Place: map[string]Place{"W1": {Name: "Bodega Lupita", X: 300, Y: 220}, "R1": {Name: "Club Havana", X: 500, Y: 500}, "E1": {Name: "Gas-O-Rama", X: 150, Y: 260}}}
	sc := resolveSchedule([]rawSched{{StartTime: 7, Category: "home", Option: "A1"}, {StartTime: 9, Category: "work", Option: "W1", Days: "weekdays"}, {StartTime: 18, Category: "errand", Option: "E1"}, {StartTime: 20, Category: "relax", Option: "R1"}, {StartTime: 11, Category: "dance", Option: "R1"}}, home, o, false)
	if len(sc) != 4 || sc[0].LocationName != home.Text || sc[1].LocationName != "Bodega Lupita" || sc[2].Category != "errands" {
		t.Fatalf("%+v", sc)
	}
	n := NPC{Quick: &QuickBio{Schedule: sc, Home: home}}
	if it, ok := scheduleNow(n, 10, 2); !ok || it.LocationName != "Bodega Lupita" {
		t.Fatalf("%+v", it)
	}
	if it, ok := scheduleNow(n, 10, 0); !ok || it.Category != "home" { // Sunday: no work
		t.Fatalf("%+v", it)
	}
	if u := unfamiliarText(n, Ped{X: 110, Y: 210}); u != "" {
		t.Fatal("at home:", u)
	}
	if u := unfamiliarText(n, Ped{X: 5000, Y: 5000}); !strings.Contains(u, "out of your area") {
		t.Fatal(u)
	}
	// a visitor's work becomes relax; too few entries: a plain day
	d := resolveSchedule(nil, home, o, true)
	for _, it := range d {
		if it.Category == "work" {
			t.Fatal("a visitor works")
		}
	}
	r := parseSchedReply(`{"home_option":"A2","schedule":[{"startTime":8,"category":"work","option":"W1"}],"public":{"face_mood":"bored","age":"late 20s"}}`)
	if r.HomeOption != "A2" || len(r.Schedule) != 1 || r.Public == nil || r.Public.FaceMood != "bored" {
		t.Fatalf("%+v", r)
	}
	q := renderPrompt("quick_bio", map[string]any{"Setting": "", "Name": "Rosa", "Facts": "f", "MiddleRule": "No middle name: leave it empty.", "ScheduleOptions": "- W1: Bodega"})
	for _, w := range []string{"W1: Bodega", "No middle name", "home_option", "public", "last_name"} {
		if !strings.Contains(q, w) {
			t.Fatal("quick_bio lacks", w)
		}
	}
}

func TestFirstNames121(t *testing.T) {
	m, f := firstNameCount()
	if m < 90 || f < 90 {
		t.Fatal("too few first names", m, f)
	}
	for _, ln := range lastNames {
		found := false
		for _, v := range firstNames {
			for _, x := range append(append([]string{}, v[0]...), v[1]...) {
				if x == ln {
					found = true
				}
			}
		}
		if !found {
			t.Fatal("old last name missing as a first name:", ln)
		}
	}
}
