package main

import (
	"strings"
	"testing"
)

func TestCarMK(t *testing.T) {
	c := &Car{Model: "airbus", MK: "4541..."}
	if got := carMK(c); got != modelKeyOf("airbus") || len(got) != 16 {
		t.Fatal(got)
	}
	a := assignCar(NPC{Key: "k1", Name: "A", ModelName: "a_m_m_aa_corporate_formal_mixed_high_00"})
	if a == nil || a.MK != modelKeyOf(a.Model) {
		t.Fatalf("assignCar must store the real model key: %+v", a)
	}
}

func TestVanillaMusic(t *testing.T) {
	for _, l := range []string{"(upbeat music)", "♪ baby baby ♪", "[MUSIC PLAYING]"} {
		if _, ok := cleanVanillaText("x", l); ok {
			t.Fatal("music kept:", l)
		}
	}
	if s, ok := cleanVanillaText("x", "(laughs) Get outta here, man."); !ok || s != "Get outta here, man." {
		t.Fatal(s, ok)
	}
	if _, ok := cleanVanillaText("y", "Get outta here, man."); ok {
		t.Fatal("the same words twice within two minutes: a lyric or a repeat")
	}
}

func TestPlanInfo(t *testing.T) {
	if missingPlanInfo("VisitPlayer", map[string]string{"_reply": "Sounds fun!"}) == "" {
		t.Fatal("no time: held")
	}
	if missingPlanInfo("VisitPlayer", map[string]string{"_reply": "Omw, be there in 10 minutes"}) != "" {
		t.Fatal("has a time")
	}
	if missingPlanInfo("MeetPlayer", map[string]string{"time": "9 PM"}) == "" {
		t.Fatal("no place: held")
	}
	if missingPlanInfo("GroupMeet", map[string]string{"time": "at 9", "where": "player", "members": "vn-0001,vn-0002"}) != "" {
		t.Fatal("complete group plan")
	}
	if !phoneActionDup("kz", "BuckPlayer", map[string]string{"amount": "50"}) && phoneActionDup("kz", "BuckPlayer", map[string]string{"amount": "50"}) {
		// first false, second true: expected
	} else {
		t.Fatal("duplicate detection")
	}
}

func TestComeAlongAndSelf(t *testing.T) {
	if !agreesToComeAlong(NPC{}, Ped{}, "Get out the car, we'll go inside together", "Okay sure, lead the way") {
		t.Fatal("lead the way")
	}
	if agreesToComeAlong(NPC{}, Ped{}, "Come with me", "Nah, not today") {
		t.Fatal("a no")
	}
	if !mentionsPlayer("@Jason you coming?") && !strings.Contains(playerName(), " ") {
		t.Fatal("mention")
	}
}
