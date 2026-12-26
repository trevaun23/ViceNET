package main

// (2.2.58) Business visit scenarios with the people who really exist: a customer who has been to the place before,
// the building's actual owner, a registered company's head, a department official, an employee's acquaintance,
// an organization's own representative. Each runs inside the usual business visit (the same plan, stages,
// decision, outcomes, quest and timeline); only who comes and why is chosen here. The one doing the talking is
// that real person (brought into the game as themselves); a scenario whose person doesn't exist isn't offered,
// with the reason, rather than made up.

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"time"
)

type bizScenario struct {
	ID, Name, Kind string // Kind: the visit kind it runs as (models, lifecycle, history)
	Seed           string // what it's about (with %s for the visitor's line)
	NoMoneyNow     bool   // nothing is paid at the visit (a booking pays after the event)
}

var bizScenarios = []bizScenario{
	{"returning_customer", "Returning customer", "business_visit", "SCENARIO returning_customer: %s has been here before and comes back for more of what the place really offers. Accept: they buy or book it (the money is what they pay the place, plainly). Refuse: they leave without buying.", false},
	{"customer_referral", "Customer referral", "business_visit", "SCENARIO customer_referral: %s, who's been here before, brings someone they know to try the place. Accept: the new person becomes a customer (what they buy). Refuse: they both leave.", false},
	{"private_event_booking", "Private event booking", "opportunity", "SCENARIO private_event_booking: %s wants to book the place for an event that fits what it really is. Accept: the booking is agreed, and the follow_up is receiving their guests on the day; nothing is paid today (they pay after the event). Refuse: the negotiation ends.", true},
	{"corporate_client_visit", "Corporate client", "opportunity", "SCENARIO corporate_client_visit: %s wants services that match what the place really offers, for their company. Accept: a commercial agreement (what it is, plainly), maybe a follow-up assignment. Refuse: they leave.", false},
	{"government_service_request", "Government service request", "business_visit", "SCENARIO government_service_request: %s needs a service the place really provides, for their department. Accept: the place does it (the money is the department's payment, plainly). Refuse: they go elsewhere.", false},
	{"property_owner_visit", "Property owner visit", "business_visit", "SCENARIO property_owner_visit: %s comes about a matter with the building (repairs, the lease terms, plans for the property). No rent is owed and nobody claims there is any. Accept: it's settled, or a follow_up to look at another property of theirs. Refuse: no agreement.", true},
	{"investor_proposal", "Investor proposal", "opportunity", "SCENARIO investor_proposal: %s has an opportunity involving a real business or property (named below). Nothing changes hands today. Accept: the follow_up is a meeting or a property viewing. Refuse: they leave it there.", true},
	{"professional_networking_visit", "Professional networking visit", "opportunity", "SCENARIO professional_networking_visit: %s brings a business associate to meet the owner, someone who could become a useful contact. Accept: an introduction and a future opportunity (the follow_up). Refuse: they leave on good terms.", true},
	{"employee_referral_visit", "Employee referral", "business_visit", "SCENARIO employee_referral_visit: %s knows someone who works here (named below) and comes about a service or the chance of a job. Nobody is hired today: if it's about work, accept means they'll be considered through the usual hiring. Refuse: they leave.", true},
	{"organization_representative_visit", "Organization representative", "business_visit", "SCENARIO organization_representative_visit: %s speaks for their organization (named below) about services, an event booking or an arrangement with the place. They come to talk, not to threaten. Accept: the arrangement (plainly). Refuse: they leave.", false},
	{"previous_customer_complaint", "Business complaint", "customer_trouble", "SCENARIO previous_customer_complaint: %s had a bad experience here before (below) and comes to talk about it. Outcomes: resolved, an apology accepted, or they leave unhappy. No refund unless the owner offers one.", true},
	{"official_courtesy_visit", "Official courtesy visit", "business_visit", "SCENARIO official_courtesy_visit: %s drops by as a courtesy, friendly and professional: no inspection, no demand, no money. Accept: a better relationship, maybe an invitation or introduction (the follow_up). Refuse: they leave politely.", true},
}

func bizScenarioByID(id string) (bizScenario, bool) {
	for _, s := range bizScenarios {
		if s.ID == id {
			return s, true
		}
	}
	return bizScenario{}, false
}

