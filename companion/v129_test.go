package main

import (
	"strings"
	"testing"
)

func TestV129(t *testing.T) {
	if joinNames([]string{"Ana", "Rico", "Lu"}) != "Ana, Rico and Lu" || joinNames([]string{"Ana"}) != "Ana" {
		t.Fatal(joinNames([]string{"Ana", "Rico", "Lu"}))
	}
	n := NPC{Key: "k", Quick: &QuickBio{Schedule: []ScheduleItem{{StartTime: 7, Category: "home", LocationName: "Apt 4"}, {StartTime: 9, Category: "work", LocationName: "Vice Bank"}}}}
	cur, ok := scheduleNow(n, 10, 2)
	pv, ok2 := schedulePrev(n, cur, 2)
	if !ok || !ok2 || cur.LocationName != "Vice Bank" || pv.LocationName != "Apt 4" {
		t.Fatal(cur, pv)
	}
}

func TestRoleplay(t *testing.T) {
	if !roleplayOnly("*shrugs and turns away*") || roleplayOnly("Hi *waves*") {
		t.Fatal("roleplay only")
	}
	if spokenPart("Oh hi there *looks Jason up and down* how's it going?") != "Oh hi there how's it going?" {
		t.Fatal(spokenPart("Oh hi there *looks Jason up and down* how's it going?"))
	}
	l := wrap("Oh hi there *gives Jason a long look up and down, recognizing the dirt on his shoes* what's up", 30)
	for _, x := range l {
		if strings.Count(x, "*")%2 != 0 {
			t.Fatal(l)
		}
	}
}
