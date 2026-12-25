package main

import (
	"strings"
	"testing"
	"time"
)

// (2.2.41) hangouts: plans, the five-step limit, time together that pauses, no money, rewards once.

func hangoutWorld(t *testing.T) (*Snapshot, NPC, NPC) {
	t.Helper()
	s, org := questTestWorld(t)
	f := Ped{ID: strings.Repeat("8", 32), Human: true, HP: 200, X: 900, Y: 900, MK: "8888888888888888"}
	nextWorld(&s, func(n *Snapshot) { n.Peds = append(n.Peds, f) })
	observeNPCs(s)
	if _, err := persistNPC(f.ID, "a friend"); err != nil {
		t.Fatal(err)
	}
	return s, org, npcSnapshot(f.ID)
}

func hangoutQuest(org, friend NPC, mins float64) *Quest {
	return &Quest{Title: "Beach afternoon", GiverID: org.VNID, Summary: "the beach together",
		Locations: map[string]*QuestLocation{"beach": {X: 400, Y: 400, Label: "Ocean Beach"}},
		Objectives: []*QuestObjective{
			{ID: "o1", Type: "CollectParticipants", Params: map[string]any{"participantIds": []any{friend.VNID}, "radius": 10.0}},
			{ID: "o2", Type: "SpendTimeTogether", Params: map[string]any{"locationKey": "beach", "durationGameMinutes": mins, "radius": 40.0, "activity": "beach"}},
		},
		Category: "hangout", Casual: true,
		Hangout: &HangoutInfo{Organizer: org.Key, Initiator: "player", Participants: []string{friend.Key}, Tier: "outing",
			Present: map[string]int{}, Rewarded: map[string]string{}, Names: map[string]string{}}}
}

// nextWorld: a new snapshot with the change (the game sends new ones; the old one may still be read elsewhere).
func nextWorld(s **Snapshot, f func(n *Snapshot)) {
	n := **s
	n.Peds = append([]Ped(nil), (*s).Peds...)
	f(&n)
	*s = &n
	setWorld(&n)
}

func movePed(s *Snapshot, id string, x, y float64) {
	for i := range s.Peds {
		if s.Peds[i].ID == id {
			s.Peds[i].X, s.Peds[i].Y = x, y
		}
	}
}

func TestHangoutPlanProposedThenLatest(t *testing.T) {
	_, org := questTestWorld(t)
	p := newHangoutPlan(org, "Let's hit the beach for a couple hours, then smoothies.", "beach", "", nil)
	if lp := latestPlan(org.Key); lp == nil || lp.ID != p.ID || lp.Status != "proposed" {
		t.Fatalf("a proposed plan is kept until agreed: %+v", lp)
	}
	if !hangoutYesRe.MatchString("sounds good, let's do it") || hangoutYesRe.MatchString("hey what's up") {
		t.Fatal("agreement is read from the words; a greeting isn't a yes")
	}
	if !hangoutNoRe.MatchString("nah, not today") {
		t.Fatal("no is read from the words")
	}
	hgMu.Lock()
	p.Status = "cancelled"
	hgMu.Unlock()
	if latestPlan(org.Key) != nil {
		t.Fatal("a cancelled plan isn't offered again")
	}
}

func TestHangoutFiveStepLimit(t *testing.T) {
	_, org, fr := hangoutWorld(t)
	q := hangoutQuest(org, fr, 60)
	for len(q.Objectives) < 6 {
		q.Objectives = append(q.Objectives, &QuestObjective{ID: "x" + string(rune('a'+len(q.Objectives))), Type: "GoToLocation", Params: map[string]any{"locationKey": "beach", "radius": 25.0}})
	}
	if _, err := createQuest(q, "test"); err == nil || !strings.Contains(err.Error(), "at most 5") {
		t.Fatal("six steps one after the other must be refused:", err)
	}
	// any quest, not just hangouts
	nq := newTestQuest(org, 0)
	for len(nq.Objectives) < 6 {
		nq.Objectives = append(nq.Objectives, &QuestObjective{Type: "WaitForDuration", Params: map[string]any{"minutes": 1.0}})
	}
	if _, err := createQuest(nq, "test"); err == nil {
		t.Fatal("six steps in a normal quest must be refused too")
	}
	// branches can hold more in all, as long as no way through is longer than five
	b := &Quest{Objectives: []*QuestObjective{
		{ID: "d", Type: "MakeDecision", OnDecision: map[string]string{"a": "a1", "b": "b1"}},
		{ID: "a1"}, {ID: "a2"}, {ID: "a3", EndsQuest: true},
		{ID: "b1"}, {ID: "b2"}, {ID: "b3", EndsQuest: true},
	}}
	b.Objectives[1].OnSuccess, b.Objectives[2].OnSuccess = "a2", "a3"
	b.Objectives[4].OnSuccess, b.Objectives[5].OnSuccess = "b2", "b3"
	if n := questPathLen(b); n != 4 {
		t.Fatalf("decision + three steps on either branch is a path of 4, got %d", n)
	}
	if checkBlocks([]string{"GoToLocation"}) != nil {
		t.Fatal("one part is enough for the mission maker")
	}
}