// bizVisitorSel: who comes, for a scenario.
type bizVisitorSel struct {
	Keys      []string `json:"keys"`  // ViceNet people (the leader first)
	Names     []string `json:"names"` // their names
	About     string   `json:"about"` // the leader as the plan says it
	Extra     string   `json:"extra,omitempty"`
	Org       string   `json:"organizationId,omitempty"`
	Prop      string   `json:"propertyId,omitempty"`
	Rec       string   `json:"recordActorId,omitempty"` // the registry person they are, when they come from it
	Occupancy string   `json:"occupation,omitempty"`
}

var bizNotCustomerRe = regexp.MustCompile(`(?i)\b(you sold|you own|you bought|your building|your property|at work at|you're one of)\b`)

var bizBadMemRe = regexp.MustCompile(`(?i)\b(refused|turned (me )?away|rude|overcharg\w*|ripped off|bad service|cold food|wait(ed)? forever|complain\w*|angry|insult\w*|thrown out|kicked out)\b`)

// bizFree: a person who can come now: alive, kept, not with the player, not working for them, not in a job or
// hangout going on.
func bizFree(n NPC, busy map[string]bool) bool {
	if n.Key == "" || n.VNID == "" || n.Deceased || n.Following || n.Guard || busy[n.Key] || busy[n.VNID] {
		return false
	}
	if e, ok := employeeByKey(n.Key); ok && e.Status == "active" {
		return false
	}
	if r := getRelation(n.Key, "player"); relationLevel(r) == "enemy" {
		return false
	}
	return true
}

func bizBusy() map[string]bool {
	busy := map[string]bool{}
	for _, q := range allQuests() {
		if q.Status == QPending || q.Status == QAccepted || q.Status == QInProgress {
			busy[q.GiverKey], busy[q.GiverID] = true, true
			for p := range questActorSet(&q) {
				busy[p] = true
			}
			if q.Hangout != nil {
				for _, k := range q.Hangout.Participants {
					busy[k] = true
				}
			}
		}
	}
	return busy
}

// bizMemoryAt: their latest memory of being at the place (or naming it), and whether it was a bad one.
func bizMemoryAt(n NPC, place string) (string, bool, bool) {
	low := strings.ToLower(place)
	for _, m := range memoriesOf(n.Key) {
		if (strings.EqualFold(m.Location, place) || strings.Contains(strings.ToLower(m.Content), low)) && !bizNotCustomerRe.MatchString(m.Content) {
			return m.Content, bizBadMemRe.MatchString(m.Content), true
		}
	}
	for i := len(n.Memories) - 1; i >= 0; i-- { // the short notes kept on them
		if m := n.Memories[i]; strings.Contains(strings.ToLower(m), low) && !bizNotCustomerRe.MatchString(m) {
			return m, bizBadMemRe.MatchString(m), true
		}
	}
	return "", false, false
}

// bizRecPerson: a registry person brought in as a full character (made once, then always the same one).
func bizRecPerson(actor, why string) (NPC, error) {
	vn, err := wrResolveActor(actor, why)
	if err != nil {
		return NPC{}, err
	}
	n, ok := personaByID(vn)
	if !ok {
		return NPC{}, fmt.Errorf("couldn't bring %s in", actor)
	}
	return n, nil
}

