package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// worldTestReset: a fresh registry in its own save chain, with a few of the game's places.
func worldTestReset(t *testing.T) {
	t.Helper()
	cfgMu.Lock()
	old := cfg
	c := *cfg
	c.SaveChain = "wrtest" + strings.ReplaceAll(t.Name(), "/", "")
	c.WorldRegistry = true
	cfg = &c
	cfgMu.Unlock()
	_ = os.RemoveAll(chainDir())
	oldPlaces := places
	places = append(append([]Place(nil), places...),
		Place{X: 1000, Y: 1000, Region: "Vice City", District: "Tequesta", Name: "Vice City Police Department", Category: "Emergency & Government"},
		Place{X: 1300, Y: 1300, Region: "Vice City", District: "Peacock Bay", Name: "Vice City Hall", Category: "Emergency & Government"},
		Place{X: 2000, Y: 2000, Region: "Vice City", District: "Little Haiti", Name: "Test Bodega Plaza", Category: "Shops"})
	wrMu.Lock()
	wr, wrPath = newWorldStore(), ""
	wrMu.Unlock()
	loadWorld()
	t.Cleanup(func() {
		cfgMu.Lock()
		cfg = old
		cfgMu.Unlock()
		places = oldPlaces
		_ = os.RemoveAll(chainDir())
		wrMu.Lock()
		wr, wrPath = newWorldStore(), ""
		wrMu.Unlock()
	})
}

func reloadWorld() {
	wrMu.Lock()
	wr, wrPath = newWorldStore(), ""
	wrMu.Unlock()
	loadWorld()
}

func effOffice(id string) WROffice {
	wrMu.Lock()
	defer wrMu.Unlock()
	var e WROffice
	effectiveLocked("government_office", id, &e)
	return e
}

func effProp(id string) WRProperty {
	wrMu.Lock()
	defer wrMu.Unlock()
	var e WRProperty
	effectiveLocked("property", id, &e)
	return e
}

func TestWorldPropertiesPersist256(t *testing.T) {
	worldTestReset(t)
	p, ok := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	if !ok || p.OwnerID == "" {
		t.Fatalf("an owner is decided the first time: %+v", p)
	}
	// asked again (anyone, any time): the same record and owner
	q, _ := propertyAt(2003, 1998, "Test Bodega Plaza", 40)
	if q.ID != p.ID || q.OwnerID != p.OwnerID {
		t.Fatalf("consistent: %s/%s vs %s/%s", p.ID, p.OwnerID, q.ID, q.OwnerID)
	}
	reloadWorld()
	r, _ := propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	if r.ID != p.ID || r.OwnerID != p.OwnerID {
		t.Fatalf("kept across sessions: %s/%s vs %s/%s", p.ID, p.OwnerID, r.ID, r.OwnerID)
	}
}

func TestWorldGovernment256(t *testing.T) {
	worldTestReset(t)
	var police, hall WRProperty
	for _, m := range effectiveAll("property") {
		switch m["name"] {
		case "Vice City Police Department":
			police = effProp(m["propertyId"].(string))
		case "Vice City Hall":
			hall = effProp(m["propertyId"].(string))
		}
	}
	if police.OwnerID != "gov_vice_city" || police.ManagedBy != "dept_vc_police" || police.OwnerType != "government" || !police.PublicKnownOwner {
		t.Fatalf("police station: %+v", police)
	}
	mayor := effOffice("office_vc_mayor")
	if mayor.PropertyID != "" {
		hall = effProp(mayor.PropertyID) // the game's own Vice City Hall when the real place list is loaded
	}
	if hall.Name != "Vice City Hall" {
		t.Fatalf("the mayor's office: %+v", hall)
	}
	if hall.OwnerID != "gov_vice_city" || hall.ResponsibleID != mayor.HolderID || hall.OwnerID == mayor.HolderID {
		t.Fatalf("city hall: the government owns it, the mayor is responsible (not the owner): %+v / mayor %s", hall, mayor.HolderID)
	}
	gov := effOffice("office_leonida_governor")
	reloadWorld()
	if effOffice("office_leonida_governor").HolderID != gov.HolderID {
		t.Fatal("the Governor is the same person next session")
	}
	// one holder per office; nobody holds two elected offices
	if err := assignOffice("office_vc_mayor", gov.HolderID, "dashboard"); err == nil {
		t.Fatal("the Governor can't also be the Mayor")
	}
	// a party post goes with an office
	if err := assignOffice("office_party_rep_chair", gov.HolderID, "dashboard"); err != nil {
		t.Fatalf("a party post with an office: %v", err)
	}
}

