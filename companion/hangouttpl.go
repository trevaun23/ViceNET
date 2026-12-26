package main

// (2.2.41) Hangout templates and the dashboard's "Plan a hangout".
//
// A template is a ready shape for an outing: its steps (hangout steps only, five at most) and what it's about.
// IntelEngine fills in the real places, people and words for the person who organises it, and the steps must come
// back exactly as the template has them. Used from the dashboard (Missions & Hangouts > Hangouts), and now and
// then for a friend's invitation.
//
// The dashboard can start one now (the organiser and you meet up, or they're with you already) or have the organiser
// text you an invitation (Accept / Deny / Deny (Silent)).

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

type hangoutTemplate struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Activity string   `json:"activity"`
	Tier     string   `json:"tier"`
	Steps    []string `json:"steps"`
	Seed     string   `json:"seed"`
}

var hangoutTemplates = []hangoutTemplate{
	{"coffee_catchup", "Coffee catch-up", "coffee", "short", []string{"MeetGroup", "PurchaseRefreshments", "SpendTimeTogether"}, "A low-key catch-up over coffee at a café: meet there, get something, sit and talk a while."},
	{"grab_a_bite", "Grab a bite", "dining", "outing", []string{"CollectParticipants", "PurchaseRefreshments", "SpendTimeTogether", "DropOffParticipants"}, "Pick them up, get food somewhere they like (a diner, a taco stand, a burger joint), eat together, take them home."},
	{"beach_day", "Beach day", "beach", "outing", []string{"CollectParticipants", "SpendTimeTogether", "PurchaseRefreshments", "DropOffParticipants"}, "An afternoon at a real beach: pick them up, hang out on the sand, grab drinks or snacks nearby, take them home."},
	{"night_out", "Night out", "nightlife", "extended", []string{"CollectParticipants", "SpendTimeTogether", "SpendTimeTogether", "DropOffParticipants"}, "A night out: pick them up, drinks at a bar, then a club or a second spot, then home. The first time together is drinks, the second nightlife."},
	{"scenic_drive", "Scenic drive", "scenic", "outing", []string{"CollectParticipants", "GoToLocation", "SpendTimeTogether", "DropOffParticipants"}, "A drive somewhere with a view (a viewpoint, the waterfront, a pier): pick them up, drive out, take it in together, drive back."},
	{"shopping_trip", "Shopping trip", "shopping", "outing", []string{"MeetGroup", "SpendTimeTogether", "PurchaseRefreshments"}, "Meet at a shopping area, browse the shops together, then grab something to drink."},
	{"meet_the_crew", "Meet the crew", "drinks", "outing", []string{"MeetGroup", "IntroduceNPCs", "SpendTimeTogether"}, "The organiser's friends are out somewhere: meet the group, bring two of them together who should know each other (the IntroduceNPCs step: the organiser and a friend, or two friends), then drinks together."},
	{"chill_session", "Chill session", "relax", "short", []string{"MeetGroup", "SpendTimeTogether"}, "Nothing planned: meet somewhere relaxed (a park, a bench by the water, a lounge) and just hang out."},
	{"celebration", "Celebration", "dining", "celebration", []string{"CollectParticipants", "SpendTimeTogether", "SpendTimeTogether", "DropOffParticipants"}, "Something to celebrate (a birthday, a new job, a win): pick them up, a proper dinner, then drinks or a club, then home."},
	// (2.2.58) with the people the organiser really has: family, friends, coworkers, their organization, a host's property
	{"meet_the_family", "Meet the family", "family", "outing", []string{"CollectParticipants", "MeetGroup", "SpendTimeTogether", "DropOffParticipants"}, "The organiser wants the player to meet their family (the family members listed, nobody made up): pick the organiser up, meet the family at the venue, spend about 120 game minutes together, then take everyone who needs it home."},
	{"house_party", "House party", "private_party", "extended", []string{"CollectParticipants", "MeetGroup", "SpendTimeTogether", "DropOffParticipants"}, "A friend of the organiser's (the host listed) is having people over at their place: pick up the guests, meet the host there, spend about 180-240 game minutes with everyone, then take people home. Outside the host's place is the meeting point; nobody walks into a building the game has no inside for."},
	{"poolside_afternoon", "Poolside afternoon", "private_relaxation", "outing", []string{"MeetGroup", "SpendTimeTogether"}, "A relaxed afternoon at a hotel, a leisure spot or the host's place (only where they've really invited the player, or it's open to the public): meet the host and their guests and spend about 120-180 game minutes there. Nobody has to swim, and no pool is mentioned unless the place is known for one."},
	{"upscale_dinner", "Upscale dinner", "dining", "outing", []string{"CollectParticipants", "MeetGroup", "PurchaseRefreshments", "SpendTimeTogether", "DropOffParticipants"}, "A dinner somewhere nicer than usual with the organiser's friends or associates: pick up whoever's being collected, meet the others at the restaurant, order food or drinks, stay about 90-120 game minutes, then take people home."},
	{"business_networking_dinner", "Business networking dinner", "professional_social", "extended", []string{"MeetGroup", "IntroduceNPCs", "PurchaseRefreshments", "SpendTimeTogether"}, "A business contact's dinner with people who really are in business (the business people, owners and investors listed): meet the group, introduce two of them who should know each other, order, and spend about 120-180 game minutes together."},
	{"after_work_drinks", "After-work drinks", "drinks", "outing", []string{"MeetGroup", "PurchaseRefreshments", "SpendTimeTogether"}, "Drinks with the organiser's real coworkers after their shift, at a bar, restaurant or lounge: meet up, get drinks, spend about 90-120 game minutes together."},
	{"meet_my_friends", "Meet my friends", "social", "outing", []string{"CollectParticipants", "MeetGroup", "SpendTimeTogether", "PurchaseRefreshments", "DropOffParticipants"}, "The organiser wants the player to meet their friends (the friends listed, not a new group of strangers): pick up who's being collected, meet the rest, relax together, get something to eat or drink, then take people home."},
	{"property_owner_gathering", "Property owner's gathering", "private_social", "extended", []string{"GoToLocation", "MeetGroup", "SpendTimeTogether"}, "A property owner the organiser knows (listed) has people round at one of their own properties: go there, meet the group outside or in the part open to guests, and spend time together."},
	{"political_reception", "Political reception", "professional_social", "extended", []string{"GoToLocation", "MeetGroup", "IntroduceNPCs", "SpendTimeTogether"}, "A private reception with real office holders and party people (only the ones in WORLD RECORDS: nobody new in office): go to the venue, meet the group, introduce two people who should meet, spend time there. No pay."},
	{"clubhouse_hangout", "Clubhouse hangout", "organization_social", "extended", []string{"GoToLocation", "MeetGroup", "SpendTimeTogether"}, "Someone the organiser's organization knows invites the player to spend time with their people at their usual spot (listed): go there, meet them, hang out. A social visit, not trouble."},
	{"double_date", "Double date", "dining", "outing", []string{"CollectParticipants", "MeetGroup", "PurchaseRefreshments", "SpendTimeTogether", "DropOffParticipants"}, "The player and the organiser (who are seeing each other) meet another real couple (listed) for dinner or drinks: pick the organiser up, meet the other couple, order, spend time together, then home."},
	{"shopping_and_lunch", "Shopping and lunch", "shopping", "outing", []string{"CollectParticipants", "SpendTimeTogether", "PurchaseRefreshments", "DropOffParticipants"}, "Pick the organiser up, browse a real shopping area together, then lunch somewhere nearby, then home. Buying clothes isn't needed."},
	{"birthday_party", "Birthday celebration", "celebration", "celebration", []string{"CollectParticipants", "MeetGroup", "SpendTimeTogether", "SpendTimeTogether", "DropOffParticipants"}, "A real birthday (whose is given below) with their friends: pick up who's being collected, meet the rest, dinner or a gathering first, then a second place, then everyone home."},
	{"beach_with_friends", "Friends at the beach", "beach", "extended", []string{"CollectParticipants", "MeetGroup", "SpendTimeTogether", "PurchaseRefreshments", "DropOffParticipants"}, "A group day at a real beach: pick up friends, meet more of them there, spend about 180 game minutes together, get drinks or snacks, then take everyone home."},
	{"social_circle_intro", "Introduce me to your circle", "social", "outing", []string{"MeetGroup", "IntroduceNPCs", "SpendTimeTogether"}, "The organiser brings the player into their circle (friends, coworkers or their organization's people, listed): meet the group, bring two of them together who don't know each other yet (IntroduceNPCs: two of the people listed), then time together."},
}