// bizScenarioVisitor: who'd come for this scenario at this place ("" reason = found). keyWant: a person chosen
// on the dashboard (checked against the scenario). Registry people are only resolved when resolve is true (a
// preview never makes anyone).
func bizScenarioVisitor(sc bizScenario, place string, keyWant, orgWant string, resolve bool) (bizVisitorSel, string) {
	x, y, ok := bizPlaceXY(place)
	if !ok {
		return bizVisitorSel{}, "nobody works for you at " + place
	}
	busy := bizBusy()
	pl, _ := nearestPlace(x, y)
	prop, hasProp := propertyAt(pl.X, pl.Y, firstNonEmpty(pl.Name, place), 40)
	if !hasProp {
		prop, hasProp = propertyAt(x, y, place, 40)
	}
	var sel bizVisitorSel
	if hasProp {
		sel.Prop = prop.ID
	}
	type cand struct {
		n     NPC
		w     float64
		about string
		extra string
	}
	var cs []cand
	personCand := func(n NPC, about, extra string, w float64) {
		if keyWant != "" && keyWant != n.Key && keyWant != n.VNID {
			return
		}
		if bizFree(n, busy) {
			cs = append(cs, cand{n, w, about, extra})
		}
	}
	type recCand struct {
		actor, about, org string
	}
	var rcs []recCand
	recCand1 := func(actor, about, org string) {
		v, ok := actorView(actor)
		if !ok || v.Dead {
			return
		}
		if keyWant != "" && keyWant != actor && keyWant != v.VN {
			return
		}
		if orgWant != "" && org != orgWant {
			return
		}
		if v.VN != "" {
			if n, ok := personaByID(v.VN); ok && !bizFree(n, busy) {
				return
			}
		}
		rcs = append(rcs, recCand{actor, about, org})
	}
	switch sc.ID {
	case "returning_customer", "customer_referral", "previous_customer_complaint":
		for _, n := range personas() {
			mem, bad, ok := bizMemoryAt(n, place)
			if !ok || (sc.ID == "previous_customer_complaint" && !bad) {
				continue
			}
			personCand(n, n.Name+" (has been to "+place+" before)", "What they remember of it: "+truncate(mem, 200), 1)
		}
	case "employee_referral_visit":
		all, _ := staffAt(place)
		for _, e := range all {
			for _, r := range allRelations() {
				other := ""
				if r.A == e.Key {
					other = r.B
				} else if r.B == e.Key {
					other = r.A
				}
				if other == "" || other == "player" || r.Familiarity < 1 {
					continue
				}
				if n, ok := personaByKey(other); ok {
					personCand(n, n.Name+" (knows "+e.Name+", who works here)", e.Name+" works at "+place+" as "+e.Role+".", 1+math.Min(r.Familiarity, 4)*0.3)
				}
			}
		}
	case "professional_networking_visit", "private_event_booking":
		for _, n := range personas() {
			oc := strings.ToLower(n.Occupation)
			biz := strings.Contains(oc, "owner") || strings.Contains(oc, "business") || strings.Contains(oc, "executive") || strings.Contains(oc, "manager") || strings.Contains(oc, "investor") || strings.Contains(oc, "entrepreneur") || strings.Contains(oc, "promoter") || strings.Contains(oc, "planner")
			rich := n.Bio != nil && n.Bio.Address != nil && n.Bio.Address.Wealth == "high"
			if !(biz || (sc.ID == "private_event_booking" && rich)) || !getRelation(n.Key, "player").Contact {
				continue
			}
			personCand(n, n.Name+" ("+firstNonEmpty(n.Occupation, "a wealthy contact")+")", "", 1)
		}
		if sc.ID == "private_event_booking" {
			worldEnsure()
			wrMu.Lock()
			for _, id := range wrSortedOrgIDsLocked() {
				var o WROrg
				if effectiveLocked("organization", id, &o) && (o.Type == "corporation" || o.Type == "business" || o.Type == "nonprofit" || o.Type == "community_organization") && o.LeaderID != "" {
					wrMu.Unlock()
					recCand1(o.LeaderID, "head of "+o.Name, id)
					wrMu.Lock()
				}
			}
			wrMu.Unlock()
		}
	case "corporate_client_visit", "investor_proposal":
		worldEnsure()
		var leads []recCand
		wrMu.Lock()
		for _, id := range wrSortedOrgIDsLocked() {
			var o WROrg
			if effectiveLocked("organization", id, &o) && (o.Type == "corporation" || o.Type == "business") && o.LeaderID != "" {
				leads = append(leads, recCand{o.LeaderID, "head of " + o.Name, id})
			}
		}
		if sc.ID == "investor_proposal" {
			for _, aid := range wrSortedActorIDsLocked() {
				if a := wr.Actors[aid]; a.Occupation == "Property Investor" {
					leads = append(leads, recCand{aid, "a property investor", ""})
				}
			}
		}
		wrMu.Unlock()
		for _, l := range leads {
			recCand1(l.actor, l.about, l.org)
		}
	case "government_service_request", "official_courtesy_visit":
		worldEnsure()
		var leads []recCand
		wrMu.Lock()
		for _, id := range wrSortedOfficeIDsLocked() {
			var o WROffice
			if !effectiveLocked("government_office", id, &o) || o.HolderID == "" {
				continue
			}
			dept := strings.HasPrefix(id, "office_dir_") || strings.HasSuffix(id, "_dir")
			near := false
			if pr := wr.Props[o.PropertyID]; pr != nil && (pr.X != 0 || pr.Y != 0) && math.Hypot(pr.X-x, pr.Y-y) < 3000 {
				near = true
			}
			local := strings.HasPrefix(id, "office_vc_")
			if (sc.ID == "government_service_request" && dept) || (sc.ID == "official_courtesy_visit" && (near || local)) {
				leads = append(leads, recCand{o.HolderID, o.Title, o.OrgID})
			}
		}
		wrMu.Unlock()
		for _, l := range leads {
			recCand1(l.actor, l.about, l.org)
		}
	case "property_owner_visit":
		if !hasProp {
			return sel, "the building at " + place + " isn't in the World Registry yet"
		}
		if prop.OwnerID == "player" {
			return sel, playerName() + " owns the building at " + place + ": there's no landlord to come"
		}
		who := prop.ManagerID
		about := "the property manager of " + prop.Name
		if who == "" || strings.HasPrefix(who, "vn-") && isEmployeeVN(who) {
			worldEnsure()
			wrMu.Lock()
			who = prop.OwnerID
			if o := wr.Orgs[who]; o != nil {
				var eo WROrg
				effectiveLocked("organization", who, &eo)
				who = eo.LeaderID
				about = "of " + o.Name + ", which owns " + prop.Name
			} else {
				about = "the owner of " + prop.Name
			}
			wrMu.Unlock()
		}
		if who == "" {
			return sel, "nobody on record speaks for the owner of " + prop.Name
		}
		recCand1(who, about, "")
	case "organization_representative_visit":
		worldEnsure()
		var leads []recCand
		wrMu.Lock()
		for _, id := range wrSortedOrgIDsLocked() {
			var o WROrg
			if !effectiveLocked("organization", id, &o) || o.Type == "player_crew" || strings.HasPrefix(o.Type, "government") || o.Type == "department" || o.Type == "political_party" {
				continue
			}
			for _, m := range orgMembersLocked(id, 4) {
				if !m.Dead && m.ID != "player" {
					leads = append(leads, recCand{m.ID, "speaking for " + o.Name, id})
					break
				}
			}
		}
		wrMu.Unlock()
		for _, l := range leads {
			recCand1(l.actor, l.about, l.org)
		}
	}
	// a person on record first comes as a full character only when it really runs
	if len(cs) == 0 && len(rcs) > 0 {
		sort.SliceStable(rcs, func(i, j int) bool { return rcs[i].actor < rcs[j].actor })
		r := rcs[rand.Intn(len(rcs))]
		if keyWant != "" {
			r = rcs[0]
		}
		v, _ := actorView(r.actor)
		sel.Rec, sel.Org = r.actor, r.org
		sel.About = v.Name + " (" + r.about + ")"
		sel.Names = []string{v.Name}
		if v.VN != "" {
			if n, ok := personaByID(v.VN); ok {
				sel.Keys = []string{n.Key}
			}
		}
		if resolve && len(sel.Keys) == 0 {
			n, err := bizRecPerson(r.actor, "a business visit at "+place)
			if err != nil {
				return sel, err.Error()
			}
			sel.Keys = []string{n.Key}
		}
	} else if len(cs) > 0 {
		tot := 0.0
		for _, c := range cs {
			tot += c.w
		}
		pick := cs[0]
		r := rand.Float64() * tot
		for _, c := range cs {
			if r < c.w {
				pick = c
				break
			}
			r -= c.w
		}
		sel.Keys, sel.Names, sel.About, sel.Extra = []string{pick.n.Key}, []string{pick.n.Name}, pick.about, pick.extra
	} else {
		return sel, map[string]string{
			"returning_customer":                "nobody kept on record has been to " + place + " before",
			"customer_referral":                 "nobody kept on record has been to " + place + " before",
			"previous_customer_complaint":       "nobody has a bad experience at " + place + " on record (nothing to complain about)",
			"employee_referral_visit":           "nobody your people at " + place + " know is free to come",
			"professional_networking_visit":     "none of your contacts is in business",
			"private_event_booking":             "none of your contacts or the registered organizations can book it",
			"corporate_client_visit":            "no registered company has a head on record",
			"investor_proposal":                 "no investor or company head on record",
			"government_service_request":        "no department official on record",
			"official_courtesy_visit":           "no local official on record",
			"organization_representative_visit": "no organization with people on record",
		}[sc.ID]
	}
	// a second person: someone the leader really knows
	if (sc.ID == "customer_referral" || sc.ID == "professional_networking_visit") && len(sel.Keys) == 1 {
		lead := sel.Keys[0]
		var best NPC
		bf := 0.0
		for _, r := range allRelations() {
			other := ""
			if r.A == lead {
				other = r.B
			} else if r.B == lead {
				other = r.A
			}
			if other == "" || other == "player" || r.Familiarity < 1 || r.Affinity < 0 {
				continue
			}
			if n, ok := personaByKey(other); ok && bizFree(n, busy) && r.Familiarity > bf {
				best, bf = n, r.Familiarity
			}
		}
		if best.Key == "" {
			return sel, sel.Names[0] + " knows nobody free to bring along"
		}
		sel.Keys = append(sel.Keys, best.Key)
		sel.Names = append(sel.Names, best.Name)
		sel.Extra = strings.TrimSpace(sel.Extra + " They bring " + best.Name + ", someone they know.")
	}
	if sel.Org != "" {
		worldEnsure()
		wrMu.Lock()
		if o := wr.Orgs[sel.Org]; o != nil {
			sel.Extra = strings.TrimSpace(sel.Extra + " Their organization: " + o.Name + " (" + o.Type + ").")
		}
		wrMu.Unlock()
	}
	if hasProp && (sc.ID == "property_owner_visit" || sc.ID == "investor_proposal") {
		sel.Extra = strings.TrimSpace(sel.Extra + fmt.Sprintf(" The building: %s, owned by %s.", prop.Name, func() string {
			worldEnsure()
			wrMu.Lock()
			defer wrMu.Unlock()
			return ownerWordsLocked(prop)
		}()))
	}
	return sel, ""
}