func TestWorldParties256(t *testing.T) {
	worldTestReset(t)
	n := 0
	wrMu.Lock()
	for _, a := range wr.Affils {
		if a.Kind == "party" {
			n++
			if a.OrgID != "party_republican_leonida" && a.OrgID != "party_democratic_leonida" {
				wrMu.Unlock()
				t.Fatalf("party %s", a.OrgID)
			}
		}
	}
	gov := wr.Offices["office_leonida_governor"].HolderID
	p := partyOfLocked(gov)
	dir := wr.Offices["office_dir_revenue"].HolderID
	dp := partyOfLocked(dir)
	wrMu.Unlock()
	if n == 0 {
		t.Fatal("partisan office holders have parties")
	}
	if dp != "" {
		t.Fatalf("a department director isn't partisan by default: %s", dp)
	}
	reloadWorld()
	wrMu.Lock()
	p2 := partyOfLocked(gov)
	wrMu.Unlock()
	if p != p2 {
		t.Fatal("party membership persists")
	}
	// a mod can make a party; and a second one for the game's own gang is refused
	if _, err := createRecord("organization", map[string]any{"name": "Leonida Green Party", "type": "political_party"}, "LeonidaPolitics"); err != nil {
		t.Fatal(err)
	}
	if _, err := createRecord("organization", map[string]any{"name": "FAP again", "type": "street_gang", "nativeGroupIds": []any{"REL_GANG_FAP"}}, "SomeMod"); err == nil {
		t.Fatal("the game's gang isn't registered twice")
	}
}

func TestWorldOverrides256(t *testing.T) {
	worldTestReset(t)
	gov := effOffice("office_leonida_governor").HolderID
	wrMu.Lock()
	na := newLazyActorLocked("test:newgov", "Governor", "office_gov_leonida", "", "wealthy")
	saveWorldLocked()
	wrMu.Unlock()
	// a mod's new Governor (the old one had no other office: no conflict)
	if err := assignOffice("office_leonida_governor", na.ID, "LeonidaGovernmentExpansion"); err != nil {
		t.Fatal(err)
	}
	if effOffice("office_leonida_governor").HolderID != na.ID {
		t.Fatal("the mod's Governor holds it")
	}
	// the player's own change wins over the mod's
	if _, err := wrSetOverride("dashboard", "government_office", "office_leonida_governor", map[string]any{"holderId": gov}, 0, true); err != nil {
		t.Fatal(err)
	}
	if effOffice("office_leonida_governor").HolderID != gov {
		t.Fatal("the dashboard has the last word")
	}
	// even an authoritative mod is below the player
	setAuthority("government_office:office_leonida_governor", "LeonidaGovernmentExpansion")
	if effOffice("office_leonida_governor").HolderID != gov {
		t.Fatal("authoritative mods stay below the player's own change")
	}
	wrRemoveOverride("dashboard", "government_office", "office_leonida_governor")
	if effOffice("office_leonida_governor").HolderID != na.ID {
		t.Fatal("without the player's change, the authoritative mod's")
	}
	// removing the mod puts the original back
	removeProvider("LeonidaGovernmentExpansion", false)
	if effOffice("office_leonida_governor").HolderID != gov {
		t.Fatal("the mod removed: the record underneath")
	}
	// a mod can't touch fields that don't exist, or IDs that don't
	if _, err := wrSetOverride("M", "government_office", "office_vc_mayor", map[string]any{"salary": 5}, 0, true); err == nil {
		t.Fatal("no such field")
	}
	if _, err := wrSetOverride("M", "property", "nope", map[string]any{"ownerId": "x"}, 0, true); err == nil {
		t.Fatal("no such record")
	}
	// a mod registers a property and gives it to the player
	id, err := createRecord("property", map[string]any{"name": "Player's Warehouse", "propertyType": "warehouse", "x": 500.0, "y": 500.0}, "HousingMod")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrSetOverride("HousingMod", "property", id, map[string]any{"ownerId": "player", "ownerType": "player"}, 100, true); err != nil {
		t.Fatal(err)
	}
	if p := effProp(id); p.OwnerID != "player" || p.Source != "mod:HousingMod" {
		t.Fatalf("registered and owned: %+v", p)
	}
	if _, err := wrSetOverride("HousingMod", "property", id, map[string]any{"ownerId": "wa_99999"}, 100, true); err == nil {
		t.Fatal("an owner that doesn't exist is refused")
	}
}