func hangoutTemplateByID(id string) (hangoutTemplate, bool) {
	for _, t := range hangoutTemplates {
		if t.ID == id {
			return t, true
		}
	}
	return hangoutTemplate{}, false
}

// randomHangoutTemplate: any template (kept for callers with no organiser). randomHangoutTemplateFor picks one
// that fits a particular organiser (2.2.58).
func randomHangoutTemplate() (hangoutTemplate, bool) {
	if len(hangoutTemplates) == 0 {
		return hangoutTemplate{}, false
	}
	return hangoutTemplates[rand.Intn(len(hangoutTemplates))], true
}

// checkHangoutTemplates: every template uses hangout steps the game can check, five at most.
func checkHangoutTemplates() error {
	for _, t := range hangoutTemplates {
		if len(t.Steps) < 1 || len(t.Steps) > 5 {
			return errors.New(t.ID + ": 1 to 5 steps")
		}
		for _, st := range t.Steps {
			if !hangoutAllowed[st] {
				return errors.New(t.ID + ": " + st + " isn't a hangout step")
			}
			if h := objHandlers[st]; h == nil || !h.supported() {
				return errors.New(t.ID + ": " + st + " can't be checked in the game")
			}
		}
	}
	return nil
}

// planHangoutFromDashboard: mode "start" (it's on now) or "invite" (they text you an invitation).
func planHangoutFromDashboard(orgID, tpl, activity, prefs, mode string, friends []string) (*hangoutPlan, error) {
	return planHangoutFromDashboardAt(orgID, tpl, activity, prefs, mode, friends, "", "")
}

