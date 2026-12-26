package main

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 10: the outcomes shown are the plan's, validated, plus the ones every visit really has; nothing invented
func TestBizOutcomesFromPlan(t *testing.T) {
	p := bizPick{IfYes: "he pays $12,000 and they leave", IfNo: "they torch the backroom", IfNoDo: "attack", Amount: 12000, Payer: "player",
		Outcomes: []bizOutcome{
			{ID: "negotiate", Label: "Haggle", Description: "they consider a smaller tribute"},
			{ID: "accept", Description: "a payment deal is set and they leave", Money: "you pay $12,000"},
			{ID: "fly_to_moon", Description: "not a branch the visit can carry out"},
			{ID: "refuse", Description: ""}, // empty: the default one is used
		}}
	out := bizOutcomesOf(p)
	var ids []string
	for _, o := range out {
		ids = append(ids, o.ID)
	}
	if strings.Join(ids, ",") != "accept,refuse,negotiate,end" {
		t.Fatalf("outcomes: %v", ids)
	}
	if out[0].Description != "a payment deal is set and they leave" || out[1].Description != "they torch the backroom" {
		t.Fatalf("%+v", out)
	}
	if out[2].Ends {
		t.Fatal("negotiating doesn't end the visit")
	}
	if !strings.Contains(out[3].Description, "refusal") {
		t.Fatalf("a crew that came to shake him down takes being sent off as a no: %q", out[3].Description)
	}
	// no plan outcomes: the two endings and sending them off
	if o := bizOutcomesOf(bizPick{IfYes: "they film there", IfNo: "they leave"}); len(o) != 3 {
		t.Fatalf("%+v", o)
	}
}

// 11-15: what the player's words decide; a greeting or silence decides nothing
func TestBizPlayerChoice(t *testing.T) {
	cases := map[string]string{
		"hey":                                    "",
		"HELLO":                                  "",
		"what's up":                              "",
		"":                                       "",
		"who sent you?":                          "",
		"deal":                                   "accept",
		"fine, I'll pay":                         "accept",
		"fuck off, I'm not paying":               "refuse",
		"how about 5 grand instead":              "negotiate",
		"that's too much, meet me in the middle": "negotiate",
		"let me think about it":                  "end",
		"alright alright, fine. Lets do it. I agree to $5000": "accept",
		"yeah sure. here's the keys *gives the keys*":         "accept",
		"ok, what do you want?":                               "",
		"no, not interested":                                  "refuse",
		"come back tomorrow":                                  "end",
	}
	for said, want := range cases {
		if got := bizPlayerChoice(said); got != want {
			t.Errorf("%q: %q, want %q", said, got, want)
		}
	}
}

// 19: Arrived only when the leader is really here (within talking distance), not when they were made
func TestBizArrivedNeedsPresence(t *testing.T) {
	lead := pid('L')
	ev := &bizEvent{Leader: lead, IDs: []string{lead}, Target: "player", Life: newBizLife(), Result: new(atomic.Int32)}
	ev.Life.stage("Visitors Approaching")
	s := rcptWorld(t, Ped{ID: lead, Human: true, HP: 200, X: 30})
	if bizArrivedCheck(ev, s) || ev.Life.has("Arrived") {
		t.Fatal("arrived 30 m away")
	}
	s = rcptWorld(t, Ped{ID: lead, Human: true, HP: 200, X: 3})
	if !bizArrivedCheck(ev, s) || ev.Life.cur() != "Arrived" {
		t.Fatalf("not arrived 3 m away: %s", ev.Life.cur())
	}
	// gone: never arrived
	ev2 := &bizEvent{Leader: pid('G'), Target: "player", Life: newBizLife()}
	if bizArrivedCheck(ev2, s) {
		t.Fatal("arrived without being in the game")
	}
}

// 20: In Conversation once the opening was really said, not when it was queued
func TestBizConversationNeedsDelivery(t *testing.T) {
	lead := pid('C')
	rcptWorld(t, Ped{ID: lead, Human: true, HP: 200, X: 2})
	registerIntent(convIntent{Live: lead, Target: "player", Opening: "(say it)", Source: "business", Reason: "tribute", Required: true})
	defer endIntent(lead, "cancelled", "test")
	ev := &bizEvent{Leader: lead, Life: newBizLife()}
	bizConversationCheck(ev)
	if ev.Life.has("In Conversation") {
		t.Fatal("in conversation before the opening was said")
	}
	intentMu.Lock()
	if c := intents[intentKeyOf(lead)]; c != nil {
		c.DeliveredAt = time.Now()
	}
	intentMu.Unlock()
	bizConversationCheck(ev)
	if !ev.Life.has("In Conversation") || ev.Life.cur() != "Awaiting Player Decision" {
		t.Fatalf("%s", ev.Life.cur())
	}
}

// 15: a greeting never counts as agreeing
func TestBizGreetingDoesNotDecide(t *testing.T) {
	lead := pid('J')
	rcptWorld(t, Ped{ID: lead, Human: true, HP: 200, X: 2})
	ev := &bizEvent{Leader: lead, Result: new(atomic.Int32)}
	notePlayerLineTo(lead, "hey")
	if ok, _ := bizDecisionOK(ev, true, false); ok {
		t.Fatal("hey counted as yes")
	}
	if ok, _ := bizDecisionOK(ev, false, false); ok {
		t.Fatal("hey counted as no")
	}
}

// sending them off: a crew takes it as a refusal; anyone else leaves without a decision
func TestBizEndTalk(t *testing.T) {
	ev := &bizEvent{Place: "Shop", Group: "two investors", IfNoDo: "leave", Result: new(atomic.Int32), Life: newBizLife()}
	bizEndTalk(ev, "test")
	if ev.Result.Load() != 3 || ev.Life.Selected != "end" {
		t.Fatalf("result %d selected %q", ev.Result.Load(), ev.Life.Selected)
	}
	if bizEndTalk(ev, "again") != "" {
		t.Fatal("twice")
	}
}