func isEmployeeVN(vn string) bool {
	if n, ok := personaByID(vn); ok {
		if e, ok := employeeByKey(n.Key); ok && e.Status == "active" {
			return true
		}
	}
	return false
}

// planBizScenario: the visit's plan, from the usual planner, with the scenario and the real visitor.
func planBizScenario(place string, sc bizScenario, sel bizVisitorSel, tod string) (bizPick, error) {
	seed := fmt.Sprintf(sc.Seed, sel.About)
	if sel.Extra != "" {
		seed += " " + sel.Extra
	}
	seed += " The people who come are those real people (" + strings.Join(sel.Names, " and ") + "): in the group, purpose and opener use no personal names (\"a returning customer\", \"a company head\"); they introduce themselves by their own names when they arrive."
	pick, err := planBizSeeded(place, sc.Kind, tod, seed)
	if err != nil {
		return pick, err
	}
	pick.Scenario, pick.VisitorKeys, pick.PropertyID, pick.OrgID = sc.ID, sel.Keys, sel.Prop, sel.Org
	pick.Count = len(sel.Keys)
	if pick.IfNoDo == "attack" { // these people came to talk: never a beating on a no
		pick.IfNoDo = "leave_angry"
	}
	if pick.IfNoDo == "" {
		pick.IfNoDo = "leave"
	}
	if sc.NoMoneyNow {
		pick.Amount, pick.Payer = 0, "none"
		if pick.Deal != "" && !strings.EqualFold(pick.Deal, "none") {
			pick.Deal = "nothing changes hands today (" + pick.Deal + ")"
		}
	}
	pick.Group = firstNonEmpty(strings.Join(sel.Names, " and "), pick.Group)
	if len(sel.Keys) > 0 { // their own car when they have one
		if n, ok := personaByKey(sel.Keys[0]); ok && n.Car != nil && n.Car.MK != "" {
			pick.CarMK = n.Car.MK
		}
	}
	return pick, nil
}