// planHangoutFromDashboardAt (2.2.58): with a registered property as the venue and a host (both optional),
// checked against the template's needs before anything is written.
func planHangoutFromDashboardAt(orgID, tpl, activity, prefs, mode string, friends []string, hostID, propID string) (*hangoutPlan, error) {
	g, ok := apiPerson(orgID)
	if !ok || g.Key == "" {
		return nil, errors.New("no such person")
	}
	if g.Deceased {
		return nil, errors.New(g.Name + " is dead")
	}
	if _, busy := activeHangoutOf(g.Key); busy {
		return nil, errors.New(g.Name + " is already on a hangout with you")
	}
	if mode == "invite" {
		if _, err := contactKey(g.Key); err != nil {
			return nil, errors.New(g.Name + " can't text you (you don't have their number)")
		}
	}
	var people []string
	for _, f := range friends {
		if p, ok := apiPerson(f); ok && p.Key != "" && p.Key != g.Key {
			people = append(people, firstNonEmpty(p.VNID, p.Key))
		}
	}
	hostKey := ""
	if hostID != "" {
		h, ok := apiPerson(hostID)
		if !ok || h.Key == "" || h.Deceased {
			return nil, errors.New("no living host " + hostID)
		}
		hostKey = h.Key
	}
	switch tpl {
	case "random":
		if t, ok := randomHangoutTemplateFor(g); ok { // (2.2.58) one that fits the organiser
			tpl = t.ID
		} else {
			return nil, errors.New("no hangout template fits " + g.Name + " now")
		}
	case "":
	default:
		if _, ok := hangoutTemplateByID(tpl); !ok {
			return nil, errors.New("no such template: " + tpl)
		}
	}
	if t, ok := hangoutTemplateByID(tpl); ok || propID != "" { // (2.2.58) its needs, checked
		c := hangoutCircle(g)
		why := ""
		if ok {
			why = hangoutTemplateOK(t, g, c, hostKey, propID)
		} else {
			why = hangoutVenueOK(propID, g, hostKey, c)
		}
		if why != "" {
			return nil, errors.New(why)
		}
	}
	if t, ok := hangoutTemplateByID(tpl); ok && activity == "" {
		activity = t.Activity
	}
	text := "(planned from the dashboard: " + firstNonEmpty(activity, "something fun together") + ")"
	p := newHangoutPlan(g, text, activity, prefs, people)
	hgMu.Lock()
	p.Template = tpl
	p.PropertyID, p.HostKey = propID, hostKey
	p.Phone = !organiserNearPlayer(g)
	if mode == "invite" {
		p.Why, p.Phone = "npc:dashboard", true
	} else {
		p.Why = "dashboard"
	}
	hgMu.Unlock()
	if mode == "invite" {
		go friendInviteWith(g, p)
	} else {
		go buildHangoutQuest(p.ID, true)
	}
	docWrite("quests", "hangout planned from the dashboard: "+g.Name+" ("+mode+", template "+firstNonEmpty(tpl, "none")+")")
	return p, nil
}

