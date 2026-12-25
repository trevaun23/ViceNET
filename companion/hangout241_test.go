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

// settleHangout: a finished hangout's rewards (and their events) are given in the background: wait for them, so their
// events don't reach the tests after this one.
func settleHangout(id string) {
	for i := 0; i < 100; i++ {
		if q, _ := questCopy(id); q.Hangout == nil || q.Hangout.Ended != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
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
	settleHangout(c.ID)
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
	time.Sleep(300 * time.Millisecond) // the reward events, given in the background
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

// ---- by text and from the dashboard

func planStatus(id string) string {
	hgMu.Lock()
	defer hgMu.Unlock()
	if p := hgPlans[id]; p != nil {
		return p.Status
	}
	return ""
}

func TestHangoutByTextRealLog(t *testing.T) {
	_, org := questTestWorld(t)
	hgMu.Lock()
	delete(hgPreYes, org.Key)
	hgMu.Unlock()
	// the 2.2.41 log: "make a plan for a hangout", she answered with MeetPlayer
	appendMsg(org.Key, PhoneMsg{From: "player", Text: "i want you to make a plan for a hangout for us.", Time: time.Now()})
	if !hangoutAskedByText(org.Key) {
		t.Fatal("asking for a hangout plan by text must count as asking")
	}
	ok := false
	for _, a := range eligiblePhoneActions(org) {
		ok = ok || a.Name == "PlanHangout"
	}
	if !ok {
		t.Fatal("PlanHangout must be a phone action for a contact")
	}
	// her first, vague idea: waits for a yes
	r := phonePlanHangout(org, map[string]string{"_reply": "Come by the site, we'll figure something out.", "_player": "i want you to make a plan for a hangout for us."})
	p1 := latestPlan(org.Key)
	if p1 == nil || !strings.Contains(r, "waiting") || !p1.Phone {
		t.Fatalf("a texted idea waits on the player's yes: %q %+v", r, p1)
	}
	// "just come up with something in the meantime. Ill say yes to it." agrees to the NEXT plan, not this one
	hangoutHeardKey(org.Key, "just come up with something in the meantime. Ill say yes to it.")
	if !hangoutPreAgreed(org.Key) || planStatus(p1.ID) != "proposed" {
		t.Fatal("agreeing in advance is remembered, and doesn't start the vague plan", planStatus(p1.ID))
	}
	r = phonePlanHangout(org, map[string]string{"_reply": "How 'bout we meet at Lou's after I clock out? 5:30?", "place": "Lou's", "time": "5:30 PM", "activity": "food", "_player": "just come up with something in the meantime. Ill say yes to it."})
	if !strings.Contains(r, "planning") {
		t.Fatalf("agreed in advance: her plan starts being written at once, got %q", r)
	}
	if planStatus(p1.ID) != "cancelled" {
		t.Fatal("the vague idea is replaced", planStatus(p1.ID))
	}
	var p2 *hangoutPlan
	for i := 0; i < 50; i++ {
		hgMu.Lock()
		for _, p := range hgPlans {
			if p.Organizer == org.Key && p.When == "5:30 PM" {
				p2 = p
			}
		}
		st := ""
		if p2 != nil {
			st = p2.Status
		}
		hgMu.Unlock()
		if st != "" && st != "proposed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if p2 == nil || planStatus(p2.ID) == "proposed" {
		t.Fatal("the plan is being built")
	}
	if !strings.Contains(hangoutExtra(org, p2), "NOT together") {
		t.Fatal("a texted plan tells IntelEngine they meet up first")
	}
}

func TestHangoutYesByText(t *testing.T) {
	_, org := questTestWorld(t)
	hgMu.Lock()
	delete(hgPreYes, org.Key)
	hgMu.Unlock()
	phonePlanHangout(org, map[string]string{"_reply": "Beach at noon?", "_player": "wanna hang out"})
	p := latestPlan(org.Key)
	time.Sleep(400 * time.Millisecond)
	hangoutHeardKey(org.Key, "ill let you know")
	if planStatus(p.ID) != "proposed" {
		t.Fatal("not an answer: still proposed")
	}
	hangoutHeardKey(org.Key, "sounds good")
	for i := 0; i < 50 && planStatus(p.ID) == "proposed"; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if planStatus(p.ID) == "proposed" {
		t.Fatal("yes by text starts it")
	}
}

func TestHangoutTemplatesAndDashboard(t *testing.T) {
	_, org := questTestWorld(t)
	if err := checkHangoutTemplates(); err != nil {
		t.Fatal(err)
	}
	if _, err := planHangoutFromDashboard(org.VNID, "nope", "", "", "start", nil); err == nil {
		t.Fatal("an unknown template is refused")
	}
	if _, err := planHangoutFromDashboard("vn-99999", "", "", "", "start", nil); err == nil {
		t.Fatal("an unknown person is refused")
	}
	p, err := planHangoutFromDashboard(org.VNID, "beach_day", "", "", "start", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Template != "beach_day" || p.Activity != "beach" {
		t.Fatalf("the template shapes the plan: %+v", p)
	}
	if !strings.Contains(hangoutExtra(org, p), "exactly these steps") {
		t.Fatal("the template's steps go to IntelEngine")
	}
}

func TestHangoutAgreementWords(t *testing.T) {
	for _, y := range []string{"lets make it a hangout", "sounds good", "let's do it", "go for it"} {
		if !hangoutYesRe.MatchString(y) {
			t.Errorf("%q is a yes", y)
		}
	}
	for _, n := range []string{"nah", "not today", "maybe later", ""} {
		if !hangoutSaysNo(n) {
			t.Errorf("%q is a no", n)
		}
	}
	if hangoutSaysNo("lets make it a hangout") {
		t.Error("a yes isn't a no")
	}
}

func TestNoWhisperInCar(t *testing.T) {
	cfgMu.Lock()
	old := cfg
	c := *cfg
	c.CompanionStealth = true
	cfg = &c
	cfgMu.Unlock()
	t.Cleanup(func() { cfgMu.Lock(); cfg = old; cfgMu.Unlock() })
	p := Ped{ID: strings.Repeat("9", 32), Human: true, HP: 200, X: 1, Follower: true, Veh: true}
	s := snap(p)
	s.Player.Stealth, s.Player.Veh = true, true
	setWorld(s)
	observeNPCs(s)
	withNPC(p.ID, func(n *NPC) { n.Following = true })
	if !speakerInVehicle(p.ID) {
		t.Fatal("in the car")
	}
	if stealthWhisper(p.ID) {
		t.Fatal("no stealth whisper in a car")
	}
	if len(stealthNote(npcSnapshot(p.ID))) != 0 {
		t.Fatal("no 'you whisper' note in a car")
	}
	p.Veh = false
	s2 := snap(p)
	s2.Player.Stealth = true
	setWorld(s2)
	if isCompanionID(p.ID) && !stealthWhisper(p.ID) {
		t.Fatal("on foot, sneaking: still a whisper")
	}
}

// (2.2.42; here, not in bizvisit241_test.go: framework_test.go expects to persist the first person) a visitor you don't have the number of still gets the visit's quest (nothing is texted)
func TestBizQuestWithoutNumber(t *testing.T) {
	_, n := questTestWorld(t)
	_ = removeContact(n.Key)
	q := newTestQuest(n, 0)
	q.Source = encounterSource + ":business"
	if _, err := createQuest(q, q.Source); err != nil {
		t.Fatal("a visit's quest needs no number:", err)
	}
	q2 := newTestQuest(n, 0)
	if _, err := createQuest(q2, "test"); err == nil {
		t.Fatal("a texted job still needs their number")
	}
}

// ---- 2.2.42: the purchase step, the places that fit what they said, the marker

func TestHangoutRefreshmentsAnyWay(t *testing.T) {
	s, org, fr := hangoutWorld(t)
	q := hangoutQuest(org, fr, 30)
	q.Objectives = []*QuestObjective{
		{ID: "o1", Type: "GoToLocation", Params: map[string]any{"locationKey": "beach", "radius": 25.0}},
		{ID: "o2", Type: "PurchaseRefreshments", Params: map[string]any{"locationKey": "beach", "radius": 20.0}},
	}
	c, err := createQuest(q, "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	if got, _ := questCopy(c.ID); !got.Tracked {
		t.Fatal("a hangout is tracked from the start (its waypoint and route)")
	}
	// next door (90 m off the spot, past the plan's 20 m): the game sees you out for food with them there
	nextWorld(&s, func(n *Snapshot) { n.Player.X, n.Player.Y = 490, 400 })
	notePurchase(Event{Type: "activity_recognized", Originator: "player", Text: "Jason is out for food with Whitney White at Maximo Grill", X: 490, Y: 400})
	nextWorld(&s, func(n *Snapshot) { n.Player.X, n.Player.Y = 405, 400 })
	questTick() // at the place: the drive's done
	questTick() // the food, seen before this step came up, counts
	got, _ := questCopy(c.ID)
	if got.Status != QCompleted {
		t.Fatalf("eating next door during the outing counts for the refreshments: %s %s", got.Status, got.Objectives[1].Progress)
	}
	settleHangout(c.ID)
}

func TestHangoutGiftCounts(t *testing.T) {
	_, org, fr := hangoutWorld(t)
	q := hangoutQuest(org, fr, 30)
	q.Objectives = []*QuestObjective{{ID: "o1", Type: "PurchaseRefreshments", Params: map[string]any{"locationKey": "beach"}}}
	c, err := createQuest(q, "hangout")
	if err != nil {
		t.Fatal(err)
	}
	startHangoutQuest(c.ID)
	notePurchase(Event{Type: "item_given", Originator: "player", Target: "vn:" + org.VNID, Text: "Jason gave Cheeseburguer to them", X: 430, Y: 410})
	questTick()
	if got, _ := questCopy(c.ID); got.Status != QCompleted {
		t.Fatal("handing someone on the outing something near the place counts", got.Objectives[0].Progress)
	}
	settleHangout(c.ID)
	// someone not on the outing: nothing
	before := len(buys)
	notePurchase(Event{Type: "item_given", Originator: "player", Target: "vn-99999", Text: "Jason gave a soda to a stranger"})
	if len(buys) != before {
		t.Fatal("a gift to someone not on the outing isn't the outing's food")
	}
}

func TestHangoutPlacesWhereTheySaid(t *testing.T) {
	_, org := questTestWorld(t)
	ps := []Place{
		{Name: "Burger Shot - Downtown", District: "Downtown", Category: "Shops", X: 100, Y: 100},
		{Name: "Taqueria El Sol", District: "Little Haiti", Category: "Food & Drink", X: 3000, Y: 3000},
		{Name: "Haiti Hardware", District: "Little Haiti", Category: "Shops", X: 3010, Y: 3000},
		{Name: "Bar Uno", District: "Downtown", Category: "Nightlife", X: 120, Y: 100},
	}
	p := &hangoutPlan{Text: "We could hit that new taco spot in Little Haiti, the one open 'til three.", Activity: "tacos", Organizer: org.Key}
	area, list, kinds := hangoutPlacesIn(ps, org, p)
	if area != "Little Haiti" || len(list) == 0 || list[0].Name != "Taqueria El Sol" || indexOf(kinds, "food") < 0 {
		t.Fatalf("the taco place in Little Haiti comes first: %q %v %v", area, list, kinds)
	}
	for _, pl := range list {
		if pl.Name == "Haiti Hardware" {
			t.Fatal("a hardware store isn't a taco spot")
		}
	}
	q := &Quest{Locations: map[string]*QuestLocation{"x": {Place: "Burger Shot - Downtown"}}}
	if err := hangoutPlaceCheckIn(ps, org, p, q); err == nil {
		t.Fatal("Burger Shot downtown for a taco spot in Little Haiti is refused (written again)")
	}
	q.Locations["x"].Place = "Taqueria El Sol"
	if err := hangoutPlaceCheckIn(ps, org, p, q); err != nil {
		t.Fatal(err)
	}
}
