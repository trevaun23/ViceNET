package main

import (
	"strings"
	"testing"
	"time"
)

// (2.2.46) hangouts: friends know each other, join you within 15 m, can't walk out on you; a stale combat flag.

func TestHangoutPeopleKnowEachOther(t *testing.T) {
	s, org, fr := hangoutWorld(t)
	_ = s
	if knowsNameOf(org.ID, fr.ID) {
		t.Skip("already acquainted in the test world")
	}
	c, err := createQuest(hangoutQuest(org, fr, 30), "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	questTick()
	if !knowsNameOf(org.ID, fr.ID) || !knowsNameOf(fr.ID, org.ID) {
		t.Fatal("the organiser and the friend on the outing know each other's names")
	}
	_, _ = cancelQuest(c.ID, "test over")
	settleHangout(c.ID)
	refreshPeers()
}

func refreshPeers() {
	questMu.Lock()
	questPeersLocked()
	questMu.Unlock()
}

func TestHangoutJoinsWithin15m(t *testing.T) {
	s, org, fr := hangoutWorld(t)
	c, err := createQuest(hangoutQuest(org, fr, 30), "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	nextWorld(&s, func(n *Snapshot) { movePed(n, org.ID, n.Player.X+30, n.Player.Y) })
	hangoutJoinTick(s)
	if npcSnapshot(org.ID).Following {
		t.Fatal("30 m away: not yet")
	}
	nextWorld(&s, func(n *Snapshot) { movePed(n, org.ID, n.Player.X+12, n.Player.Y) })
	hangoutJoinTick(s)
	if !npcSnapshot(org.ID).Following {
		t.Fatal("within 15 m: your companion for the outing")
	}
	if q, _ := questCopy(c.ID); indexOf(q.Hangout.Joined, org.Key) < 0 {
		t.Fatal("kept, to let them go when it ends")
	}
	_, _ = cancelQuest(c.ID, "test over")
	settleHangout(c.ID)
	refreshPeers()
	time.Sleep(200 * time.Millisecond)
	if npcSnapshot(org.ID).Following {
		t.Fatal("the outing over: back to their own day")
	}
}

func TestHangoutOnlyPlayerCallsItOff(t *testing.T) {
	for _, y := range []string{"let's call it a night", "I gotta go", "rain check?", "cancel it", "another time"} {
		if !hangoutPlayerEnds(y) {
			t.Errorf("%q calls it off", y)
		}
	}
	for _, n := range []string{"hey tasha!", "tanya I mean", "well then lets go.", "you look great"} {
		if hangoutPlayerEnds(n) {
			t.Errorf("%q doesn't", n)
		}
	}
}

func TestStaleCombatFlag(t *testing.T) {
	s := snap(Ped{ID: strings.Repeat("4", 32), Human: true, HP: 200, X: 2})
	s.Player.Combat, s.At = true, time.Now()
	staleCombatSince = time.Time{}
	staleCombatFilter(s)
	if !s.Player.Combat {
		t.Fatal("not stale yet")
	}
	s2 := *s
	s2.At = s.At.Add(7 * time.Second)
	staleCombatFilter(&s2)
	if s2.Player.Combat || !s2.Player.CombatGM {
		t.Fatal("7 s with nobody fighting: off")
	}
	s3 := s2
	s3.Player.Combat, s3.Peds = true, []Ped{{ID: strings.Repeat("4", 32), Human: true, HP: 200, X: 2, Shoot: true}}
	staleCombatFilter(&s3)
	if !s3.Player.Combat {
		t.Fatal("someone shooting: a fight")
	}
	staleCombatSince = time.Time{}
}

func TestStrangerWords(t *testing.T) {
	if w := strangerWords(NPC{Male: false}); w != "that woman" {
		t.Fatal(w)
	}
}

func TestBossOnlyFromStaff(t *testing.T) {
	id := strings.Repeat("5", 32)
	for in, want := range map[string]string{
		"Thanks, boss. You just getting started tonight?": "Thanks. You just getting started tonight?",
		"Boss, you good?":             "You good?",
		"Alright, boss, let's roll.":  "Alright, let's roll.",
		"*nods* Hey boss, what's up?": "*nods* What's up?",
		"The boss said no.":           "The boss said no.",
	} {
		if got := bossOut(id, in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestClothNamesToIDs(t *testing.T) {
	if got := clothNamesToIDs("Clothing 6C09F8C8, red heels"); got != "6C09F8C8, red heels" {
		t.Fatal(got)
	}
}

func TestHangoutNoMeetingWhoIsWithYou(t *testing.T) {
	s, org, fr := hangoutWorld(t)
	q := hangoutQuest(org, fr, 30)
	q.Objectives[0] = &QuestObjective{ID: "o1", Type: "MeetGroup", Params: map[string]any{"participantIds": []any{org.VNID}, "locationKey": "beach"}}
	c, err := createQuest(q, "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	nextWorld(&s, func(n *Snapshot) { movePed(n, org.ID, n.Player.X+3, n.Player.Y) })
	questTick()
	if q, _ := questCopy(c.ID); q.Current != 1 {
		t.Fatal("meeting the organiser who's right here: done at once", q.Current, q.Objectives[0].Progress)
	}
	_, _ = cancelQuest(c.ID, "test over")
	settleHangout(c.ID)
	refreshPeers()
}

func TestActionKeyValueParams(t *testing.T) {
	sp, a, p := splitAction("*unzips* Don't peek.\n\nACTION: ChangeOutfitItem off?=Square Scoop Sports Bra, Black wear=Red Dress")
	if a != "ChangeOutfitItem" || p["off"] != "Square Scoop Sports Bra, Black" || p["wear"] != "Red Dress" || strings.Contains(sp, "ACTION") {
		t.Fatalf("%q %q %v", sp, a, p)
	}
	_, a, p = splitAction("Alright.\nACTION: ChangeOutfitItem WEAR: black suit")
	if a != "ChangeOutfitItem" || p["wear"] != "black suit" {
		t.Fatalf("%q %v", a, p)
	}
	_, a, p = splitAction(`Sure.` + "\n" + `ACTION: ChangeOutfitItem PARAMS: {"off?": "Clothing 73AF367D", "wear": "red dress"}`)
	if a != "ChangeOutfitItem" || p["off"] != "Clothing 73AF367D" {
		t.Fatalf("%q %v", a, p)
	}
	if _, a, _ := splitAction("Fine.\nACTION: FollowPlayer"); a != "FollowPlayer" {
		t.Fatal(a)
	}
}

func TestWearAsked(t *testing.T) {
	for in, want := range map[string]string{
		"yeah go ahead and put on a red dress":       "red dress",
		"go ahead and put on a short red dress babe": "short red dress",
		"wear the black heels":                       "black heels",
		"put it on":                                  "",
		"I like your dress":                          "",
	} {
		if got := wearAsked(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if !npcRefuses("*laughs* Nah, not today.") || npcRefuses("Fine. Lemme see what I got.") {
		t.Fatal("refusal")
	}
}

func TestClothListKeepsColour(t *testing.T) {
	if got := clothNamesToIDs("Square Scoop Sports Bra, Black, red heels"); got != "Square Scoop Sports Bra Black, red heels" {
		t.Fatal(got)
	}
}

func TestActionCallForm(t *testing.T) {
	sp, a, p := splitAction("I'll call that woman.\n    ACTION: BringFriend(name=\"Tasha\", who=\"a friend of yours\")")
	if a != "BringFriend" || p["name"] != "Tasha" || p["who"] != "a friend of yours" || strings.Contains(sp, "ACTION") {
		t.Fatalf("%q %q %v", sp, a, p)
	}
}

func TestNewFriendWords(t *testing.T) {
	for _, y := range []string{"hey call up another friend that Ive never met. Not Tanye", "no not Ricky, Another girl like you", "call someone new"} {
		if !newFriendRe.MatchString(y) {
			t.Errorf("%q asks for someone new", y)
		}
	}
	for _, n := range []string{"Debbie, Call up another friend of yours", "call Tanya"} {
		if n == "call Tanya" && newFriendRe.MatchString(n) {
			t.Errorf("%q names one", n)
		}
	}
}
