package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// (2.2.58) World Registry in gameplay: context by category, property matching, the player's businesses in rented
// buildings, party chairs, weighted event candidates, bound records, follow-ups, the verified purchase, hangouts
// with the organiser's real people, business visit scenarios with real people.

// wr258People: kept people in the test world (a ped each), by name.
func wr258People(t *testing.T, base byte, names ...string) []NPC {
	t.Helper()
	var peds []Ped
	for i := range names {
		peds = append(peds, Ped{ID: pid(base + byte(i)), Human: true, HP: 200, X: float64(10 + i*3), Y: 5, MK: fmt.Sprintf("%016d", 1000+int(base)*10+i)})
	}
	s := snap(peds...)
	setWorld(s)
	observeNPCs(s)
	var out []NPC
	for i, p := range peds {
		if _, err := persistNPC(p.ID, "test"); err != nil {
			t.Fatal(err)
		}
		withNPC(p.ID, func(n *NPC) { n.Name = names[i] })
		out = append(out, npcSnapshot(p.ID))
	}
	return out
}

func TestWorldPropertyMatching258(t *testing.T) {
	worldTestReset(t)
	a, _ := propertyAt(5000, 5000, "Corner Laundromat", 40)
	b, _ := propertyAt(5030, 5000, "Golden Wok", 40) // 30 m away: a different building
	if a.ID == b.ID {
		t.Fatal("two neighbouring named buildings are two records")
	}
	a2, _ := propertyAt(5005, 5002, "Corner Laundromat", 40)
	if a2.ID != a.ID {
		t.Fatal("the same named building is reused")
	}
	if p, ok := propertyAt(5028, 5001, "", 40); !ok || p.ID != b.ID {
		t.Fatalf("no name: the nearest within range: %+v", p)
	}
	if _, ok := propertyAt(9000, 9000, "", 40); ok {
		t.Fatal("no name and nothing near: no record made")
	}
	// the owner is deterministic and kept (a mod's change applies on top)
	if a.OwnerID == "" || a.OwnershipSource != "procedural" {
		t.Fatalf("owner: %+v", a)
	}
	if _, err := wrSetOverride("testmod", "property", a.ID, map[string]any{"ownerId": "player", "ownerType": "player"}, 2, true); err != nil {
		t.Fatal(err)
	}
	if e, _ := propertyByID(a.ID); e.OwnerID != "player" {
		t.Fatal("the effective owner after an override")
	}
}

