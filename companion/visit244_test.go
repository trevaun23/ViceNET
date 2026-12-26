package main

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// (2.2.44) business visits: the stages follow what was really said, by any of them; a decision waits until you've
// heard what they want; a visit decided early carries its quest to the right branch.

func bizTestVisit(t *testing.T) (*bizEvent, string, string, Quest) {
	t.Helper()
	s, n := questTestWorld(t)
	mate := strings.Repeat("7", 32)
	nextWorld(&s, func(w *Snapshot) {
		w.Peds = append(w.Peds, Ped{ID: mate, Human: true, HP: 200, X: 3, Y: 0, MK: "7777777777777777"})
	})
	observeNPCs(s)
	ev := &bizEvent{Leader: n.ID, IDs: []string{n.ID, mate}, Target: "player", Place: "Arrow Gas Station", Group: "three men from Jin Cruz's crew",
		Purpose: "to collect a payback tribute for Jin Cruz", Amount: 2000, Payer: "player", IfYes: "they take the cash and leave", IfNo: "they smash the pump",
		Result: new(atomic.Int32), Life: newBizLife(), At: time.Now()}
	bizLive.Store(n.ID, ev)
	bizLive.Store(mate, ev)
	t.Cleanup(func() { bizLive.Delete(n.ID); bizLive.Delete(mate) })
	createBizQuest(ev, bizPick{Group: ev.Group, Purpose: ev.Purpose, IfYes: ev.IfYes, IfNo: ev.IfNo})
	q, ok := questCopy(ev.QuestID)
	if !ok {
		t.Fatal("no quest for the visit")
	}
	return ev, n.ID, mate, q
}

func TestBizStagesFromAnyOfThem(t *testing.T) {
	ev, _, mate, q := bizTestVisit(t)
	if o := q.Objectives[1]; o.Type != "BusinessVisitStage" || pStr(o, "stage") != "hear" {
		t.Fatalf("hearing them out is a visit stage now, not a topic check on one ID: %s %v", o.Type, o.Params)
	}
	// a decision before they've said what they want stands for nothing, even said plainly
	notePlayerLineTo(mate, "fine, I'll pay")
	if ok, why := bizDecisionOK(ev, true, true); ok || !strings.Contains(why, "what they want") {
		t.Fatalf("agreeing before hearing them out is held: %v %q", ok, why)
	}
	// the one who isn't the leader says it; you answer them
	bizNoteDialogue(Event{Type: "dialogue", Originator: mate, Target: "player", Text: "Two grand for Jin, now."})
	questTick()
	if c, _ := questCopy(q.ID); c.Current != 1 {
		t.Fatalf("they said it (any of them): on to hearing them out, got step %d", c.Current)
	}
	questTick()
	if c, _ := questCopy(q.ID); c.Current != 1 {
		t.Fatal("not heard out until you answer")
	}
	time.Sleep(5 * time.Millisecond)
	bizNoteDialogue(Event{Type: "dialogue_player", Originator: "player", Target: mate, Text: "who has he beaten up for me?"})
	questTick()
	if c, _ := questCopy(q.ID); c.Current != 2 {
		t.Fatalf("you answered one of them: heard out, on to the decision, got step %d", c.Current)
	}
	notePlayerLineTo(mate, "fine, I'll pay")
	if ok, _ := bizDecisionOK(ev, true, false); !ok {
		t.Fatal("a yes to any of the group counts once they've said what they want")
	}
}

func TestBizDecidedEarlyQuestCatchesUp(t *testing.T) {
	ev, _, _, q := bizTestVisit(t)
	ev.Result.Store(1) // agreed straight away (the log: paid while the quest was still at the first step)
	for i := 0; i < 6; i++ {
		questTick()
	}
	c, _ := questCopy(q.ID)
	var at []string
	for _, o := range c.Objectives {
		at = append(at, o.ID+":"+string(o.Status))
	}
	if c.Status != QCompleted && c.cur() != nil && c.cur().ID != "outcome_yes" && c.cur().ID != "depart" {
		t.Fatalf("the quest follows the visit to its yes branch: %v", at)
	}
	for _, o := range c.Objectives {
		if o.ID == "decide" && pStr(o, "chosen") != "accept" {
			t.Fatalf("the decision is the visit's: %q", pStr(o, "chosen"))
		}
		if o.ID == "outcome_no" && o.Status == ObjCompleted {
			t.Fatal("not the no branch")
		}
	}
}

func TestBizVisitorKnowsWhoTheyCameFor(t *testing.T) {
	ev, lead, _, _ := bizTestVisit(t)
	_ = ev
	// someone named Jin Cruz exists in ViceNet and the visitor never met him
	j := Ped{ID: strings.Repeat("6", 32), Human: true, HP: 200, X: 5, MK: "6666666666666666"}
	s := currentWorld()
	nextWorld(&s, func(w *Snapshot) { w.Peds = append(w.Peds, j) })
	observeNPCs(s)
	if _, err := persistNPC(j.ID, "test"); err != nil {
		t.Fatal(err)
	}
	withNPC(relKey(j.ID), func(n *NPC) { n.Name, n.First, n.Last, n.Male = "Jin Cruz", "Jin", "Cruz", true })
	out := naturalizeRefs(lead, "player", "I'm here for Jin Cruz. Pay up.", true)
	if !strings.Contains(out, "Jin Cruz") {
		t.Fatalf("a visitor from Jin Cruz's crew knows his name: %q", out)
	}
}

func TestNoMeetupDuringHangout(t *testing.T) {
	_, org, fr := hangoutWorld(t)
	c, err := createQuest(hangoutQuest(org, fr, 60), "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	for _, a := range eligiblePhoneActions(org) {
		if hangoutNoMeet[a.Name] {
			t.Fatalf("%s offered by text while on a hangout with you", a.Name)
		}
	}
	if r := runPhoneAction(org, "MeetPlayer", map[string]string{"place": "Ocean Beach", "time": "now"}); r != "" {
		t.Fatalf("a meet-up mid-hangout is skipped: %q", r)
	}
	q, _ := questCopy(c.ID)
	if w := hangoutWhereEveryone(q, org); !strings.Contains(w, "isn't there yet") && !strings.Contains(w, "on the way") && !strings.Contains(w, "at ") {
		t.Fatalf("their note says where everyone really is: %q", w)
	}
	if w := hangoutWhereEveryone(q, org); !strings.Contains(w, "You ") || !strings.Contains(w, "you don't know more") {
		t.Fatalf("%q", w)
	}
	_, _ = cancelQuest(c.ID, "test")
	settleHangout(c.ID)
}

func TestHangoutStepsBringPeople(t *testing.T) {
	q := Quest{Hangout: &HangoutInfo{Organizer: "a", Participants: []string{"b"}}}
	for typ, want := range map[string]bool{"MeetGroup": true, "SpendTimeTogether": true, "PurchaseRefreshments": true, "CollectParticipants": false, "DropOffParticipants": false} {
		if got := hangoutBrings(q, &QuestObjective{Type: typ}); got != want {
			t.Errorf("%s: brings %v, want %v", typ, got, want)
		}
	}
	o := &QuestObjective{Type: "MeetGroup", Params: map[string]any{"locationKey": "x", "participantIds": []any{"vn-1", "vn-2"}}}
	if p := stepPeople(q, o); len(p) != 2 {
		t.Fatalf("MeetGroup's people: %v", p)
	}
}