func TestWorldGangs256(t *testing.T) {
	worldTestReset(t)
	wrMu.Lock()
	o := wr.Orgs["gang_la_polilla_negra"]
	wrMu.Unlock()
	if o == nil || o.Source != "native_game" || len(o.NativeGroups) != 1 {
		t.Fatalf("the game's gang: %+v", o)
	}
	has := false
	for _, m := range o.NativeModels {
		if m == "g_m_m_polillanegra_00" {
			has = true
		}
	}
	if !has {
		t.Fatalf("its own models: %v", o.NativeModels)
	}
	if gangOfModel("g_m_m_polillanegra_ldr_00") != "gang_la_polilla_negra" || gangOfGroup("REL_GANG_LA_POLILLA_NEGRA") != "gang_la_polilla_negra" {
		t.Fatal("recognized by group and by model")
	}
	if gangOfModel("a_m_y_aa_beach_00") != "" {
		t.Fatal("an ordinary model is nobody's gang (never by looks)")
	}
	// a leader is made for it once (procedural, and marked so), and uses the gang's own models
	ensureGangLeaders()
	wrMu.Lock()
	lead := wr.Orgs["gang_la_polilla_negra"].LeaderID
	src := wr.Orgs["gang_la_polilla_negra"].LeaderSource
	wrMu.Unlock()
	if lead == "" || src != "procedural" {
		t.Fatalf("leader %q from %q", lead, src)
	}
	ensureGangLeaders()
	wrMu.Lock()
	same := wr.Orgs["gang_la_polilla_negra"].LeaderID == lead
	wrMu.Unlock()
	if !same {
		t.Fatal("the same leader every time")
	}
	vn, err := wrResolveActor(lead, "test")
	if err != nil {
		t.Fatal(err)
	}
	n, _ := personaByID(vn)
	if gangOfModel(n.ModelName) != "gang_la_polilla_negra" || n.Bio != nil {
		t.Fatalf("their look is the gang's (%s), and no bio is written for it", n.ModelName)
	}
	// a member, then the leader dies: the member leads it
	wrMu.Lock()
	m := newLazyActorLocked("test:member", "Gang Member", "gang_la_polilla_negra", "", "middle")
	saveWorldLocked()
	wrMu.Unlock()
	if _, err := addAffiliation(m.ID, "gang_la_polilla_negra", "", "lieutenant", "player"); err != nil {
		t.Fatal(err)
	}
	worldOnDeath(vn, "was shot")
	wrMu.Lock()
	nl := wr.Orgs["gang_la_polilla_negra"].LeaderID
	wrMu.Unlock()
	if nl != m.ID {
		t.Fatalf("the lieutenant succeeds: %s", nl)
	}
	// relationships are ViceNet's record
	if err := setOrgRelationship(WRRel{Src: "gang_la_polilla_negra", Tgt: "gang_fap", Rel: "rival"}, "dashboard"); err != nil {
		t.Fatal(err)
	}
	// the player's crew is an organization; nobody's in it until they're added
	if len(orgMembers("crew_player", 0)) != 1 { // just the player, its leader
		t.Fatalf("crew: %v", orgMembers("crew_player", 0))
	}
}