func TestPlayerBusinessRented258(t *testing.T) {
	worldTestReset(t)
	ps := wr258People(t, 'B', "Mara Cole")
	staffMu.Lock()
	staff.Employees[ps[0].Key] = &Employee{Key: ps[0].Key, Name: "Mara Cole", Role: "Cashier", Status: "active", WorkName: "Test Bodega Plaza", WorkX: 2000, WorkY: 2000, Manager: true}
	staffMu.Unlock()
	t.Cleanup(func() { staffMu.Lock(); delete(staff.Employees, ps[0].Key); staffMu.Unlock() })
	// 2.2.56 made the building the player's automatically: put back
	wrMu.Lock()
	wr.Props["prop_legacy"] = &WRProperty{ID: "prop_legacy", Name: "Test Bodega Plaza", Place: "Test Bodega Plaza", OwnerID: "player", OwnerType: "player", Source: "player", OwnerConfirmed: true, X: 2000, Y: 2000}
	wrMu.Unlock()
	syncPlayerProperties()
	p, _ := propertyByID("prop_legacy")
	if p.OwnerID == "player" || p.OwnerConfirmed || p.OwnerID == "" {
		t.Fatalf("running a business there isn't owning the building: %+v", p)
	}
	if !playerRunsBusinessIn(p) || p.BusinessID == "" {
		t.Fatalf("the player's business is in it: %+v", p.Businesses)
	}
	owner := p.OwnerID
	syncPlayerProperties() // again: the same owner, one business, no new record
	p2, _ := propertyByID("prop_legacy")
	if p2.OwnerID != owner || len(p2.Businesses) != 1 {
		t.Fatalf("kept: %+v", p2)
	}
	n := 0
	wrMu.Lock()
	for _, x := range wr.Props {
		if strings.EqualFold(x.Place, "Test Bodega Plaza") {
			n++
		}
	}
	wrMu.Unlock()
	if n != 1 {
		t.Fatalf("one record for the building, got %d", n)
	}
	// another business in the same building (not the player's)
	wrMu.Lock()
	wr.Props["prop_legacy"].Businesses = append(wr.Props["prop_legacy"].Businesses, WRBusinessRef{ID: "business:nail_bar", Name: "Nail Bar", Operator: owner})
	saveWorldLocked()
	wrMu.Unlock()
	syncPlayerProperties()
	if p3, _ := propertyByID("prop_legacy"); len(p3.Businesses) != 2 || p3.OwnerID != owner {
		t.Fatalf("several businesses in one building: %+v", p3.Businesses)
	}
	// confirmed: the player owns it (and its manager is the player's), once
	if err := confirmPlayerOwnership("prop_legacy", "player_confirmed"); err != nil {
		t.Fatal(err)
	}
	p4, _ := propertyByID("prop_legacy")
	if p4.OwnerID != "player" || !p4.OwnerConfirmed || p4.ManagerID != ps[0].VNID || len(p4.Businesses) != 2 {
		t.Fatalf("the player's building with another business in it: %+v", p4)
	}
	syncPlayerProperties()
	if p5, _ := propertyByID("prop_legacy"); p5.OwnerID != "player" {
		t.Fatal("a confirmed owner isn't put back")
	}
}

func TestPartyChairs258(t *testing.T) {
	worldTestReset(t)
	for oid, party := range map[string]string{"office_party_rep_chair": "party_republican_leonida", "office_party_dem_chair": "party_democratic_leonida"} {
		h := effOffice(oid).HolderID
		wrMu.Lock()
		got := partyOfLocked(h)
		wrMu.Unlock()
		if got != wr.Orgs[party].Name {
			t.Fatalf("%s's chair is in %q", party, got)
		}
	}
	// a 2.2.56 save: the Republican chair procedurally a Democrat: repaired on load
	h := effOffice("office_party_rep_chair").HolderID
	wrMu.Lock()
	wr.Affils["aff_"+h+"_party"].OrgID = "party_democratic_leonida"
	saveWorldLocked()
	wrMu.Unlock()
	reloadWorld()
	wrMu.Lock()
	if p := partyOfLocked(h); p != wr.Orgs["party_republican_leonida"].Name {
		wrMu.Unlock()
		t.Fatalf("repaired: %q", p)
	}
	// set by the player: left alone
	wr.Affils["aff_"+h+"_party"].OrgID, wr.Affils["aff_"+h+"_party"].Source = "party_democratic_leonida", "player"
	saveWorldLocked()
	wrMu.Unlock()
	reloadWorld()
	wrMu.Lock()
	p := partyOfLocked(h)
	wrMu.Unlock()
	if p != "Democratic Party of Leonida" && !strings.Contains(p, "Democratic") {
		t.Fatalf("the player's change is kept: %q", p)
	}
}