func organiserNearPlayer(g NPC) bool {
	s := currentWorld()
	if s == nil || g.ID == "" {
		return false
	}
	p, ok := s.ped(g.ID)
	return ok && !p.Dead && math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) < 40
}

type hangoutPlanView struct {
	ID        string    `json:"id"`
	Organizer string    `json:"organizer"`
	Name      string    `json:"name"`
	Text      string    `json:"text"`
	Activity  string    `json:"activity,omitempty"`
	Template  string    `json:"template,omitempty"`
	When      string    `json:"when,omitempty"`
	ByText    bool      `json:"by_text"`
	Status    string    `json:"status"`
	Why       string    `json:"why,omitempty"`
	QuestID   string    `json:"quest_id,omitempty"`
	Created   time.Time `json:"created"`
}

func hangoutPlansView() []hangoutPlanView {
	hgMu.Lock()
	defer hgMu.Unlock()
	var out []hangoutPlanView
	for _, p := range hgPlans {
		out = append(out, hangoutPlanView{p.ID, p.Organizer, p.Name, p.Text, p.Activity, p.Template, p.When, p.Phone, p.Status, p.Why, p.QuestID, p.Created})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	if len(out) > 30 {
		out = out[:30]
	}
	return out
}

func apiHangouts(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("GET /api/v1/hangouts", func(w http.ResponseWriter, r *http.Request) {
		// (2.2.58) each template with its dashboard category and what it needs; with ?organizer= whether it fits them
		var g NPC
		var c hgCircle
		hasOrg := false
		if o := r.URL.Query().Get("organizer"); o != "" {
			if n, found := apiPerson(o); found && n.Key != "" {
				g, c, hasOrg = n, hangoutCircle(n), true
			}
		}
		var ts []map[string]any
		for _, t := range hangoutTemplates {
			m := map[string]any{"id": t.ID, "name": t.Name, "activity": t.Activity, "tier": t.Tier, "steps": t.Steps, "seed": t.Seed, "category": hangoutCategory(t), "needs": hangoutReqs[t.ID]}
			if hasOrg {
				why := hangoutTemplateOK(t, g, c, "", "")
				m["eligible"], m["reason"] = why == "", why
			}
			ts = append(ts, m)
		}
		ok(w, map[string]any{"templates": ts, "plans": hangoutPlansView(), "templates_ok": checkHangoutTemplates() == nil})
	})
	h("POST /api/v1/hangouts/preview", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Organizer  string `json:"organizer"`
			Template   string `json:"template"`
			HostID     string `json:"hostId"`
			PropertyID string `json:"propertyId"`
		}
		_ = readJSON(r, &in)
		out, err := hangoutPreview(in.Organizer, in.Template, in.HostID, in.PropertyID)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, out)
	})
	h("POST /api/v1/hangouts", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Organizer    string   `json:"organizer"`
			Template     string   `json:"template"` // an id, "random" or ""
			Activity     string   `json:"activity"`
			Participants []string `json:"participants"`
			Preferences  string   `json:"preferences"`
			Mode         string   `json:"mode"`       // start | invite
			PropertyID   string   `json:"propertyId"` // (2.2.58) a registered property as the venue
			HostID       string   `json:"hostId"`     // (2.2.58) whose gathering it is
		}
		if readJSON(r, &in) != nil || strings.TrimSpace(in.Organizer) == "" {
			fail(w, 400, `{"organizer": "a person", "mode": "start" | "invite", "template": "id" | "random" | "", "activity", "participants": [...], "preferences"}`)
			return
		}
		if in.Mode != "invite" {
			in.Mode = "start"
		}
		if !C().QuestsEnabled {
			fail(w, 409, "Missions & Hangouts are turned off")
			return
		}
		p, err := planHangoutFromDashboardAt(in.Organizer, in.Template, strings.TrimSpace(in.Activity), strings.TrimSpace(in.Preferences), in.Mode, in.Participants, in.HostID, in.PropertyID)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"plan": p.ID, "mode": in.Mode, "note": "IntelEngine is writing it (a few seconds); its state is under Plans"})
	})
}