func TestWorldIntel256(t *testing.T) {
	worldTestReset(t)
	sec := intelWorldSection(NPC{Key: "vn:vn-0001", VNID: "vn-0001", Name: "Giver"})
	gov := effOffice("office_leonida_governor")
	v, _ := actorView(gov.HolderID)
	if !strings.Contains(sec, v.Name) || !strings.Contains(sec, "rec:"+gov.HolderID) || !strings.Contains(sec, "never invent another office holder") {
		t.Fatalf("WORLD RECORDS: %s", sec)
	}
	q := &Quest{Title: "Meet the Governor", Objectives: []*QuestObjective{{Type: "MeetNPC", Params: map[string]any{"actorId": "rec:" + gov.HolderID}}}}
	if err := worldResolveRecRefs(q); err != nil {
		t.Fatal(err)
	}
	vn := pStr(q.Objectives[0], "actorId")
	n, ok := personaByID(vn)
	if !ok || n.Name != v.Name || n.Car == nil {
		t.Fatalf("the real Governor, with an official car: %+v", n)
	}
	if !strings.Contains(n.Car.Why, "official") {
		t.Fatalf("car: %+v", n.Car)
	}
	// the same person the next time, never a new one
	q2 := &Quest{Title: "Again", Objectives: []*QuestObjective{{Type: "MeetNPC", Params: map[string]any{"actorId": "rec:" + gov.HolderID}}}}
	_ = worldResolveRecRefs(q2)
	if pStr(q2.Objectives[0], "actorId") != vn {
		t.Fatal("resolved once")
	}
	bad := &Quest{Title: "x", Objectives: []*QuestObjective{{Type: "MeetNPC", Params: map[string]any{"actorId": "rec:wa_77777"}}}}
	if worldResolveRecRefs(bad) == nil {
		t.Fatal("a made-up official is refused")
	}
	// a suit for the Governor (the game's own model)
	if m := pedModelFor("seed", "Governor", true, nil, false); !strings.Contains(m, "corporate_formal") && !strings.Contains(m, "wealthyoldmoney") {
		t.Fatalf("model %s", m)
	}
	// the world events are on the quest system, a business visit among them
	t0, ok := worldEventByID("official_business_visit")
	if !ok || !t0.Encounter || t0.Blocks[0] != "VisitPlayer" || checkTemplateBlocks(t0.Blocks) != nil {
		t.Fatalf("visit template: %+v", t0)
	}
	for _, x := range worldEventTpls {
		if checkTemplateBlocks(x.Blocks) != nil {
			t.Fatalf("%s: %v", x.ID, checkTemplateBlocks(x.Blocks))
		}
	}
	// the context query: the property and its owner at a spot
	ctx := wrContext(1300, 1300, "", 100)
	if ctx["propertyOwner"] != "Vice City Municipal Government" {
		t.Fatalf("context: %v", ctx["propertyOwner"])
	}
}

func TestWorldKnowledge256(t *testing.T) {
	worldTestReset(t)
	s := snap()
	s.Player.X, s.Player.Y = 2000, 2000
	setWorld(s)
	propertyAt(2000, 2000, "Test Bodega Plaza", 40)
	stranger := NPC{Key: "k-stranger", Name: "Stranger"}
	l := strings.Join(worldPropertyNote(stranger), " ")
	if !strings.Contains(l, "You don't know who owns it") {
		t.Fatalf("someone from elsewhere doesn't know a private owner: %s", l)
	}
	s.Player.X, s.Player.Y = 1000, 1000
	setWorld(s)
	l = strings.Join(worldPropertyNote(stranger), " ")
	if !strings.Contains(l, "Everyone knows") || !strings.Contains(l, "Vice City Municipal Government") {
		t.Fatalf("a government building is public knowledge: %s", l)
	}
	pn := strings.Join(worldPoliticsNote(stranger), " ")
	gov := effOffice("office_leonida_governor")
	v, _ := actorView(gov.HolderID)
	if !strings.Contains(pn, "Governor of Leonida: "+v.Name) || !strings.Contains(pn, "only office holders") {
		t.Fatalf("public offices: %s", pn)
	}
	_ = time.Now
}