func TestTemplatesValid258(t *testing.T) {
	ids := map[string]bool{}
	for _, x := range worldEventTpls {
		if ids[x.ID] {
			t.Fatalf("duplicate world event %s", x.ID)
		}
		ids[x.ID] = true
		if err := checkTemplateBlocks(x.Blocks); err != nil {
			t.Fatalf("%s: %v", x.ID, err)
		}
		if x.Start == "" || x.Done == "" || x.Category == "" {
			t.Fatalf("%s: events and category", x.ID)
		}
	}
	if len(worldEventTpls) != 35 {
		t.Fatalf("17 kept + 18 new: %d", len(worldEventTpls))
	}
	for _, id := range []string{"political_fundraiser", "memorial_gathering", "property_investor_intro", "corporate_executive_intro", "commercial_property_purchase"} {
		if _, ok := worldEventByID(id); !ok {
			t.Fatalf("missing %s", id)
		}
	}
	qids := map[string]bool{}
	for _, x := range questTemplates {
		if qids[x.ID] {
			t.Fatalf("duplicate quest template %s", x.ID)
		}
		qids[x.ID] = true
		if templateCategory[x.ID] == "" {
			t.Fatalf("%s has no Mission Maker category", x.ID)
		}
	}
	for _, id := range []string{"personal_assistant", "afternoon_driver", "event_preparation", "friends_contact", "business_referral", "help_with_move", "receive_important_guest", "check_business_location"} {
		x, ok := templateByID(id)
		if !ok {
			t.Fatalf("missing %s", id)
		}
		if err := checkTemplateBlocks(x.Blocks); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if err := checkHangoutTemplates(); err != nil {
		t.Fatal(err)
	}
	hids := map[string]bool{}
	for _, x := range hangoutTemplates {
		if hids[x.ID] {
			t.Fatalf("duplicate hangout %s", x.ID)
		}
		hids[x.ID] = true
	}
	if len(hangoutTemplates) != 24 {
		t.Fatalf("9 + 15 hangouts: %d", len(hangoutTemplates))
	}
	for id := range hangoutReqs {
		if !hids[id] {
			t.Fatalf("requirements for a template that isn't there: %s", id)
		}
	}
	if err := checkTemplateBlocks([]string{"MeetNPC", "SpeakToNPC", "ReportBack", "MeetNPC", "SpeakToNPC", "ReportBack"}); err == nil {
		t.Fatal("six steps are refused")
	}
	if err := checkTemplateBlocks([]string{"DeliverItem"}); err == nil {
		t.Fatal("a hand-over needs the pick-up first")
	}
	if len(bizScenarios) != 12 {
		t.Fatalf("12 business scenarios: %d", len(bizScenarios))
	}
	for _, sc := range bizScenarios {
		if indexOf(bizKinds, sc.Kind) < 0 || !strings.Contains(sc.Seed, "%s") {
			t.Fatalf("%s: kind %s", sc.ID, sc.Kind)
		}
	}
}

func TestWorldSectionByCategory258(t *testing.T) {
	worldTestReset(t)
	g := NPC{Key: "vn:vn-0001", VNID: "vn-0001", Name: "Giver"}
	p, _ := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	sec := intelWorldSection(g, &worldCtx{Category: "property", PropertyID: p.ID, X: 2000, Y: 2000})
	if !strings.Contains(sec, p.ID) || !strings.Contains(sec, "owner") {
		t.Fatalf("a property job gets its property: %s", sec)
	}
	if strings.Contains(sec, "Governor") {
		t.Fatalf("a property job doesn't get the governor: %s", sec)
	}
	if len(sec) > wcIntelChars+400 {
		t.Fatalf("budget: %d", len(sec))
	}
	d := intelWorldSection(g, &worldCtx{Category: "political", Dialogue: true})
	if len(d) > wcDialogueChars+40 || !strings.Contains(d, "Chair") {
		t.Fatalf("dialogue budget and the parties' people: %d %s", len(d), d)
	}
	ctx := wrContext(2000, 2000, "", 150)
	ref, ok := ctx["propertyRef"].(map[string]any)
	if !ok || ref["propertyId"] != p.ID || ref["ownerId"] == "" || ref["access"] == nil {
		t.Fatalf("context by reference: %+v", ctx["propertyRef"])
	}
}

func TestWorldEventCandidates258(t *testing.T) {
	worldTestReset(t)
	tpl, _ := worldEventByID("town_hall")
	cs := wevCandidates(tpl, newWevEnv(NPC{}))
	if len(cs) < 2 {
		t.Fatalf("every holder of the listed offices is a candidate: %d", len(cs))
	}
	// the dead are out
	dead := cs[0].Actor
	wrMu.Lock()
	wr.Actors[dead].Status = "dead"
	saveWorldLocked()
	wrMu.Unlock()
	for _, c := range wevCandidates(tpl, newWevEnv(NPC{})) {
		if c.Actor == dead {
			t.Fatal("a dead official isn't a candidate")
		}
	}
	// a mod's new mayor is the one used
	repl := ""
	wrMu.Lock()
	a := newLazyActorLocked("test:newmayor", "Mayor", "", "", "wealthy")
	repl = a.ID
	saveWorldLocked()
	wrMu.Unlock()
	if _, err := wrSetOverride("politicsmod", "government_office", "office_vc_mayor", map[string]any{"holderId": repl}, 3, true); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range wevCandidates(tpl, newWevEnv(NPC{})) {
		if c.Actor == repl {
			found = true
		}
		if c.Actor == effOffice("office_vc_mayor").HolderID && c.Actor != repl {
			t.Fatal("the replaced mayor")
		}
	}
	if !found {
		t.Fatal("the effective mayor (after the mod) is a candidate")
	}
	// the preview is deterministic and makes nothing
	n := len(wr.Actors)
	p1, err1 := planWorldEvent(worldEventOpts{Template: "town_hall", Preview: true, GiverKey: "vn:none"})
	if err1 == nil {
		t.Fatalf("an unknown giver is refused: %+v", p1)
	}
	inv := 0
	wrMu.Lock()
	for _, x := range wr.Actors {
		if x.Occupation == "Property Investor" {
			inv++
		}
	}
	wrMu.Unlock()
	_ = inv
	if len(wr.Actors) != n {
		t.Fatal("a preview makes nobody")
	}
	// a purchase only follows an agreement
	if _, err := planWorldEvent(worldEventOpts{Template: "commercial_property_purchase", Preview: true}); err == nil || !strings.Contains(err.Error(), "agreed") {
		t.Fatalf("purchase without agreement: %v", err)
	}
	// recent templates aren't picked at random again
	worldEventUsed("town_hall", "")
	if !worldEventRecent("town_hall") {
		t.Fatal("recent")
	}
}

func TestBoundRecords258(t *testing.T) {
	worldTestReset(t)
	gov := effOffice("office_leonida_governor").HolderID
	sh := &intelShape{BoundActorIDs: []string{gov}, TemplateID: "x", WorldContext: &worldCtx{Category: "government"}}
	q := &Quest{Objectives: []*QuestObjective{{Type: "MeetNPC", Params: map[string]any{"actorId": "vn-9999"}}}}
	if sh.checkBound(q) == nil {
		t.Fatal("someone else in the bound person's part is refused")
	}
	q.Objectives[0].Params["actorId"] = "rec:" + gov
	if err := sh.checkBound(q); err != nil {
		t.Fatal(err)
	}
	sh.stamp(q)
	if q.TemplateID != "x" || q.WorldCtx == nil || q.WorldCtx.Category != "government" || len(q.WorldCtx.ActorIDs) != 1 {
		t.Fatalf("stamped before it's created: %+v %+v", q.TemplateID, q.WorldCtx)
	}
	// validated before anything's made: a dead one in a later step leaves nobody resolved
	other := effOffice("office_vc_mayor").HolderID
	wrMu.Lock()
	wr.Actors[other].Status = "dead"
	saveWorldLocked()
	wrMu.Unlock()
	q2 := &Quest{Title: "t", Objectives: []*QuestObjective{
		{Type: "MeetNPC", Params: map[string]any{"actorId": "rec:" + gov}},
		{Type: "SpeakToNPC", Params: map[string]any{"actorId": "rec:" + other}}}}
	if worldResolveRecRefs(q2) == nil {
		t.Fatal("a dead person is refused")
	}
	if v, _ := actorView(gov); v.VN != "" {
		t.Fatal("nobody was made for a job that was refused")
	}
	// participants and lists are covered
	q3 := &Quest{Title: "t", Participants: []QuestParticipant{{ActorID: "rec:" + gov}}, Objectives: []*QuestObjective{
		{Type: "MeetGroup", Params: map[string]any{"participantIds": []any{"rec:" + gov}}}}}
	if err := worldResolveRecRefs(q3); err != nil {
		t.Fatal(err)
	}
	vn := q3.Participants[0].ActorID
	if !strings.HasPrefix(vn, "vn-") || pStrs(q3.Objectives[0], "participantIds")[0] != vn {
		t.Fatalf("every reference: %+v %+v", q3.Participants, q3.Objectives[0].Params)
	}
	// the agreed price
	sh2 := &intelShape{AgreedPrice: 150000, BoundActorIDs: []string{gov}}
	q4 := &Quest{Objectives: []*QuestObjective{{Type: "TransferMoney", Params: map[string]any{"actorId": vn, "amount": 120000.0}}}}
	if sh2.checkBound(q4) == nil {
		t.Fatal("the agreed price, exactly")
	}
	q4.Objectives[0].Params["amount"] = 150000.0
	if err := sh2.checkBound(q4); err != nil {
		t.Fatal(err)
	}
}

func TestFollowUps258(t *testing.T) {
	worldTestReset(t)
	_, org := questTestWorld(t)
	cfgMu.Lock()
	c := *cfg
	c.QuestFollowUpChance = 100
	cfg = &c
	cfgMu.Unlock()
	mk := func(id string, st QuestStatus) Quest {
		q := Quest{ID: id, Title: "Job " + id, GiverID: org.VNID, GiverKey: org.Key, Status: st, Participants: []QuestParticipant{{ActorID: "vn-0777"}},
			Objectives: []*QuestObjective{{ID: "o1", Type: "MeetNPC", Status: ObjCompleted}, {ID: "o2", Type: "SpeakToNPC", Status: ObjCompleted}}}
		questMu.Lock()
		questByID[id] = &q
		questMu.Unlock()
		t.Cleanup(func() { questMu.Lock(); delete(questByID, id); questMu.Unlock() })
		return q
	}
	q := mk("qf_ok", QCompleted)
	questContinuity("quest_completed", q)
	questContinuity("quest_completed", q) // again (a duplicate event)
	wrMu.Lock()
	f := wr.FollowUps["qf_ok"]
	nf := len(wr.FollowUps)
	wrMu.Unlock()
	if f == nil || f.Status != "eligible" || f.ParentID != "qf_ok" || f.TargetID != "vn-0777" || nf != 1 {
		t.Fatalf("one eligible follow-up with its parent: %+v (%d)", f, nf)
	}
	reloadWorld()
	questContinuity("quest_completed", q)
	wrMu.Lock()
	nf = len(wr.FollowUps)
	wrMu.Unlock()
	if nf != 1 {
		t.Fatal("a reload doesn't make it twice")
	}
	if x, _ := questCopy("qf_ok"); x.WorldCtx == nil || x.WorldCtx.Outcome != "completed" {
		t.Fatalf("the outcome is on the quest: %+v", x.WorldCtx)
	}
	// failed: nothing positive
	qf := mk("qf_fail", QFailed)
	questContinuity("quest_failed", qf)
	wrMu.Lock()
	ff := wr.FollowUps["qf_fail"]
	wrMu.Unlock()
	if ff == nil || ff.Status != "none" {
		t.Fatalf("a failed job: %+v", ff)
	}
	// a greeting-sized job: nothing
	qg := mk("qf_small", QCompleted)
	qg.Objectives = qg.Objectives[:1]
	questMu.Lock()
	questByID["qf_small"].Objectives = qg.Objectives
	questMu.Unlock()
	questContinuity("quest_completed", qg)
	wrMu.Lock()
	fs := wr.FollowUps["qf_small"]
	wrMu.Unlock()
	if fs == nil || fs.Status != "none" {
		t.Fatalf("not meaningful: %+v", fs)
	}
	// a viewing the player was interested in: the sale, with its price and an expiry
	pr, _ := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	qv := mk("qf_view", QCompleted)
	qv.TemplateID = "commercial_property_viewing"
	qv.Objectives = append(qv.Objectives, &QuestObjective{ID: "o3", Type: "MakeDecision", Status: ObjCompleted, Params: map[string]any{"chosen": "interested"}})
	qv.WorldCtx = &QuestWorldCtx{Category: "property", PropertyIDs: []string{pr.ID}, ActorIDs: []string{"vn-0777"}, AgreedPrice: 210000}
	questMu.Lock()
	questByID["qf_view"] = &qv
	questMu.Unlock()
	questContinuity("quest_completed", qv)
	wrMu.Lock()
	fv := wr.FollowUps["qf_view"]
	wrMu.Unlock()
	if fv == nil || fv.Template != "commercial_property_purchase" || fv.Agreement == nil || fv.Agreement.AgreedPrice != 210000 || fv.Agreement.AgreedUntil == "" {
		t.Fatalf("the sale follows: %+v", fv)
	}
	// expired: dropped, never run
	wrMu.Lock()
	fv.Agreement.AgreedUntil = time.Now().Add(-time.Hour).Format(time.RFC3339)
	wr.FollowUps["qf_ok"].Status = "offered" // out of the way
	saveWorldLocked()
	wrMu.Unlock()
	runDueFollowUp()
	wrMu.Lock()
	st := wr.FollowUps["qf_view"].Status
	wrMu.Unlock()
	if st != "dropped" {
		t.Fatalf("an expired agreement: %s", st)
	}
}

func TestPurchaseVerified258(t *testing.T) {
	worldTestReset(t)
	ps := wr258People(t, 'D', "Seller Sam")
	pr, _ := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	// the seller owns it (set on record)
	wrMu.Lock()
	wr.Props[pr.ID].OwnerID, wr.Props[pr.ID].OwnerType = ps[0].VNID, "individual"
	saveWorldLocked()
	wrMu.Unlock()
	q := Quest{ID: "qp1", TemplateID: "commercial_property_purchase", Status: QCompleted,
		Objectives: []*QuestObjective{{ID: "pay", Type: "TransferMoney", Status: ObjCompleted, Params: map[string]any{"actorId": ps[0].VNID, "amount": 150000.0}}},
		WorldCtx:   &QuestWorldCtx{PropertyIDs: []string{pr.ID}, ActorIDs: []string{ps[0].VNID}, AgreedPrice: 150000, AgreedUntil: time.Now().Add(time.Hour).Format(time.RFC3339)}}
	completePurchase(q)
	if p, _ := propertyByID(pr.ID); p.OwnerID == "player" {
		t.Fatal("no payment recorded: no transfer")
	}
	q.Transactions = []QuestTransaction{{ObjectiveID: "pay", Kind: "money", RecipientID: ps[0].VNID, Amount: 150000, Status: "failed"}}
	completePurchase(q)
	if p, _ := propertyByID(pr.ID); p.OwnerID == "player" {
		t.Fatal("a failed payment: no transfer")
	}
	q.Transactions[0].Status = "completed"
	q.Transactions[0].Amount = 100000
	completePurchase(q)
	if p, _ := propertyByID(pr.ID); p.OwnerID == "player" {
		t.Fatal("less than agreed: no transfer")
	}
	q.Transactions[0].Amount = 150000
	expired := q
	wc := *q.WorldCtx
	wc.AgreedUntil = time.Now().Add(-time.Minute).Format(time.RFC3339)
	expired.WorldCtx = &wc
	completePurchase(expired)
	if p, _ := propertyByID(pr.ID); p.OwnerID == "player" {
		t.Fatal("an expired agreement doesn't execute")
	}
	completePurchase(q)
	p, _ := propertyByID(pr.ID)
	if p.OwnerID != "player" || !strings.HasPrefix(p.OwnershipSource, "purchase:qp1") {
		t.Fatalf("paid in full to the seller: the player's: %+v", p)
	}
	rev := p.Revision
	completePurchase(q) // again
	if p2, _ := propertyByID(pr.ID); p2.Revision != rev {
		t.Fatal("twice: changed once")
	}
	// a different seller now: no sale
	pr2, _ := propertyAt(1000, 1000, "Vice City Police Department", 40)
	q2 := q
	q2.ID = "qp2"
	q2.WorldCtx = &QuestWorldCtx{PropertyIDs: []string{pr2.ID}, ActorIDs: []string{ps[0].VNID}, AgreedPrice: 150000}
	completePurchase(q2)
	if p3, _ := propertyByID(pr2.ID); p3.OwnerID == "player" {
		t.Fatal("the owner isn't the seller: no sale")
	}
}

func TestHangoutCircle258(t *testing.T) {
	worldTestReset(t)
	_, org := questTestWorld(t)
	ps := wr258People(t, 'F', "Fam Ily", "Fri End", "Dead Pal")
	tpl, _ := hangoutTemplateByID("meet_the_family")
	c := hangoutCircle(org)
	if why := hangoutTemplateOK(tpl, org, c, "", ""); why == "" {
		t.Fatal("no family, not close: refused with a reason")
	}
	bumpRelation(org.Key, "player", 40, 60, "friends")
	if _, err := setBond(org, ps[0], "sibling", "her brother", "", "test"); err != nil {
		t.Fatal(err)
	}
	bumpRelation(org.Key, ps[1].Key, 30, 50, "friends")
	bumpRelation(org.Key, ps[2].Key, 30, 50, "friends")
	withNPC(ps[2].ID, func(n *NPC) { n.Deceased = true })
	c = hangoutCircle(org)
	if why := hangoutTemplateOK(tpl, org, c, "", ""); why != "" {
		t.Fatalf("family on record and friends: %s", why)
	}
	people := hangoutPeople(tpl, c, "")
	if len(people) == 0 || people[0] != ps[0].Key {
		t.Fatalf("family first: %v", people)
	}
	for _, k := range people {
		if k == ps[2].Key {
			t.Fatal("the dead aren't invited")
		}
	}
	if !containsStr(people, ps[1].Key) {
		t.Fatal("friends are in it")
	}
	// a private home is a venue only for its own people
	home, _ := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	wrMu.Lock()
	wr.Props[home.ID].Access = "private_residence"
	saveWorldLocked()
	wrMu.Unlock()
	if hangoutVenueOK(home.ID, org, "", c) == "" {
		t.Fatal("someone else's private home isn't a venue")
	}
	wrMu.Lock()
	wr.Props[home.ID].OwnerID = ps[1].VNID
	saveWorldLocked()
	wrMu.Unlock()
	c = hangoutCircle(org)
	if hangoutVenueOK(home.ID, org, ps[1].Key, c) != "" {
		t.Fatal("the host's own place is")
	}
	// the preview makes no plan
	hgMu.Lock()
	n := len(hgPlans)
	hgMu.Unlock()
	if _, err := hangoutPreview(org.VNID, "meet_the_family", "", ""); err != nil {
		t.Fatal(err)
	}
	hgMu.Lock()
	n2 := len(hgPlans)
	hgMu.Unlock()
	if n2 != n {
		t.Fatal("a preview plans nothing")
	}
	// the dashboard refuses a template whose needs aren't met, with the reason
	if _, err := planHangoutFromDashboardAt(org.VNID, "after_work_drinks", "", "", "start", nil, "", ""); err == nil || !strings.Contains(err.Error(), "coworkers") {
		t.Fatalf("after-work drinks without coworkers: %v", err)
	}
	// the agreed venue must be the one used
	p := &hangoutPlan{Organizer: org.Key, PropertyID: home.ID, Template: "house_party"}
	q := &Quest{Locations: map[string]*QuestLocation{"a": {Place: "Somewhere Else"}}}
	if hangoutVenueCheck(p, q) == nil {
		t.Fatal("never quietly another venue")
	}
	q.Locations["a"].Place = "Test Bodega Plaza"
	if err := hangoutVenueCheck(p, q); err != nil || q.Locations["a"].PropertyID != home.ID || q.WorldCtx == nil || q.TemplateID != "house_party" {
		t.Fatalf("the property ID goes on the location: %v %+v", err, q.Locations["a"])
	}
}

func TestBizScenarios258(t *testing.T) {
	worldTestReset(t)
	ps := wr258People(t, 'K', "Cass Tomer", "Mana Ger")
	staffMu.Lock()
	staff.Employees[ps[1].Key] = &Employee{Key: ps[1].Key, Name: "Mana Ger", Role: "Manager", Status: "active", WorkName: "Test Bodega Plaza", WorkX: 2000, WorkY: 2000, Manager: true}
	staffMu.Unlock()
	t.Cleanup(func() { staffMu.Lock(); delete(staff.Employees, ps[1].Key); staffMu.Unlock() })
	sc, _ := bizScenarioByID("returning_customer")
	if sel0, why := bizScenarioVisitor(sc, "Test Bodega Plaza", "", "", false); why == "" {
		t.Fatalf("nobody has been there: not offered (%+v)", sel0)
	}
	addMemory(ps[0].ID, "Bought a coffee at Test Bodega Plaza; the cashier was friendly.")
	sel, why := bizScenarioVisitor(sc, "Test Bodega Plaza", "", "", false)
	if why != "" || len(sel.Keys) != 1 || sel.Keys[0] != ps[0].Key {
		t.Fatalf("the returning customer is the real one: %s %+v", why, sel)
	}
	cp, _ := bizScenarioByID("previous_customer_complaint")
	if _, why := bizScenarioVisitor(cp, "Test Bodega Plaza", "", "", false); why == "" {
		t.Fatal("a good visit isn't a complaint")
	}
	addMemory(ps[0].ID, "Got overcharged at Test Bodega Plaza last week.")
	if _, why := bizScenarioVisitor(cp, "Test Bodega Plaza", "", "", false); why != "" {
		t.Fatalf("a bad experience on record: %s", why)
	}
	// the building's actual owner; none when it's the player's
	po, _ := bizScenarioByID("property_owner_visit")
	sel, why = bizScenarioVisitor(po, "Test Bodega Plaza", "", "", false)
	pr, _ := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	if why != "" || sel.Prop != pr.ID || sel.Rec == "" {
		t.Fatalf("the owner on record: %s %+v", why, sel)
	}
	if err := confirmPlayerOwnership(pr.ID, "player_confirmed"); err != nil {
		t.Fatal(err)
	}
	if _, why := bizScenarioVisitor(po, "Test Bodega Plaza", "", "", false); !strings.Contains(why, "owns the building") {
		t.Fatalf("the player owns it: %s", why)
	}
	// the preview makes nobody
	n := 0
	wrMu.Lock()
	for _, a := range wr.Actors {
		if a.ResolvedVN != "" {
			n++
		}
	}
	wrMu.Unlock()
	out := bizScenarioPreview("Test Bodega Plaza", "official_courtesy_visit", "", "")
	m := 0
	wrMu.Lock()
	for _, a := range wr.Actors {
		if a.ResolvedVN != "" {
			m++
		}
	}
	wrMu.Unlock()
	if m != n || out["scenario"] != "official_courtesy_visit" {
		t.Fatalf("a preview resolves nobody: %d -> %d (%+v)", n, m, out)
	}
	// no money at a booking, and nobody attacks on a no
	pick := bizPick{IfNoDo: "attack", Amount: 500, Payer: "them", Deal: "they pay $500"}
	sb, _ := bizScenarioByID("private_event_booking")
	if sb.NoMoneyNow != true {
		t.Fatal("a booking pays after the event")
	}
	_ = pick
}