// ---------------------------------------------------------------- the places an outing can use (2.2.42)

// hangoutKinds: what kind of place fits the activity they named.
var hangoutKindWords = []struct {
	kind string
	said *regexp.Regexp
	name *regexp.Regexp
	cats []string
}{
	{"food", regexp.MustCompile(`(?i)\b(taco|tacos|food|eat|eating|dinner|lunch|breakfast|brunch|burger|pizza|bite|grill|bbq|wings|sushi|diner|restaurant|hungry|starving|snack|fries|cuban|chinese|mexican|soul food)\b`),
		regexp.MustCompile(`(?i)\b(taco|taqueria|burger|grill|pizza|caf[eé]|diner|restaurant|bistro|cantina|kitchen|bbq|wings|chicken|noodle|sushi|deli|bakery|cluckin|crust|donut|food|eat|comida|lanchonete|restaurante|churrasc)`),
		[]string{"Food & Drink"}},
	{"drinks", regexp.MustCompile(`(?i)\b(drink|drinks|bar|beer|shots|cocktail|club|clubbing|dance|dancing|nightlife|party|night out|live music)\b`),
		regexp.MustCompile(`(?i)\b(bar|club|lounge|pub|tavern|saloon|nightclub|boate|taverna)\b`),
		[]string{"Nightlife", "Food & Drink"}},
	{"coffee", regexp.MustCompile(`(?i)\b(coffee|caf[eé]|latte|smoothie|juice)\b`),
		regexp.MustCompile(`(?i)\b(coffee|caf[eé]|juice|smoothie|bean)\b`), []string{"Food & Drink"}},
	{"beach", regexp.MustCompile(`(?i)\b(beach|sand|swim|ocean|waves|pier|boardwalk)\b`),
		regexp.MustCompile(`(?i)\b(beach|pier|boardwalk|praia)\b`), []string{"Nature & Landmarks"}},
	{"scenic", regexp.MustCompile(`(?i)\b(view|scenic|sunset|drive|park|walk|chill|relax)\b`),
		regexp.MustCompile(`(?i)\b(park|view|point|pier|lookout|garden|marina)\b`), []string{"Nature & Landmarks", "Entertainment & Leisure"}},
	{"shopping", regexp.MustCompile(`(?i)\b(shop|shopping|mall|clothes|store)\b`),
		regexp.MustCompile(`(?i)\b(mall|shop|store|boutique|outlet)\b`), []string{"Shops"}},
}

