package main

// (2.2.56) IntelEngine's political, government, property and gang events: ready job shapes that use the World
// Registry's real officials, organizations and properties (never a newly invented office holder or gang), on the
// quest system, so each step completes only on what really happens (a talk with a topic needs that topic).
// Rewards are often contacts, introductions and goodwill, not cash.
//
// (2.2.58) Who an event is about is picked from a list of everyone who fits (weighted by how they stand with the
// player and the giver, where they are, what they've done with the player before, whether they're free), not the
// first office holder; the same template doesn't come round again soon; the job is bound to the records it was
// given and has to use them.

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
)

type worldEventTpl struct {
	ID, Name, Category string
	Blocks             []string
	Seed               string
	Encounter          bool     // the official comes to the player (they're the giver)
	Offices            []string // offices whose holder it's about (any one with a holder, weighted)
	Gang               bool     // about one of the gangs (its leader, or a member)
	Start, Done        string   // the World Registry events at start and completion
}

var worldEventTpls = []worldEventTpl{
	// political
	{"political_fundraiser", "Political fundraiser", "political", []string{"GoToLocation", "MeetNPC", "SpeakToNPC", "RemainInArea"}, "The giver got the player on the list for a political fundraiser; the person to meet there is the party official named below. The talk is about what the party wants from local business people.", false, []string{"office_party_rep_chair", "office_party_dem_chair"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	{"political_networking", "Political networking event", "political", []string{"GoToLocation", "MeetNPC", "SpeakToNPC", "SpeakToNPC", "RemainInArea"}, "A political networking evening: meet the party representative named below, talk with two attendees (each SpeakToNPC has its own topic), and stay a while. Outcomes are contacts and invitations, not cash.", false, []string{"office_party_dem_chair", "office_party_rep_chair"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	{"campaign_meeting", "Campaign meeting", "political", []string{"MeetNPC", "SpeakToNPC", "ReportBack"}, "The official named below is planning a campaign and wants a word with someone who knows the street; the player meets them, hears them out on that topic, and tells the giver.", false, []string{"office_vc_council_1", "office_vc_council_2", "office_state_rep_vc_1", "office_state_senator_vc_1"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	{"town_hall", "Public town hall", "political", []string{"GoToLocation", "RemainInArea", "SpeakToNPC"}, "A public town hall: the player goes, sits through it, and has a word with the official named below about the neighbourhood's problem.", false, []string{"office_vc_council_1", "office_vc_council_2", "office_vc_council_3", "office_vc_mayor"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	{"donor_meeting", "Meeting with a political donor", "political", []string{"MeetNPC", "SpeakToNPC", "MakeDecision"}, "A political donor (a new person) wants the player's backing for the official named below; hear them out on that, then decide (options: back it, stay out).", false, []string{"office_state_senator_vc_1", "office_state_senator_vc_2", "office_us_rep_leonida_1"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	// government
	{"official_business_visit", "Government official visits your business", "government", []string{"VisitPlayer", "SpeakToNPC", "MakeDecision", "EndVisit"}, "The official comes to the player's business about a proposed commercial development nearby; the player hears them out about the development and responds (options: work with them, decline).", true, []string{"office_vc_planning_dir", "office_vc_council_1", "office_vc_council_2", "office_vc_deputy_mayor"}, false, "government.official_visit_started", "government.official_visit_completed"},
	{"department_inspection", "Department inspection", "government", []string{"VisitPlayer", "SpeakToNPC", "EndVisit"}, "The department's head comes to look over the player's business (licences, safety, the books); the talk is about what they found.", true, []string{"office_dir_revenue", "office_vc_housing_dir", "office_dir_health"}, false, "government.official_visit_started", "government.official_visit_completed"},
	{"contractor_meeting", "Government contractor meeting", "government", []string{"MeetNPC", "SpeakToNPC", "MakeDecision"}, "A government contract is up for grabs; the official named below meets the player to talk about the work, and the player decides (options: bid, pass).", false, []string{"office_dir_transportation", "office_vc_planning_dir", "office_dir_housing"}, false, "government.official_visit_started", "government.official_visit_completed"},
	{"official_social_event", "Official at a private social event", "government", []string{"GoToLocation", "MeetNPC", "SpeakToNPC"}, "The official named below will be at a private do; the giver wants the player to make their acquaintance and talk about something the giver needs from the city.", false, []string{"office_vc_mayor", "office_vc_deputy_mayor", "office_vc_chief_of_staff"}, false, "government.official_visit_started", "government.official_visit_completed"},
	{"development_announcement", "Public development announcement", "government", []string{"GoToLocation", "RemainInArea", "ReportBack"}, "The official named below announces a development in public; the giver wants the player there to hear it and report what it means for them.", false, []string{"office_vc_mayor", "office_vc_planning_dir", "office_leonida_governor"}, false, "politics.public_announcement", "government.official_visit_completed"},
	// property
	{"property_viewing", "Property viewing", "property", []string{"MeetNPC", "SpeakToNPC", "MakeDecision"}, "A property owner or investor (a new person, or the owner of a property near the giver) shows the player a property; they talk terms and the player decides (options: interested, not for me).", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"landlord_dispute", "Landlord dispute", "property", []string{"MeetNPC", "PersuadeNPC", "ReportBack"}, "The giver's landlord (a new person, or a property's owner from WORLD RECORDS) is squeezing them; the player talks the landlord round, then tells the giver.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"investor_meeting", "Meeting with a property investor", "property", []string{"MeetNPC", "SpeakToNPC", "MakeDecision"}, "A wealthy property investor wants to meet the player about a deal; talk it through and decide (options: in, out).", false, nil, false, "organization.event_started", "organization.event_completed"},
	// gangs: ordinary interactions as often as trouble
	{"crew_leader_intro", "Introduction to a crew leader", "gang", []string{"MeetNPC", "SpeakToNPC", "ReportBack"}, "The giver can get the player a sit-down with the gang leader named below; meet them, talk about what the giver needs, and tell the giver how it went. Not a fight.", false, nil, true, "organization.event_started", "organization.event_completed"},
	{"org_representative", "Meeting with an organization's representative", "gang", []string{"MeetNPC", "SpeakToNPC", "MakeDecision"}, "Someone speaking for the gang named below wants something from the player's side of town; hear them out on it and decide (options: deal, no deal).", false, nil, true, "organization.event_started", "organization.event_completed"},
	{"rival_negotiation", "Negotiation between rivals", "gang", []string{"MeetNPC", "PersuadeNPC", "ReportBack"}, "Two crews are close to a fight over something small; the giver asks the player to talk the gang leader named below round, then report back.", false, nil, true, "organization.event_started", "organization.event_completed"},
	{"memorial_gathering", "Memorial gathering", "gang", []string{"GoToLocation", "RemainInArea", "SpeakToNPC"}, "People from the gang named below are holding a memorial for one of their own; the giver wants the player to show respect, stay a while, and say a word to the person named below.", false, nil, true, "organization.event_started", "organization.event_completed"},
	// (2.2.58) property
	{"property_investor_intro", "Introduction to a property investor", "property", []string{"MeetNPC", "SpeakToNPC", "ReportBack"}, "The giver knows the property investor named below and can introduce the player; meet them, talk about their properties and business interests (the ones listed for them), and tell the giver how it went. What comes of it: a new acquaintance, and maybe later a property opportunity.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"property_inspection", "Property inspection", "property", []string{"MeetNPC", "GoToLocation", "RemainInArea", "ReportBack"}, "The giver owns or manages the property named below and wants the player to go and look the place over (the outside and what's open to the public), spend a while there, and report back on what they saw. Nobody pretends anything gets repaired or tested.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"landlord_introduction", "Landlord introduction", "property", []string{"MeetNPC", "SpeakToNPC", "ReportBack"}, "The giver rents the property named below; its owner or manager (named below, from the property's record) is the person to meet. The player meets them, talks to them on the giver's behalf about the giver's tenancy, and reports back.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"commercial_property_viewing", "Commercial property viewing", "property", []string{"MeetNPC", "GoToLocation", "SpeakToNPC", "MakeDecision"}, "The owner of the commercial property named below (or the person they sent) shows the player round it: meet them, go to the property, talk about it and the asking price given below, then decide (options exactly: interested, not interested, another meeting). Nothing is bought today: \"interested\" means at the asking price, and the sale itself would be a separate meeting.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"commercial_property_purchase", "Commercial property purchase", "property", []string{"MeetNPC", "SpeakToNPC", "TransferMoney"}, "The player agreed to buy the property named below at the agreed price given below; its owner (named below) meets them to close: they talk it over, and the player pays the agreed price to the owner (TransferMoney to them, exactly that amount). Only a completed payment makes it the player's.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"property_portfolio_tour", "Property portfolio tour", "property", []string{"MeetNPC", "GoToLocation", "GoToLocation", "SpeakToNPC", "ReportBack"}, "The property investor named below shows the player two of their own properties (the two listed for them, one each GoToLocation, in that order), then they talk about what they own and what they're after, and the player tells the giver.", false, nil, false, "organization.event_started", "organization.event_completed"},
	// (2.2.58) professional and business
	{"executive_transport", "Executive transportation", "professional", []string{"MeetNPC", "TransportNPC", "RemainInArea", "TransportNPC", "CollectMoney"}, "The person named below needs a driver for the afternoon: pick them up, take them to their meeting, wait while it happens, take them on to the next place, and collect the agreed fee from them (CollectMoney from that same person).", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"business_associate_intro", "Business associate introduction", "business", []string{"MeetNPC", "IntroduceNPCs", "SpeakToNPC", "ReportBack"}, "The giver wants the business person named below to know someone (another person from the list who'd be useful to them); the player meets them, introduces the two, talks business with them, and reports back.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"corporate_executive_intro", "Meet the executive", "business", []string{"GoToLocation", "MeetNPC", "SpeakToNPC"}, "The head of the company named below has time for the player: go to where they are, meet them, and talk about what their company does and what it might need.", false, nil, false, "organization.event_started", "organization.event_completed"},
	// (2.2.58) government
	{"government_contractor_assignment", "Government contractor assignment", "government", []string{"MeetNPC", "SpeakToNPC", "AcquireItem", "DeliverItem", "CollectMoney"}, "The department official named below has a small contract: meet them, hear what's needed, pick up the item from the person who has it (a sealed bid, permits, samples: one thing a person can hand over), deliver it where it's needed, and collect the fee. No building or repairs.", false, []string{"office_dir_transportation", "office_dir_housing", "office_vc_planning_dir", "office_dir_environment", "office_vc_housing_dir"}, false, "government.official_visit_started", "government.official_visit_completed"},
	{"community_meeting", "Community meeting", "government", []string{"GoToLocation", "MeetNPC", "RemainInArea", "SpeakToNPC", "ReportBack"}, "A community meeting about the neighbourhood: the player goes, meets the official named below there, sits through it, has a word with someone from the area about the problem, and reports back. No pay.", false, []string{"office_vc_council_1", "office_vc_council_2", "office_vc_council_3", "office_vc_deputy_mayor"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	{"official_chauffeur", "Official chauffeur", "government", []string{"MeetNPC", "TransportNPC", "RemainInArea", "TransportNPC"}, "The official named below needs a driver today: meet them, drive them to their appointment, wait while it happens, and drive them on.", false, []string{"office_vc_mayor", "office_vc_deputy_mayor", "office_vc_council_1", "office_vc_council_2", "office_dir_revenue", "office_vc_planning_dir"}, false, "government.official_visit_started", "government.official_visit_completed"},
	// (2.2.58) political
	{"political_reception_invitation", "Political reception invitation", "political", []string{"MeetNPC", "GoToLocation", "IntroduceNPCs", "RemainInArea"}, "The party person named below gets the player into a reception: meet them, go to the venue together, introduce them to someone from the list the player knows, and stay a while. What comes of it is introductions, not money.", false, []string{"office_party_rep_chair", "office_party_dem_chair", "office_state_senator_vc_1", "office_state_senator_vc_2", "office_state_rep_vc_1"}, false, "politics.campaign_event_started", "politics.campaign_event_completed"},
	// (2.2.58) organizations
	{"organization_private_meeting", "Private organization meeting", "organization", []string{"MeetNPC", "SpeakToNPC", "MakeDecision"}, "The organization named below wants a private word with the player through the person named below: meet them, hear what the organization wants (from how it stands with the giver and the player), and decide (options: agree, decline).", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"organization_member_intro", "Organization introduction", "organization", []string{"MeetNPC", "IntroduceNPCs", "SpeakToNPC"}, "The giver can get the player in with the organization named below: meet the person named below (one of its own), introduce them to someone from the list, and talk.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"organization_dispute_resolution", "Help resolve a dispute", "organization", []string{"ObtainInformation", "MeetNPC", "PersuadeNPC", "ReportBack"}, "There's a dispute involving the person and organization named below: find out what it's about from someone who knows, meet them, try to talk them round, and report how far it got (settled, partly, not at all).", false, nil, false, "organization.event_started", "organization.event_completed"},
	// (2.2.58) social
	{"previous_contact_followup", "Follow-up with a previous contact", "social", []string{"MeetNPC", "SpeakToNPC", "ReportBack"}, "The person named below was part of an earlier job of the player's (named below, with how it ended): the giver wants the player to see them again and talk about how things went since then, then report back. Only what really happened in that job.", false, nil, false, "organization.event_started", "organization.event_completed"},
	{"friend_welfare_visit", "Check on a friend", "social", []string{"MeetNPC", "SpeakToNPC", "ReportBack"}, "The giver is worried about the person named below (someone they know: the reason comes from that person's own life as listed), and asks the player to look in on them, talk, and tell the giver how they are. No pay.", false, nil, false, "organization.event_started", "organization.event_completed"},
}

// worldEventKind (2.2.58): who a template is about (beyond Offices and Gang).
var worldEventKind = map[string]string{
	"property_viewing": "property_owner", "landlord_dispute": "landlord", "investor_meeting": "investor",
	"property_investor_intro": "investor", "property_inspection": "giver_property", "landlord_introduction": "landlord",
	"commercial_property_viewing": "commercial_owner", "commercial_property_purchase": "purchase", "property_portfolio_tour": "investor2",
	"executive_transport": "executive", "business_associate_intro": "business_person", "corporate_executive_intro": "executive",
	"organization_private_meeting": "org", "organization_member_intro": "org_member", "organization_dispute_resolution": "org_dispute",
	"previous_contact_followup": "previous", "friend_welfare_visit": "friend",
}

// worldEventGiverLevel (2.2.58): personal favours come from people who know the player well enough (the
// relationship levels ViceNet already has; anything else needs only a contact who isn't an enemy).
var worldEventGiverLevel = map[string]string{
	"friend_welfare_visit": "friend", "previous_contact_followup": "acquaintance", "landlord_introduction": "friend", "landlord_dispute": "friend",
	"property_inspection": "acquaintance", "organization_member_intro": "friend", "crew_leader_intro": "friend", "political_reception_invitation": "acquaintance",
}

func giverLevelFits(tpl string, g NPC) string {
	need := worldEventGiverLevel[tpl]
	if need == "" || g.Key == "" {
		return ""
	}
	if lv := relationLevel(getRelation(g.Key, "player")); relLevelRank(lv) < relLevelRank(need) {
		return fmt.Sprintf("%s doesn't know %s well enough for that (%s; it needs %s)", g.Name, playerName(), firstNonEmpty(lv, "strangers"), need)
	}
	return ""
}

func worldEventByID(id string) (worldEventTpl, bool) {
	for _, t := range worldEventTpls {
		if t.ID == id {
			return t, true
		}
	}
	return worldEventTpl{}, false
}

// wevCand: one person an event could be about, with the records that come with them.
type wevCand struct {
	Actor  string   // registry actor or ViceNet ID
	About  string   // "Title: Name" as the prompt says it
	Props  []string // properties bound with them
	Org    string
	Parent string // the earlier job (previous_contact_followup)
	Extra  string // more for the hint (the earlier job, the asking price...)
	Price  int
	W      float64
}

var (
	wevMu     sync.Mutex
	wevRecent []string // the last world templates used
	wevPeople []string // the last people events were about
)

// worldEventRecent: used lately (not offered again for a while: 6 templates, 8 people).
func worldEventRecent(id string) bool {
	wevMu.Lock()
	defer wevMu.Unlock()
	for _, r := range wevRecent {
		if r == id {
			return true
		}
	}
	return false
}

func worldEventUsed(id, actor string) {
	wevMu.Lock()
	defer wevMu.Unlock()
	wevRecent = append(wevRecent, id)
	if len(wevRecent) > 6 {
		wevRecent = wevRecent[len(wevRecent)-6:]
	}
	if actor != "" {
		wevPeople = append(wevPeople, actor)
		if len(wevPeople) > 8 {
			wevPeople = wevPeople[len(wevPeople)-8:]
		}
	}
}

func wevPersonRecent(actor string) bool {
	wevMu.Lock()
	defer wevMu.Unlock()
	for _, r := range wevPeople {
		if r == actor {
			return true
		}
	}
	return false
}

// wevEnv: what weighting needs, read once.
type wevEnv struct {
	giver     NPC
	gx, gy    float64
	gids      map[string]bool    // the giver's registry IDs
	knows     map[string]float64 // people the giver knows: key -> familiarity
	busy      map[string]bool    // ViceNet IDs and keys with a job going, or in one
	prevQuest map[string]Quest   // ViceNet ID -> the last finished job they were in
}

func newWevEnv(g NPC) *wevEnv {
	e := &wevEnv{giver: g, gids: map[string]bool{}, knows: map[string]float64{}, busy: map[string]bool{}, prevQuest: map[string]Quest{}}
	if h := homeOf(g); h != nil {
		e.gx, e.gy = h.X, h.Y
	}
	if g.Key != "" {
		for _, r := range allRelations() {
			switch {
			case r.A == g.Key && r.B != "player":
				e.knows[r.B] = r.Familiarity
			case r.B == g.Key && r.A != "player":
				e.knows[r.A] = r.Familiarity
			}
		}
	}
	for _, q := range allQuests() {
		people := questActorSet(&q)
		switch q.Status {
		case QPending, QAccepted, QInProgress:
			e.busy[q.GiverKey], e.busy[q.GiverID] = true, true
			for p := range people {
				e.busy[p] = true
			}
		case QCompleted:
			people[q.GiverID] = true
			for p := range people {
				if old, ok := e.prevQuest[p]; !ok || q.EndedAt.After(old.EndedAt) {
					e.prevQuest[p] = q
				}
			}
		}
	}
	if g.VNID != "" {
		wrMu.Lock()
		for _, x := range actorIDsForVNLocked(g.VNID) {
			e.gids[x] = true
		}
		wrMu.Unlock()
	}
	return e
}

// weigh: how well a person fits (0 = not at all: dead, busy, an enemy, the giver themselves). Never under wrMu.
func (e *wevEnv) weigh(actor string, x, y float64) float64 {
	if e.gids[actor] || actor == "player" {
		return 0
	}
	v, ok := actorView(actor)
	if !ok || v.Dead {
		return 0
	}
	w := 1.0
	if v.VN != "" {
		n, ok := personaByID(v.VN)
		if !ok || n.Deceased || e.busy[v.VN] || e.busy[n.Key] || n.Following || n.Guard {
			return 0
		}
		r := getRelation(n.Key, "player")
		if relationLevel(r) == "enemy" {
			return 0
		}
		if r.Affinity > 0 {
			w += math.Min(r.Affinity, 100) / 40
		}
		w += math.Min(r.Familiarity, 4) * 0.4
		if f := e.knows[n.Key]; f > 0 {
			w += 1.5 + math.Min(f, 4)*0.3
		}
		if _, ok := e.prevQuest[v.VN]; ok {
			w += 1
		}
	}
	if (x != 0 || y != 0) && (e.gx != 0 || e.gy != 0) {
		if d := math.Hypot(x-e.gx, y-e.gy); d < 800 {
			w += 1.5
		} else if d < 2000 {
			w += 0.5
		}
	}
	if wevPersonRecent(actor) {
		w *= 0.2
	}
	return w
}

func wevPick(l []wevCand) (wevCand, bool) {
	tot := 0.0
	for _, c := range l {
		tot += c.W
	}
	if tot <= 0 {
		return wevCand{}, false
	}
	r := rand.Float64() * tot
	for _, c := range l {
		if r < c.W {
			return c, true
		}
		r -= c.W
	}
	return l[len(l)-1], true
}

// worldEventPerson: the real person an event is about (an office holder, or a gang's leader), or "". Kept for the
// API and tests: the candidates' pick, with no particular giver.
func worldEventPerson(t worldEventTpl) (id, about string) {
	c, ok := wevCandidate(t, newWevEnv(NPC{}))
	if !ok {
		return "", ""
	}
	return c.Actor, c.About
}

// wevCandidates: everyone an event could be about, weighted. Nobody dead, busy, an enemy, or unrelated.
func wevCandidates(t worldEventTpl, e *wevEnv) []wevCand {
	type raw struct {
		c    wevCand
		x, y float64
	}
	var rs []raw
	worldEnsure()
	wrMu.Lock()
	propXY := func(id string) (float64, float64) {
		if p := wr.Props[id]; p != nil {
			return p.X, p.Y
		}
		return 0, 0
	}
	ownedBy := func(owner string, need func(WRProperty) bool) []string {
		var out []string
		for _, id := range wrSortedPropIDsLocked() {
			var p WRProperty
			if effectiveLocked("property", id, &p) && p.OwnerID == owner && p.ProviderRemovedBy == "" && (need == nil || need(p)) {
				out = append(out, id)
			}
		}
		return out
	}
	commercial := func(p WRProperty) bool {
		return p.Type == "commercial" || p.Type == "warehouse" || p.Type == "garage" || p.Type == "nightlife" || p.Type == "hotel" || p.Type == "vacant_land"
	}
	ownerPerson := func(owner string) string { // the person who speaks for an owner: themselves, or the company's head
		if o := wr.Orgs[owner]; o != nil {
			var eo WROrg
			effectiveLocked("organization", owner, &eo)
			return eo.LeaderID
		}
		if wr.Actors[owner] != nil || strings.HasPrefix(owner, "vn-") {
			return owner
		}
		return ""
	}
	kind := worldEventKind[t.ID]
	switch {
	case len(t.Offices) > 0:
		for _, oid := range t.Offices {
			var o WROffice
			if effectiveLocked("government_office", oid, &o) && o.HolderID != "" {
				if v, ok := actorViewLocked(o.HolderID); ok && !v.Dead {
					x, y := propXY(o.PropertyID)
					c := wevCand{Actor: o.HolderID, About: o.Title + ": " + v.Name, Org: o.OrgID}
					if o.PropertyID != "" {
						c.Props = []string{o.PropertyID}
					}
					rs = append(rs, raw{c, x, y})
				}
			}
		}
	case t.Gang:
		for _, id := range wrSortedOrgIDsLocked() {
			var o WROrg
			if isGangType(wr.Orgs[id].Type) && effectiveLocked("organization", id, &o) && o.LeaderID != "" {
				if v, ok := actorViewLocked(o.LeaderID); ok && !v.Dead {
					x, y := 0.0, 0.0
					for _, tr := range wr.Terrs {
						if tr.OrgID == id {
							x, y = tr.X, tr.Y
							break
						}
					}
					rs = append(rs, raw{wevCand{Actor: o.LeaderID, About: o.Name + "'s leader: " + v.Name, Org: id}, x, y})
				}
			}
		}
	case kind == "investor" || kind == "investor2":
		for _, aid := range wrSortedActorIDsLocked() {
			a := wr.Actors[aid]
			if a.Occupation != "Property Investor" {
				continue
			}
			props := ownedBy(aid, func(p WRProperty) bool { return p.Place != "" })
			if len(props) == 0 || (kind == "investor2" && len(props) < 2) {
				continue
			}
			if len(props) > 2 {
				props = props[:2]
			}
			v, ok := actorViewLocked(aid)
			if !ok || v.Dead {
				continue
			}
			x, y := propXY(props[0])
			rs = append(rs, raw{wevCand{Actor: aid, About: "property investor: " + v.Name, Props: props}, x, y})
		}
	case kind == "property_owner" || kind == "commercial_owner":
		for _, id := range wcNearbyPropsLocked(e.gx, e.gy, 2500, 30, "") {
			var p WRProperty
			effectiveLocked("property", id, &p)
			if p.OwnerID == "player" || p.PublicKnownOwner || p.Place == "" || p.Access == "private_residence" || (kind == "commercial_owner" && !commercial(p)) || playerRunsBusinessIn(p) {
				continue
			}
			who := ownerPerson(p.OwnerID)
			if who == "" {
				continue
			}
			v, ok := actorViewLocked(who)
			if !ok || v.Dead {
				continue
			}
			c := wevCand{Actor: who, About: "owner of " + p.Name + ": " + v.Name, Props: []string{id}}
			if kind == "commercial_owner" {
				c.Price = askingPrice(p)
				c.Extra = fmt.Sprintf("The asking price for %s (%s): $%d.", p.Name, p.ID, c.Price)
			}
			rs = append(rs, raw{c, p.X, p.Y})
		}
	case kind == "landlord":
		// the giver's own place (home or work), rented: its owner or manager from the record
		for _, id := range wcNearbyPropsLocked(e.gx, e.gy, 60, 3, "") {
			var p WRProperty
			effectiveLocked("property", id, &p)
			if e.gids[p.OwnerID] || p.OwnerID == "player" || p.PublicKnownOwner {
				continue
			}
			who := p.ManagerID
			if who == "" || e.gids[who] {
				who = ownerPerson(p.OwnerID)
			}
			if v, ok := actorViewLocked(who); ok && !v.Dead && who != "" {
				rs = append(rs, raw{wevCand{Actor: who, About: "the landlord of " + p.Name + ": " + v.Name, Props: []string{id}}, p.X, p.Y})
			}
		}
	case kind == "giver_property":
		// the giver owns or manages it: they're the person met
		for _, id := range wrSortedPropIDsLocked() {
			var p WRProperty
			effectiveLocked("property", id, &p)
			if p.Place != "" && (e.gids[p.OwnerID] || e.gids[p.ManagerID]) {
				rs = append(rs, raw{wevCand{Actor: e.giver.VNID, About: "the owner of " + p.Name + ": " + e.giver.Name, Props: []string{id}}, p.X, p.Y})
			}
		}
	case kind == "executive":
		for _, id := range wrSortedOrgIDsLocked() {
			var o WROrg
			if effectiveLocked("organization", id, &o) && (o.Type == "corporation" || o.Type == "business") && o.LeaderID != "" {
				if v, ok := actorViewLocked(o.LeaderID); ok && !v.Dead {
					var props []string
					x, y := 0.0, 0.0
					if l := ownedBy(id, func(p WRProperty) bool { return p.Place != "" }); len(l) > 0 {
						props = l[:1]
						x, y = propXY(l[0])
					}
					rs = append(rs, raw{wevCand{Actor: o.LeaderID, About: "head of " + o.Name + ": " + v.Name, Org: id, Props: props}, x, y})
				}
			}
		}
	case kind == "org" || kind == "org_member" || kind == "org_dispute":
		rivals := map[string]bool{}
		for _, r := range wr.Rels {
			if r.Rel == "rival" || r.Rel == "hostile" {
				rivals[r.Src], rivals[r.Tgt] = true, true
			}
		}
		for _, id := range wrSortedOrgIDsLocked() {
			var o WROrg
			if !effectiveLocked("organization", id, &o) || o.Type == "player_crew" || strings.HasPrefix(o.Type, "government") || o.Type == "department" {
				continue
			}
			if kind == "org_dispute" && !rivals[id] {
				continue
			}
			pick := o.LeaderID
			if kind == "org_member" {
				for _, m := range orgMembersLocked(id, 6) {
					if m.ID != o.LeaderID && !m.Dead {
						pick = m.ID
						break
					}
				}
			}
			if pick == "" {
				continue
			}
			if v, ok := actorViewLocked(pick); ok && !v.Dead {
				c := wevCand{Actor: pick, About: o.Name + ": " + v.Name, Org: id}
				for _, a := range wr.Affils { // the giver's own organization: more likely
					if e.gids[a.ActorID] && a.OrgID == id && a.Ended == "" {
						c.W = 2
					}
				}
				rs = append(rs, raw{c, 0, 0})
			}
		}
	case kind == "business_person":
		for _, id := range wrSortedOrgIDsLocked() {
			var o WROrg
			if effectiveLocked("organization", id, &o) && (o.Type == "corporation" || o.Type == "business") && o.LeaderID != "" {
				if v, ok := actorViewLocked(o.LeaderID); ok && !v.Dead {
					rs = append(rs, raw{wevCand{Actor: o.LeaderID, About: "runs " + o.Name + ": " + v.Name, Org: id}, 0, 0})
				}
			}
		}
	}
	wrMu.Unlock()
	switch kind {
	case "business_person": // and the people the player knows who run a business
		for _, n := range personas() {
			oc := strings.ToLower(n.Occupation)
			if n.VNID != "" && (strings.Contains(oc, "owner") || strings.Contains(oc, "business") || strings.Contains(oc, "manager") || strings.Contains(oc, "entrepreneur")) {
				rs = append(rs, raw{wevCand{Actor: n.VNID, About: n.Occupation + ": " + n.Name}, 0, 0})
			}
		}
	case "executive": // a wealthy contact
		for _, n := range personas() {
			if n.VNID != "" && n.Bio != nil && n.Bio.Address != nil && n.Bio.Address.Wealth == "high" && getRelation(n.Key, "player").Contact {
				rs = append(rs, raw{wevCand{Actor: n.VNID, About: firstNonEmpty(n.Occupation, "a wealthy contact") + ": " + n.Name}, 0, 0})
			}
		}
	case "friend": // the giver's own friends and family
		for k, f := range e.knows {
			if f < 1 {
				continue
			}
			n, ok := personaByKey(k)
			if !ok || n.VNID == "" || n.Deceased {
				continue
			}
			if r := getRelation(e.giver.Key, k); r.Affinity < 15 {
				continue
			}
			about := n.Name
			if n.Occupation != "" {
				about = n.Occupation + ": " + n.Name
			}
			rs = append(rs, raw{wevCand{Actor: n.VNID, About: "someone " + firstNonEmpty(strings.Fields(e.giver.Name + " x")[0], "the giver") + " cares about, " + about}, 0, 0})
		}
	case "previous":
		for vn, q := range e.prevQuest {
			if !strings.HasPrefix(vn, "vn-") || vn == e.giver.VNID || q.Hangout != nil && len(q.Objectives) == 0 {
				continue
			}
			n, ok := personaByID(vn)
			if !ok || n.Deceased {
				continue
			}
			rs = append(rs, raw{wevCand{Actor: vn, About: n.Name, Parent: q.ID, Extra: fmt.Sprintf("The earlier job: \"%s\" (%s), which %s.", q.Title, q.ID, questOutcomeWords(q))}, 0, 0})
		}
	}
	var out []wevCand
	seen := map[string]bool{}
	for _, r := range rs {
		if seen[r.c.Actor] {
			continue
		}
		seen[r.c.Actor] = true
		base := r.c.W
		w := e.weigh(r.c.Actor, r.x, r.y)
		if kind == "giver_property" && r.c.Actor == e.giver.VNID {
			w = 1 // the giver themselves, by design
		}
		if w <= 0 {
			continue
		}
		r.c.W = w + base
		out = append(out, r.c)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Actor < out[j].Actor })
	return out
}

// wevBest: the best fit (ties: the lower ID): the preview's deterministic pick.
func wevBest(l []wevCand) (wevCand, bool) {
	if len(l) == 0 {
		return wevCand{}, false
	}
	b := l[0]
	for _, c := range l[1:] {
		if c.W > b.W || (c.W == b.W && c.Actor < b.Actor) {
			b = c
		}
	}
	return b, b.W > 0
}

func wevCandidate(t worldEventTpl, e *wevEnv) (wevCand, bool) {
	return wevPick(wevCandidates(t, e))
}

// questOutcomeWords: how a finished job ended, in plain words.
func questOutcomeWords(q Quest) string {
	if q.WorldCtx != nil && q.WorldCtx.Outcome != "" {
		return q.WorldCtx.Outcome
	}
	switch q.Status {
	case QCompleted:
		return "went well"
	case QFailed:
		return "fell through"
	}
	return "ended"
}

// askingPrice: a property's deterministic asking price (by type and district wealth): the same each time.
func askingPrice(p WRProperty) int {
	base := map[string]int{"commercial": 180000, "warehouse": 240000, "garage": 150000, "nightlife": 320000, "hotel": 650000, "vacant_land": 90000}[p.Type]
	if base == 0 {
		base = 200000
	}
	r := int(seeded(chainSeed()+p.ID, "price") % 60)
	return (base * (70 + r) / 100) / 1000 * 1000
}

func wrSortedOrgIDsLocked() []string {
	ids := make([]string, 0, len(wr.Orgs))
	for id := range wr.Orgs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func wrSortedActorIDsLocked() []string {
	ids := make([]string, 0, len(wr.Actors))
	for id := range wr.Actors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ensureGangLeaders: a game gang with no leader on record gets a lightweight one (procedural, and marked so: never
// presented as the game's own information), once.
func ensureGangLeaders() {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	changed := false
	for _, o := range wr.Orgs {
		if o.Source != "native_game" || o.LeaderID != "" || o.Vacant {
			continue
		}
		a := newLazyActorLocked("leader:"+o.ID, "Gang Leader", o.ID, "", "upper")
		if len(o.NativeModels) > 0 {
			hasF := false
			for _, m := range o.NativeModels {
				if strings.HasPrefix(m, "g_f_") {
					hasF = true
				}
			}
			if !hasF {
				a.Male = true // the gang's models are men's: its leader's look has to come from them
				a.First, a.Last = lazyName("leader:"+o.ID, true)
			}
		}
		o.LeaderID, o.LeaderSource = a.ID, "procedural"
		o.Roles[a.ID] = "leader"
		wr.Affils["aff_"+a.ID+"_gang"] = &WRAffiliation{ID: "aff_" + a.ID + "_gang", ActorID: a.ID, OrgID: o.ID, Kind: "gang", Role: "leader", Since: wrNow(), Source: "procedural"}
		changed = true
	}
	if changed {
		saveWorldLocked()
	}
}

// worldEventOpts (2.2.58): how an event is run: from the dashboard (a chosen person, property or organization,
// offered or started at once) or by the scheduler (all empty).
type worldEventOpts struct {
	Template, GiverKey, TargetID, PropertyID, OrgID string
	Start                                           bool   // taken on at once (dashboard: start) instead of offered
	ParentQuestID                                   string // a follow-up
	Agreement                                       *QuestWorldCtx
	Category                                        string // a random one from this category
	Preview                                         bool   // deterministic (the best fit, not a weighted draw), nothing made
}

// worldEventPlan: what an event would be: the template, giver, person, records and the hint, without IntelEngine
// or spawning anyone (the dashboard's preview, and the first half of running one).
type worldEventPlan struct {
	Template   string   `json:"templateId"`
	Name       string   `json:"name"`
	Category   string   `json:"category"`
	Blocks     []string `json:"blocks"`
	GiverKey   string   `json:"giverKey"`
	GiverName  string   `json:"giverName"`
	TargetID   string   `json:"targetActorId"`
	Target     string   `json:"target"`
	Properties []string `json:"propertyIds"`
	OrgID      string   `json:"organizationId,omitempty"`
	Parent     string   `json:"parentQuestId,omitempty"`
	Price      int      `json:"agreedPrice,omitempty"`
	Hint       string   `json:"hint"`
	Candidates int      `json:"candidates"`
	Encounter  bool     `json:"visit"`
}

func planWorldEvent(o worldEventOpts) (worldEventPlan, error) {
	var l []worldEventTpl
	if o.Template != "" {
		x, ok := worldEventByID(o.Template)
		if !ok {
			return worldEventPlan{}, fmt.Errorf("no world event %q", o.Template)
		}
		l = []worldEventTpl{x}
	} else {
		for _, x := range worldEventTpls {
			if (o.Category == "" || x.Category == o.Category) && !worldEventRecent(x.ID) && worldEventKind[x.ID] != "purchase" {
				l = append(l, x)
			}
		}
		if !o.Preview {
			rand.Shuffle(len(l), func(i, j int) { l[i], l[j] = l[j], l[i] })
		}
	}
	var lastErr error = fmt.Errorf("no world event the game can check now")
	for _, t := range l {
		p, err := planOne(t, o)
		if err == nil {
			return p, nil
		}
		lastErr = err
		if o.Template != "" {
			break
		}
	}
	return worldEventPlan{}, lastErr
}

func planOne(t worldEventTpl, o worldEventOpts) (worldEventPlan, error) {
	if err := checkTemplateBlocks(t.Blocks); err != nil {
		return worldEventPlan{}, err
	}
	kind := worldEventKind[t.ID]
	if kind == "purchase" && o.Agreement == nil {
		return worldEventPlan{}, fmt.Errorf("%s only follows a viewing the player agreed to (with an agreed price)", t.Name)
	}
	if t.Gang && !o.Preview {
		ensureGangLeaders()
	}
	pick := wevPick
	if o.Preview {
		pick = wevBest
	}
	// the giver: the one asked for, else a contact (friends more often)
	var g NPC
	if o.GiverKey != "" {
		n, ok := personaByKey(o.GiverKey)
		if !ok {
			n, ok = personaByID(strings.TrimPrefix(o.GiverKey, "vn:"))
		}
		if !ok || n.Deceased {
			return worldEventPlan{}, fmt.Errorf("no living person %s", o.GiverKey)
		}
		if why := giverLevelFits(t.ID, n); why != "" {
			return worldEventPlan{}, fmt.Errorf("%s", why)
		}
		g = n
	} else if !t.Encounter {
		gs := intelGivers()
		if len(gs) == 0 {
			return worldEventPlan{}, fmt.Errorf("no contact to give a job")
		}
		var cs []wevCand
		for _, n := range gs {
			if giverLevelFits(t.ID, n) != "" {
				continue
			}
			w := 1.0
			if r := getRelation(n.Key, "player"); r.Affinity > 0 {
				w += r.Affinity / 30
			}
			cs = append(cs, wevCand{Actor: n.Key, W: w})
		}
		c, okc := pick(cs)
		if !okc {
			return worldEventPlan{}, fmt.Errorf("%s: none of your contacts knows you well enough for it", t.Name)
		}
		g, _ = personaByKey(c.Actor)
	}
	e := newWevEnv(g)
	var c wevCand
	switch {
	case kind == "purchase":
		a := o.Agreement
		if len(a.PropertyIDs) == 0 || a.AgreedPrice <= 0 {
			return worldEventPlan{}, fmt.Errorf("the agreement names no property or price")
		}
		if agreementExpired(a) {
			return worldEventPlan{}, fmt.Errorf("the agreement to buy expired")
		}
		pr, ok := propertyByID(a.PropertyIDs[0])
		if !ok || pr.OwnerID == "player" {
			return worldEventPlan{}, fmt.Errorf("the property isn't for sale any more")
		}
		seller := ""
		if len(a.ActorIDs) > 0 {
			seller = a.ActorIDs[0]
		}
		wrMu.Lock()
		owner := pr.OwnerID
		if org := wr.Orgs[owner]; org != nil {
			owner = org.LeaderID
		}
		wrMu.Unlock()
		if seller == "" || (!sameActor(seller, owner)) {
			return worldEventPlan{}, fmt.Errorf("the owner of %s changed since it was agreed: no sale", pr.Name)
		}
		v, _ := actorView(seller)
		c = wevCand{Actor: seller, About: "owner of " + pr.Name + ": " + v.Name, Props: []string{pr.ID}, Price: a.AgreedPrice, Parent: o.ParentQuestID,
			Extra: fmt.Sprintf("The agreed price: $%d, paid to %s (TransferMoney amount %d).", a.AgreedPrice, v.Name, a.AgreedPrice)}
	case o.TargetID != "":
		v, ok := actorView(o.TargetID)
		if !ok || v.Dead {
			return worldEventPlan{}, fmt.Errorf("%s isn't a living person on record", o.TargetID)
		}
		c = wevCand{Actor: o.TargetID, About: v.Name, W: 1}
		// the records that go with them, when the template has them
		for _, x := range wevCandidates(t, e) {
			if sameActor(x.Actor, o.TargetID) {
				c = x
			}
		}
	default:
		cs := wevCandidates(t, e)
		if o.PropertyID != "" || o.OrgID != "" {
			var keep []wevCand
			for _, x := range cs {
				if (o.PropertyID == "" || containsStr(x.Props, o.PropertyID)) && (o.OrgID == "" || x.Org == o.OrgID) {
					keep = append(keep, x)
				}
			}
			cs = keep
		}
		x, ok := pick(cs)
		if !ok {
			if kind == "" && len(t.Offices) == 0 && !t.Gang {
				break // no particular person needed
			}
			return worldEventPlan{}, fmt.Errorf("%s: nobody on record fits it now (no one free, alive and connected)", t.Name)
		}
		c = x
	}
	if o.PropertyID != "" && !containsStr(c.Props, o.PropertyID) {
		c.Props = append([]string{o.PropertyID}, c.Props...)
	}
	if o.OrgID != "" && c.Org == "" {
		c.Org = o.OrgID
	}
	if t.Encounter && c.Actor == "" {
		return worldEventPlan{}, fmt.Errorf("%s: nobody on record holds the office it needs", t.Name)
	}
	p := worldEventPlan{Template: t.ID, Name: t.Name, Category: t.Category, Blocks: t.Blocks, GiverKey: g.Key, GiverName: g.Name,
		TargetID: c.Actor, Target: c.About, Properties: c.Props, OrgID: c.Org, Parent: firstNonEmpty(c.Parent, o.ParentQuestID), Price: c.Price, Encounter: t.Encounter}
	p.Candidates = len(wevCandidates(t, e))
	var hint []string
	if c.Actor != "" && !(kind == "giver_property") {
		ref := "rec:" + c.Actor
		if v, ok := actorView(c.Actor); ok && v.VN != "" {
			ref = v.VN
		}
		hint = append(hint, "The person it's about: "+c.About+" ("+ref+"). Use exactly them (actorId "+ref+"), never someone made up for the part.")
	}
	for _, pid := range c.Props {
		if pr, ok := propertyByID(pid); ok {
			s := fmt.Sprintf("Property %s (%s)", pr.Name, pr.ID)
			if pr.Place != "" {
				s += ", at the place \"" + pr.Place + "\" (use it as the step's location)"
			}
			if pr.Access != "" && pr.Access != "public" {
				s += "; not open to the public: meet outside"
			}
			hint = append(hint, s+".")
		}
	}
	if c.Extra != "" {
		hint = append(hint, c.Extra)
	}
	switch kind {
	case "executive", "purchase":
	default:
		if !strings.Contains(strings.Join(t.Blocks, ","), "CollectMoney") {
			hint = append(hint, "Reward: 0 unless it's paid work; what comes of it is contacts and goodwill.")
		}
	}
	p.Hint = strings.Join(hint, " ")
	return p, nil
}

func sameActor(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	va, ok1 := actorView(a)
	vb, ok2 := actorView(b)
	return ok1 && ok2 && va.VN != "" && va.VN == vb.VN
}

// runWorldEvent: IntelEngine writes the event as a job. tpl "" = one picked at random; giverKey "" = a contact
// (or, for a visit, the official themselves).
func runWorldEvent(tpl, giverKey string) (string, error) {
	return runWorldEventOpts(worldEventOpts{Template: tpl, GiverKey: giverKey})
}

func runWorldEventOpts(o worldEventOpts) (string, error) {
	p, err := planWorldEvent(o)
	if err != nil {
		return "", err
	}
	t, _ := worldEventByID(p.Template)
	sh := &intelShape{Name: t.Name, Blocks: t.Blocks, Seed: t.Seed, World: true, Encounter: t.Encounter, Hint: p.Hint,
		TemplateID: t.ID, ParentQuestID: p.Parent, BoundPropertyIDs: p.Properties}
	if p.OrgID != "" {
		sh.BoundOrganizationIDs = []string{p.OrgID}
	}
	if worldEventKind[t.ID] == "purchase" {
		sh.AgreedPrice = p.Price
	}
	if p.TargetID != "" && worldEventKind[t.ID] != "giver_property" {
		sh.BoundActorIDs = []string{p.TargetID}
	}
	sh.WorldContext = &worldCtx{Category: t.Category, TemplateID: t.ID, GiverID: p.GiverKey, TargetActorID: p.TargetID, OrganizationID: p.OrgID, PreviousQuestID: p.Parent}
	if len(p.Properties) > 0 {
		sh.WorldContext.PropertyID = p.Properties[0]
	}
	if t.Gang {
		sh.Source = "world:gang:" + t.ID
	}
	giverKey := p.GiverKey
	if t.Encounter {
		vn, err := wrResolveActor(p.TargetID, t.Name)
		if err != nil {
			return "", err
		}
		giverKey = "vn:" + vn
		sh.Hint = "You are writing it for " + p.Target + ", who is the giver and comes in person. Reward: 0 (an official visit)."
		sh.BoundActorIDs = nil
	}
	worldEventUsed(t.ID, p.TargetID)
	id, err := intelQuestShaped(giverKey, sh)
	if err != nil {
		return "", err
	}
	worldEnsure()
	wrMu.Lock()
	wr.EventQuests[id] = t.ID
	saveWorldLocked()
	wrMu.Unlock()
	if p.Price > 0 || o.Agreement != nil { // the agreed sale goes on the quest (verified on completion)
		questMu.Lock()
		if q := questByID[id]; q != nil && q.WorldCtx != nil {
			if o.Agreement != nil {
				q.WorldCtx.Agreement, q.WorldCtx.AgreedPrice, q.WorldCtx.AgreedUntil = o.Agreement.Agreement, o.Agreement.AgreedPrice, o.Agreement.AgreedUntil
			} else if worldEventKind[t.ID] == "commercial_owner" {
				q.WorldCtx.AgreedPrice = p.Price // the asking price the viewing names
			}
			saveQuestsLocked()
		}
		questMu.Unlock()
	}
	if o.Start && !t.Encounter {
		if _, err := decideQuest(id, "accept", "dashboard: start"); err != nil {
			docWrite("world", "world event "+id+": offered (couldn't start at once: "+err.Error()+")")
		}
	}
	docWrite("world", fmt.Sprintf("world event %s: %s (%s; %d candidates)", t.ID, id, p.Target, p.Candidates))
	return id, nil
}

var (
	wqeMu   sync.Mutex
	wqeSent = map[string]bool{} // questId/kind: each World Registry event once
)

// worldQuestEvent: a world event's job started or ended: its World Registry event, once. (2.2.58) The template
// comes from the quest itself when the mapping isn't saved yet (a visit starts before runWorldEvent returns).
func worldQuestEvent(kind string, q Quest) {
	wrMu.Lock()
	tid := wr.EventQuests[q.ID]
	wrMu.Unlock()
	if tid == "" && q.WorldCtx != nil {
		tid = q.TemplateID
	}
	if tid == "" {
		return
	}
	t, ok := worldEventByID(tid)
	if !ok {
		return
	}
	phase := ""
	switch kind {
	case "quest_started":
		phase = "start"
	case "quest_completed", "quest_failed", "quest_abandoned", "quest_expired":
		phase = "end"
	default:
		return
	}
	wqeMu.Lock()
	k := q.ID + "/" + phase
	dup := wqeSent[k]
	wqeSent[k] = true
	wqeMu.Unlock()
	if dup {
		return
	}
	data := map[string]any{"questId": q.ID, "event": tid, "templateId": tid, "category": t.Category, "giverId": q.GiverID, "parentQuestId": q.FollowUpOf}
	if q.WorldCtx != nil {
		data["propertyIds"], data["organizationIds"], data["actorIds"] = q.WorldCtx.PropertyIDs, q.WorldCtx.OrganizationIDs, q.WorldCtx.ActorIDs
	}
	if phase == "start" {
		worldEvent(t.Start, data, t.Name+" started: "+q.Title)
		return
	}
	data["outcome"] = kind
	worldEvent(t.Done, data, t.Name+" ended ("+strings.TrimPrefix(kind, "quest_")+"): "+q.Title)
}