func TestHangoutTimeAccumulatesAndPauses(t *testing.T) {
	s, org, fr := hangoutWorld(t)
	c, err := createQuest(hangoutQuest(org, fr, 30), "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	if q, _ := questCopy(c.ID); q.Status != QInProgress || q.Rewards.Money != 0 {
		t.Fatal("agreed in person: in progress, and no money", q.Status, q.Rewards.Money)
	}
	// pick the friend up
	nextWorld(&s, func(n *Snapshot) { movePed(n, fr.ID, n.Player.X+3, n.Player.Y) })
	questTick()
	if q, _ := questCopy(c.ID); q.Current != 1 {
		t.Fatal("friend collected: on to the time together", q.Current, q.Objectives[0].Progress)
	}
	// everyone at the beach for 10 game minutes
	nextWorld(&s, func(n *Snapshot) {
		n.Player.X, n.Player.Y = 400, 400
		movePed(n, fr.ID, 402, 400)
		movePed(n, org.ID, 398, 400)
	})
	questTick()
	nextWorld(&s, func(n *Snapshot) { n.Clock.M += 10 })
	questTick()
	q, _ := questCopy(c.ID)
	if acc := pNum(q.Objectives[1], "accumulated", 0); acc != 10 {
		t.Fatalf("10 minutes together counted, got %v", acc)
	}
	// the friend wanders off: paused
	nextWorld(&s, func(n *Snapshot) { movePed(n, fr.ID, 900, 900); n.Clock.M += 10 })
	questTick()
	q, _ = questCopy(c.ID)
	if acc := pNum(q.Objectives[1], "accumulated", 0); acc != 10 || !strings.Contains(q.Objectives[1].Progress, "paused") {
		t.Fatalf("someone missing: paused at 10, got %v (%s)", acc, q.Objectives[1].Progress)
	}
	// a time skip (sleep): not counted
	nextWorld(&s, func(n *Snapshot) { movePed(n, fr.ID, 402, 400); n.Clock.M += 240 })
	questTick()
	if q, _ = questCopy(c.ID); pNum(q.Objectives[1], "accumulated", 0) != 10 {
		t.Fatal("a skip of hours isn't time together")
	}
	for i := 0; i < 3 && q.Status == QInProgress; i++ {
		nextWorld(&s, func(n *Snapshot) { n.Clock.M += 10 })
		questTick()
		q, _ = questCopy(c.ID)
	}
	if q.Status != QCompleted {
		t.Fatal("30 minutes together: done, got", q.Status, q.Objectives[1].Progress)
	}
	if q.Hangout.Present[fr.Key] < 30 || q.Hangout.Present[org.Key] < 30 {
		t.Fatalf("time really spent is kept per person: %+v", q.Hangout.Present)
	}
	for i := 0; i < 50; i++ { // the completion rewards them (through the quest's own completion)
		if q, _ = questCopy(c.ID); q.Hangout.Ended != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if q.Hangout.Ended != "completed" || len(q.Hangout.Rewarded) == 0 {
		t.Fatalf("completing the hangout rewards the people there: %q %+v", q.Hangout.Ended, q.Hangout.Rewarded)
	}
}

func TestHangoutRewardsOnceNoCash(t *testing.T) {
	_, org, fr := hangoutWorld(t)
	before := pocketCash(org.Key)
	q := hangoutQuest(org, fr, 30)
	c, err := createQuest(q, "hangout")
	if err != nil {
		t.Fatal(err)
	}
	questMu.Lock()
	live := questByID[c.ID]
	live.Hangout.Present[org.Key], live.Hangout.Present[fr.Key] = 60, 60
	for _, o := range live.Objectives {
		o.Status = ObjCompleted
	}
	cq := copyQuest(live)
	questMu.Unlock()
	sxMu.Lock()
	n0 := len(sxList)
	sxMu.Unlock()
	hangoutEnded(cq, true)
	got, _ := questCopy(c.ID)
	if len(got.Hangout.Rewarded) != 2 || got.Hangout.Ended != "completed" {
		t.Fatalf("both people there are rewarded, once: %+v", got.Hangout.Rewarded)
	}
	hangoutEnded(cq, true) // again (a restart, a second event): nothing twice
	got, _ = questCopy(c.ID)
	if len(got.Hangout.Rewarded) != 0 {
		t.Fatalf("rewards are once per quest and person: %+v", got.Hangout.Rewarded)
	}
	sxMu.Lock()
	n1 := len(sxList)
	sxMu.Unlock()
	if pocketCash(org.Key) != before {
		t.Fatal("a hangout never moves money")
	}
	if n1-n0 < 2 || n1-n0 > 4 {
		t.Fatalf("one shared experience for each person there (not one per step), got %d", n1-n0)
	}
	// never there: nothing
	q2 := hangoutQuest(org, fr, 30)
	c2, _ := createQuest(q2, "hangout")
	cq2, _ := questCopy(c2.ID)
	cq2.Hangout.Present = map[string]int{}
	hangoutEnded(cq2, false)
	if g, _ := questCopy(c2.ID); len(g.Hangout.Rewarded) != 0 {
		t.Fatal("ended early with no time together: no reward", g.Hangout.Rewarded)
	}
}

func TestHangoutInviteScalesWithRelationship(t *testing.T) {
	if hangoutInviteChance("Stranger", false) != 0 || hangoutInviteChance("Hostile", false) != 0 {
		t.Fatal("strangers and enemies never invite you")
	}
	if !(hangoutInviteChance("Close Friend", false) > hangoutInviteChance("Friend", false) && hangoutInviteChance("Friend", false) > hangoutInviteChance("Acquaintance", false)) {
		t.Fatal("closer friends ask more often")
	}
}

func TestHangoutStepsOnlyInHangouts(t *testing.T) {
	if h := objHandlers["SpendTimeTogether"]; h == nil || !h.Hangout {
		t.Fatal("SpendTimeTogether is a hangout step")
	}
	for _, x := range []string{"CollectParticipants", "MeetGroup", "PurchaseRefreshments", "DropOffParticipants"} {
		if objHandlers[x] == nil {
			t.Fatal(x, "missing")
		}
	}
	if hangoutTierKind("celebration") != "hangout_celebration" || hangoutTierKind("bogus") != "hangout_outing" {
		t.Fatal("tier to ledger kind")
	}
}