func placeUsable(p Place) bool {
	if p.Name == "" || offLimitsPlace(p) != "" || storyHomeName(p.Name) || strings.ContainsAny(p.Name, "?\"") {
		return false
	}
	return !strings.Contains(p.Flags, "closed") && !strings.Contains(p.Flags, "demolished") && !strings.Contains(p.Flags, "may-not-exist") && !strings.Contains(p.Flags, "under-construction")
}

// hangoutAreaNamed: a district or area of the map named in their words ("Little Haiti"), the longest one named.
func hangoutAreaNamed(text string) string { return hangoutAreaNamedIn(places, text) }

func hangoutAreaNamedIn(places []Place, text string) string {
	low := " " + strings.ToLower(text) + " "
	best := ""
	for _, p := range places {
		for _, a := range []string{p.District, p.Area} {
			if len(a) < 4 || len(a) <= len(best) {
				continue
			}
			if strings.Contains(low, " "+strings.ToLower(a)+" ") || strings.Contains(low, " "+strings.ToLower(a)+",") || strings.Contains(low, " "+strings.ToLower(a)+".") {
				best = a
			}
		}
	}
	return best
}

// hangoutPlaces: the real places that fit what they said: the area they named (if any) and the kind of place
// (food for tacos, a bar for drinks...), nearest first; else the right kind near where they are. At most 25.
func hangoutPlaces(g NPC, p *hangoutPlan) (area string, list []Place, kinds []string) {
	return hangoutPlacesIn(places, g, p)
}

func hangoutPlacesIn(places []Place, g NPC, p *hangoutPlan) (area string, list []Place, kinds []string) {
	said := p.Text + " " + p.Activity + " " + p.Prefs
	area = hangoutAreaNamedIn(places, said)
	var nameRes []*regexp.Regexp
	cats := map[string]bool{}
	for _, k := range hangoutKindWords {
		if k.said.MatchString(said) {
			kinds = append(kinds, k.kind)
			nameRes = append(nameRes, k.name)
			for _, c := range k.cats {
				cats[c] = true
			}
		}
	}
	fits := func(pl Place) bool {
		if len(kinds) == 0 {
			return true
		}
		if cats[pl.Category] {
			return true
		}
		for _, re := range nameRes {
			if re.MatchString(pl.Name) {
				return true
			}
		}
		return false
	}
	bx, by := 0.0, 0.0
	if s := currentWorld(); s != nil {
		bx, by = s.Player.X, s.Player.Y
	}
	if p.Phone {
		if a := homeOf(g); a != nil && (a.X != 0 || a.Y != 0) {
			bx, by = a.X, a.Y
		}
	}
	type pd struct {
		p Place
		d float64
	}
	var inArea, near []pd
	seen := map[string]bool{}
	ax, ay, an := 0.0, 0.0, 0.0
	for _, pl := range places {
		ln := strings.ToLower(pl.Name)
		if seen[ln] || !placeUsable(pl) {
			continue
		}
		if area != "" && (strings.EqualFold(pl.District, area) || strings.EqualFold(pl.Area, area)) {
			ax, ay, an = ax+pl.X, ay+pl.Y, an+1
			if fits(pl) {
				seen[ln] = true
				inArea = append(inArea, pd{pl, math.Hypot(pl.X-bx, pl.Y-by)})
			}
			continue
		}
		if fits(pl) {
			d := math.Hypot(pl.X-bx, pl.Y-by)
			if d < 5000 {
				near = append(near, pd{pl, d})
			}
		}
	}
	if area != "" && len(inArea) == 0 && an > 0 { // the area has none of that kind: the right kind nearest to it
		cx, cy := ax/an, ay/an
		for i := range near {
			near[i].d = math.Hypot(near[i].p.X-cx, near[i].p.Y-cy)
		}
	}
	sort.Slice(inArea, func(i, j int) bool { return inArea[i].d < inArea[j].d })
	sort.Slice(near, func(i, j int) bool { return near[i].d < near[j].d })
	for _, x := range inArea {
		list = append(list, x.p)
	}
	for _, x := range near {
		if len(list) >= 25 {
			break
		}
		if !seen[strings.ToLower(x.p.Name)] {
			seen[strings.ToLower(x.p.Name)] = true
			list = append(list, x.p)
		}
	}
	if len(list) > 25 {
		list = list[:25]
	}
	return area, list, kinds
}

