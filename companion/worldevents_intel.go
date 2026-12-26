package main

// (2.2.56) IntelEngine's political, government, property and gang events: ready job shapes that use the World
// Registry's real officials, organizations and properties (never a newly invented office holder or gang), on the
// quest system, so each step completes only on what really happens (a talk with a topic needs that topic).
// Rewards are often contacts, introductions and goodwill, not cash.

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
)

type worldEventTpl struct {
	ID, Name, Category string
	Blocks             []string
	Seed               string
	Encounter          bool     // the official comes to the player (they're the giver)
	Offices            []string // offices whose holder it's about (first one with a holder)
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
}

func worldEventByID(id string) (worldEventTpl, bool) {
	for _, t := range worldEventTpls {
		if t.ID == id {
			return t, true
		}
	}
	return worldEventTpl{}, false
}

// worldEventPerson: the real person an event is about (an office holder, or a gang's leader), or "".
func worldEventPerson(t worldEventTpl) (id, about string) {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	for _, oid := range t.Offices {
		var e WROffice
		if effectiveLocked("government_office", oid, &e) && e.HolderID != "" {
			if v, ok := actorViewLocked(e.HolderID); ok && !v.Dead {
				return e.HolderID, e.Title + ": " + v.Name
			}
		}
	}
	if t.Gang {
		var gs []WROrg
		for _, o := range wr.Orgs {
			var e WROrg
			if isGangType(o.Type) && effectiveLocked("organization", o.ID, &e) && e.LeaderID != "" {
				gs = append(gs, e)
			}
		}
		sort.Slice(gs, func(i, j int) bool { return gs[i].ID < gs[j].ID })
		if len(gs) > 0 {
			g := gs[rand.Intn(len(gs))]
			if v, ok := actorViewLocked(g.LeaderID); ok && !v.Dead {
				return g.LeaderID, g.Name + "'s leader: " + v.Name
			}
		}
	}
	return "", ""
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

// runWorldEvent: IntelEngine writes the event as a job. tpl "" = one picked at random; giverKey "" = a contact
// (or, for a visit, the official themselves).
func runWorldEvent(tpl, giverKey string) (string, error) {
	var t worldEventTpl
	if tpl == "" {
		l := append([]worldEventTpl(nil), worldEventTpls...)
		rand.Shuffle(len(l), func(i, j int) { l[i], l[j] = l[j], l[i] })
		for _, x := range l {
			if checkTemplateBlocks(x.Blocks) == nil {
				t = x
				break
			}
		}
	} else {
		x, ok := worldEventByID(tpl)
		if !ok {
			return "", fmt.Errorf("no world event %q", tpl)
		}
		t = x
	}
	if t.ID == "" {
		return "", fmt.Errorf("no world event the game can check now")
	}
	if err := checkTemplateBlocks(t.Blocks); err != nil {
		return "", err
	}
	if t.Gang {
		ensureGangLeaders()
	}
	who, about := worldEventPerson(t)
	if (len(t.Offices) > 0 || t.Gang) && who == "" {
		return "", fmt.Errorf("%s: nobody on record holds the office (or leads a gang) it needs", t.Name)
	}
	sh := &intelShape{Name: t.Name, Blocks: t.Blocks, Seed: t.Seed, World: true, Encounter: t.Encounter}
	if t.Gang {
		sh.Source = "world:gang:" + t.ID
	}
	if who != "" {
		ref := "rec:" + who
		if v, ok := actorView(who); ok && v.VN != "" {
			ref = v.VN
		}
		sh.Hint = "The person it's about: " + about + " (" + ref + "). Use exactly them (actorId " + ref + "), never someone made up for the part. Reward: 0 unless it's paid work; what comes of it is contacts and goodwill."
	}
	if t.Encounter {
		vn, err := wrResolveActor(who, t.Name)
		if err != nil {
			return "", err
		}
		giverKey = "vn:" + vn
		sh.Hint = "You are writing it for " + about + ", who is the giver and comes in person. Reward: 0 (an official visit)."
	}
	id, err := intelQuestShaped(giverKey, sh)
	if err != nil {
		return "", err
	}
	worldEnsure()
	wrMu.Lock()
	wr.EventQuests[id] = t.ID
	saveWorldLocked()
	wrMu.Unlock()
	docWrite("world", fmt.Sprintf("world event %s: %s (%s)", t.ID, id, about))
	return id, nil
}

// worldQuestEvent: a world event's job started or ended: its World Registry event.
func worldQuestEvent(kind string, q Quest) {
	wrMu.Lock()
	tid := wr.EventQuests[q.ID]
	wrMu.Unlock()
	if tid == "" {
		return
	}
	t, ok := worldEventByID(tid)
	if !ok {
		return
	}
	data := map[string]any{"questId": q.ID, "event": tid, "category": t.Category, "giverId": q.GiverID}
	switch kind {
	case "quest_started":
		worldEvent(t.Start, data, t.Name+" started: "+q.Title)
	case "quest_completed", "quest_failed", "quest_abandoned", "quest_expired":
		data["outcome"] = kind
		worldEvent(t.Done, data, t.Name+" ended ("+strings.TrimPrefix(kind, "quest_")+"): "+q.Title)
	}
}