// startBizScenario: a scenario visit planned now at a place (the usual lifecycle: within 200 m they're brought in
// at once).
func startBizScenario(place, scen, visitor, org string) (string, error) {
	sc, ok := bizScenarioByID(scen)
	if !ok {
		return "", fmt.Errorf("no business visit scenario %q", scen)
	}
	x, y, ok := bizPlaceXY(place)
	if !ok {
		return "", fmt.Errorf("nobody works for you at %s", place)
	}
	bizMu.Lock()
	act := bizActiveLocked()
	for _, p := range bizPlans {
		if !p.Done && p.Announced.IsZero() && strings.EqualFold(p.Place, place) && p.Pick.Scenario != "" {
			act = p
		}
	}
	bizMu.Unlock()
	if act != nil {
		return "", fmt.Errorf("a visit is already going on or waiting at %s: it has to end first", act.Place)
	}
	sel, why := bizScenarioVisitor(sc, place, visitor, org, true)
	if why != "" {
		return "", fmt.Errorf("%s", why)
	}
	s := currentWorld()
	tod, day, h, m := "", "", 12, 0
	if s != nil {
		tod, day, h, m = fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M), gameDayKey(s), s.Clock.H, s.Clock.M
	}
	pick, err := planBizScenario(place, sc, sel, tod)
	if err != nil {
		return "", err
	}
	z := 0.0
	for _, w := range workplaces() {
		if strings.EqualFold(w.Name, place) {
			z = w.Z
		}
	}
	p := &bizPlan{Place: place, X: x, Y: y, Z: z, Day: day, Hour: h, Min: m, Pick: pick}
	bizMu.Lock()
	bizPlans = append(bizPlans, p)
	bizMu.Unlock()
	bizCheck = time.Time{}
	staffNudge()
	docWrite("intel", fmt.Sprintf("business visit scenario %s at %s: %s (%s)", sc.ID, place, pick.Group, pick.Purpose))
	return pick.Group + ": " + pick.Purpose, nil
}