// hangoutPlacesText: the places paragraph for the planning call.
func hangoutPlacesText(g NPC, p *hangoutPlan) string {
	area, list, kinds := hangoutPlaces(g, p)
	if vp := hangoutVenuePlaces(g, p); len(vp) > 0 { // (2.2.58) the registered venues that can host it, first
		var rest []Place
		for _, x := range list {
			dup := false
			for _, v := range vp {
				if strings.EqualFold(v.Name, x.Name) {
					dup = true
				}
			}
			if !dup {
				rest = append(rest, x)
			}
		}
		list = append(vp, rest...)
	}
	if len(list) == 0 {
		return ""
	}
	var b []string
	for _, pl := range list {
		b = append(b, fmt.Sprintf("%s (%s, %s)", pl.Name, strings.ToLower(firstNonEmpty(pl.Category, "place")), firstNonEmpty(pl.District, pl.Area)))
	}
	out := "- PLACES FOR THIS OUTING (use ONLY these for its steps, by the exact name; they replace the job list above): " + strings.Join(b, "; ") + ".\n"
	inArea := 0
	for _, pl := range list {
		if area != "" && (strings.EqualFold(pl.District, area) || strings.EqualFold(pl.Area, area)) {
			inArea++
		}
	}
	switch {
	case area != "" && inArea > 0:
		out += fmt.Sprintf("- %s named %s: every place of the outing is one of the places in %s above.\n", g.Name, area, area)
	case area != "":
		out += fmt.Sprintf("- %s named %s, but no place of that kind there is known: use the nearest fitting one above.\n", g.Name, area)
	}
	if len(kinds) > 0 {
		out += "- What they said they'd do decides the kind of place (" + strings.Join(kinds, ", ") + "): pick the place above that fits their words best (a taco place for tacos, a bar for drinks). Don't turn it into something else.\n"
	}
	return out
}

// hangoutPlaceCheck: when they named an area that has fitting places, the outing's places are there.
func hangoutPlaceCheck(g NPC, p *hangoutPlan, q *Quest) error {
	return hangoutPlaceCheckIn(places, g, p, q)
}

func hangoutPlaceCheckIn(places []Place, g NPC, p *hangoutPlan, q *Quest) error {
	area, list, _ := hangoutPlacesIn(places, g, p)
	if area == "" {
		return nil
	}
	has := false
	for _, pl := range list {
		if strings.EqualFold(pl.District, area) || strings.EqualFold(pl.Area, area) {
			has = true
		}
	}
	if !has {
		return nil
	}
	for k, l := range q.Locations {
		if l == nil || l.Place == "" {
			continue
		}
		pl, ok := Place{}, false
		for _, x := range places {
			if strings.EqualFold(x.Name, l.Place) {
				pl, ok = x, true
				break
			}
		}
		if !ok {
			pl, ok = realPlace(l.Place)
		}
		if ok && !(strings.EqualFold(pl.District, area) || strings.EqualFold(pl.Area, area)) {
			return fmt.Errorf("location %q (%s) isn't in %s, where %s said: use a place in %s from the outing's list", k, l.Place, area, g.Name, area)
		}
	}
	return nil
}