// bizScenarioPreview: who would come and why it can or can't run, without the planner or anyone spawned.
func bizScenarioPreview(place, scen, visitor, org string) map[string]any {
	sc, ok := bizScenarioByID(scen)
	if !ok {
		return map[string]any{"ok": false, "reason": "no such scenario"}
	}
	sel, why := bizScenarioVisitor(sc, place, visitor, org, false)
	out := map[string]any{"scenario": sc.ID, "name": sc.Name, "kind": sc.Kind, "place": place, "ok": why == "", "reason": why, "visitors": orEmptyStrs(sel.Names),
		"about": sel.About, "extra": sel.Extra, "organizationId": sel.Org, "propertyId": sel.Prop, "noMoneyAtVisit": sc.NoMoneyNow}
	if sel.Rec != "" && len(sel.Keys) == 0 {
		out["note"] = "on record but not met yet: they'd be brought in as themselves when it runs"
	}
	return out
}

// cancelBizPlan: a visit not yet going on is called off (one already there ends through its own lifecycle).
func cancelBizPlan(place string) (string, error) {
	bizMu.Lock()
	defer bizMu.Unlock()
	for _, p := range bizPlans {
		if p.Done || !strings.EqualFold(p.Place, place) {
			continue
		}
		if p.Spawned {
			return "", fmt.Errorf("the visit at %s is already going on: send them off in the game", place)
		}
		p.Done = true
		return p.Pick.Group + " (" + p.Pick.Purpose + ") called off", nil
	}
	return "", fmt.Errorf("nothing planned at %s", place)
}

// bizRandomScenario (2.2.58): now and then the day's visit is one of the scenarios that has its real person (30%),
// tried in random order; "" when none fits.
func bizRandomScenario(place, tod string) (bizPick, bool) {
	if rand.Intn(100) >= 30 {
		return bizPick{}, false
	}
	l := append([]bizScenario(nil), bizScenarios...)
	rand.Shuffle(len(l), func(i, j int) { l[i], l[j] = l[j], l[i] })
	for _, sc := range l {
		if !bizKindFits(sc.Kind, place) {
			continue
		}
		sel, why := bizScenarioVisitor(sc, place, "", "", true)
		if why != "" {
			continue
		}
		pick, err := planBizScenario(place, sc, sel, tod)
		if err == nil {
			return pick, true
		}
	}
	return bizPick{}, false
}
