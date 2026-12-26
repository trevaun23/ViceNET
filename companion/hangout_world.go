package main

// (2.2.58) Hangouts with the organiser's real life: a template is offered only when the organiser has what it
// needs (family for "Meet the family", coworkers for after-work drinks, a host with a place for a house party,
// their organization for a clubhouse, a partner for a double date, a real birthday for a birthday), the people are
// the ones they really know (friends, family, coworkers, their organization's people, people from earlier
// hangouts) before anyone new, and registered properties can be the venue when they're public or the host
// really has them (a private home only for its own people's invitation).

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
)

// hangoutReq: what a template needs of its organiser.
type hangoutReq struct {
	Family, Coworkers, Host, Org, Political, Partner, Birthday, Business bool
	MinFriends                                                           int
	Wealth                                                               bool   // a wealthier circle (upscale places)
	NewPeople                                                            bool   // may bring in someone new if nobody fits
	MinLevel                                                             string // how well the organiser must know the player (relationLevel)
}

var hangoutReqs = map[string]hangoutReq{
	"meet_the_family":            {Family: true, MinLevel: "friend"},
	"house_party":                {Host: true, MinFriends: 1, NewPeople: true, MinLevel: "friend"},
	"poolside_afternoon":         {NewPeople: true, MinLevel: "friend"},
	"upscale_dinner":             {Wealth: true, MinFriends: 1, MinLevel: "acquaintance"},
	"business_networking_dinner": {Business: true, NewPeople: true, MinLevel: "acquaintance"},
	"after_work_drinks":          {Coworkers: true, MinLevel: "acquaintance"},
	"meet_my_friends":            {MinFriends: 2, MinLevel: "acquaintance"},
	"property_owner_gathering":   {Host: true, NewPeople: true, MinLevel: "friend"},
	"political_reception":        {Political: true, MinLevel: "acquaintance"},
	"clubhouse_hangout":          {Org: true, MinLevel: "friend"},
	"double_date":                {Partner: true},
	"shopping_and_lunch":         {MinLevel: "acquaintance"},
	"birthday_party":             {Birthday: true, MinFriends: 1, MinLevel: "friend"},
	"beach_with_friends":         {MinFriends: 2, MinLevel: "acquaintance"},
	"social_circle_intro":        {MinFriends: 2, NewPeople: true, MinLevel: "friend"},
}

// hgCircle: the organiser's real people and places.
type hgCircle struct {
	Friends, Family, Coworkers, OrgPeople, Previous []string // keys
	Partner                                         string   // the organiser's partner (Vice Hearts), or ""
	Business                                        []string // people in business they know (keys)
	Hosts                                           map[string][]string
	Political                                       bool
	Wealthy                                         bool
	Birthday                                        string // whose birthday it is today (the organiser or a friend)
}

// hangoutCircle: who the organiser really has (never under another lock).
func hangoutCircle(g NPC) hgCircle {
	c := hgCircle{Hosts: map[string][]string{}}
	seen := map[string]bool{g.Key: true, "player": true}
	add := func(l *[]string, k string) {
		if k != "" && !seen[k+"|"+fmt.Sprint(l)] {
			seen[k+"|"+fmt.Sprint(l)] = true
			*l = append(*l, k)
		}
	}
	alive := func(k string) (NPC, bool) {
		n, ok := personaByKey(k)
		return n, ok && !n.Deceased && n.VNID != ""
	}
	for _, b := range bondsOf(g.Key) {
		if _, ok := alive(b.B); !ok {
			continue
		}
		switch b.Kind {
		case "spouse", "partner", "parent", "child", "sibling", "family":
			add(&c.Family, b.B)
		case "friend":
			add(&c.Friends, b.B)
		case "coworker":
			add(&c.Coworkers, b.B)
		}
	}
	for _, r := range allRelations() {
		other := ""
		switch {
		case r.A == g.Key:
			other = r.B
		case r.B == g.Key:
			other = r.A
		}
		if other == "" || other == "player" {
			continue
		}
		if _, ok := alive(other); !ok {
			continue
		}
		switch relationLevel(r) {
		case "friend", "close friend", "confidant", "partner":
			add(&c.Friends, other)
		}
	}
	if e, ok := employeeByKey(g.Key); ok && e.Status == "active" {
		for _, x := range activeEmployees() {
			if x.Key != g.Key && strings.EqualFold(x.WorkName, e.WorkName) {
				if _, ok := alive(x.Key); ok {
					add(&c.Coworkers, x.Key)
				}
			}
		}
	}
	hrtMu.Lock()
	hrtLoad()
	for _, p := range hrtPartners(g.Key) {
		if o := hrtOther(p, g.Key); o != "player" && c.Partner == "" {
			c.Partner = o
		}
	}
	playerPartner := false
	for _, p := range hrtPartners("player") {
		if hrtOther(p, "player") == g.Key {
			playerPartner = true
		}
	}
	hrtMu.Unlock()
	if playerPartner {
		c.Partner = "player"
	}
	// people from their earlier hangouts with the player
	for _, q := range allQuests() {
		if q.Hangout != nil && q.Hangout.Organizer == g.Key && q.Status == QCompleted {
			for _, k := range q.Hangout.Participants {
				if _, ok := alive(k); ok {
					add(&c.Previous, k)
				}
			}
		}
	}
	// their organization's people (members they'd know: the same organization, not every member of a gang)
	if g.VNID != "" {
		worldEnsure()
		wrMu.Lock()
		ids := map[string]bool{}
		for _, x := range actorIDsForVNLocked(g.VNID) {
			ids[x] = true
		}
		for _, a := range affiliationsOfLocked(ids, &g) {
			o := wr.Orgs[a.OrgID]
			if o == nil {
				continue
			}
			if o.Type == "political_party" || o.Type == "political_campaign" || strings.HasPrefix(o.Type, "government") {
				c.Political = true
			}
			for _, m := range orgMembersLocked(a.OrgID, 8) {
				if m.VN != "" && !m.Dead {
					if n, ok := personaByID(m.VN); ok && n.Key != g.Key {
						add(&c.OrgPeople, n.Key)
					}
				}
			}
		}
		for _, id := range wrSortedPropIDsLocked() { // places the organiser or their friends really have
			var p WRProperty
			if !effectiveLocked("property", id, &p) || p.Place == "" {
				continue
			}
			for _, x := range actorIDsForVNLocked(g.VNID) {
				if p.OwnerID == x || p.ManagerID == x || containsStr(p.OccupantIDs, x) {
					c.Hosts[g.Key] = append(c.Hosts[g.Key], id)
				}
			}
		}
		wrMu.Unlock()
	}
	for _, k := range append(append([]string{}, c.Friends...), c.Family...) {
		n, ok := personaByKey(k)
		if !ok {
			continue
		}
		for _, id := range hostPropsOf(n) {
			if !containsStr(c.Hosts[k], id) {
				c.Hosts[k] = append(c.Hosts[k], id)
			}
		}
		oc := strings.ToLower(n.Occupation)
		if strings.Contains(oc, "owner") || strings.Contains(oc, "business") || strings.Contains(oc, "investor") || strings.Contains(oc, "executive") || strings.Contains(oc, "manager") || strings.Contains(oc, "entrepreneur") {
			add(&c.Business, k)
		}
	}
	if g.Bio != nil && g.Bio.Address != nil && g.Bio.Address.Wealth == "high" {
		c.Wealthy = true
	}
	oc := strings.ToLower(g.Occupation)
	if strings.Contains(oc, "owner") || strings.Contains(oc, "business") || strings.Contains(oc, "investor") || strings.Contains(oc, "executive") || strings.Contains(oc, "entrepreneur") {
		c.Business = append([]string{g.Key}, c.Business...)
	}
	if s := currentWorld(); s != nil && s.Clock.Mon > 0 {
		md := fmt.Sprintf("-%02d-%02d", s.Clock.Mon, s.Clock.Day)
		for _, k := range append([]string{g.Key}, c.Friends...) {
			if n, ok := personaByKey(k); ok && strings.HasSuffix(npcDOB(n), md) {
				c.Birthday = k
				break
			}
		}
	}
	return c
}

// hostPropsOf: the registered properties a person owns, manages or lives in (with a game place).
func hostPropsOf(n NPC) []string {
	if n.VNID == "" {
		return nil
	}
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	ids := map[string]bool{}
	for _, x := range actorIDsForVNLocked(n.VNID) {
		ids[x] = true
	}
	var out []string
	for _, id := range wrSortedPropIDsLocked() {
		var p WRProperty
		if effectiveLocked("property", id, &p) && p.Place != "" && (ids[p.OwnerID] || ids[p.ManagerID]) {
			out = append(out, id)
		}
		for _, o := range p.OccupantIDs {
			if ids[o] && !containsStr(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// hangoutTemplateOK: the organiser has what the template needs ("" = yes), with the reason when not.
func hangoutTemplateOK(t hangoutTemplate, g NPC, c hgCircle, host, prop string) string {
	r := hangoutReqs[t.ID]
	friends := len(uniqStrings(append(append([]string{}, c.Friends...), c.Previous...)))
	if r.MinLevel != "" {
		if lv := relationLevel(getRelation(g.Key, "player")); relLevelRank(lv) < relLevelRank(r.MinLevel) {
			return fmt.Sprintf("%s and %s aren't close enough for that yet (%s; it needs %s)", g.Name, playerName(), firstNonEmpty(lv, "strangers"), r.MinLevel)
		}
	}
	switch {
	case r.Family && len(c.Family) == 0:
		return g.Name + " has no family on record"
	case r.Coworkers && len(c.Coworkers) == 0:
		return g.Name + " has no coworkers on record"
	case r.Org && len(c.OrgPeople) == 0:
		return g.Name + " isn't in an organization with people the player could meet"
	case r.Political && !c.Political:
		return g.Name + " has no political or government connection on record"
	case r.Partner && (c.Partner != "player"):
		return g.Name + " isn't seeing " + playerName() + " (a double date needs a real couple)"
	case r.Birthday && c.Birthday == "":
		return "it's nobody's birthday today (" + g.Name + " or their friends)"
	case r.Business && len(c.Business) == 0:
		return g.Name + " knows nobody in business"
	case r.Wealth && !c.Wealthy && len(c.Business) == 0:
		return g.Name + "'s circle isn't the upscale kind"
	case friends < r.MinFriends:
		return fmt.Sprintf("%s needs %d friend(s) on record (has %d)", g.Name, r.MinFriends, friends)
	}
	if r.Host {
		if host != "" && len(c.Hosts[host]) == 0 && prop == "" {
			return "the host has no registered place"
		}
		if host == "" && prop == "" {
			any := false
			for _, l := range c.Hosts {
				if len(l) > 0 {
					any = true
				}
			}
			if !any {
				return "nobody " + g.Name + " knows has a registered place to host it"
			}
		}
	}
	if prop != "" {
		if why := hangoutVenueOK(prop, g, host, c); why != "" {
			return why
		}
	}
	return ""
}

// hangoutVenueOK: a registered property can be this hangout's venue: open to the public, or the host (or the
// organiser) owns, manages or lives in it. A private home is never picked just because it's near.
func hangoutVenueOK(prop string, g NPC, host string, c hgCircle) string {
	p, ok := propertyByID(prop)
	if !ok {
		return "no property " + prop
	}
	if p.Place == "" {
		return p.Name + " has no place the game knows (no meeting point)"
	}
	if p.Access == "" || p.Access == "public" {
		return ""
	}
	for _, k := range []string{host, g.Key} {
		if k != "" && containsStr(c.Hosts[k], prop) {
			return ""
		}
	}
	return p.Name + " is " + strings.ReplaceAll(p.Access, "_", " ") + ": only its own people can invite the player there"
}

var (
	hgTplMu     sync.Mutex
	hgTplRecent []string
)

// randomHangoutTemplateFor: a template that fits this organiser, not one of the last four used.
func randomHangoutTemplateFor(g NPC) (hangoutTemplate, bool) {
	c := hangoutCircle(g)
	hgTplMu.Lock()
	defer hgTplMu.Unlock()
	var ok []hangoutTemplate
	for _, t := range hangoutTemplates {
		if containsStr(hgTplRecent, t.ID) || hangoutTemplateOK(t, g, c, "", "") != "" {
			continue
		}
		ok = append(ok, t)
	}
	if len(ok) == 0 {
		return hangoutTemplate{}, false
	}
	t := ok[rand.Intn(len(ok))]
	hgTplRecent = append(hgTplRecent, t.ID)
	if len(hgTplRecent) > 4 {
		hgTplRecent = hgTplRecent[len(hgTplRecent)-4:]
	}
	return t, true
}

// hangoutPeople: the people who fit this template, best first: the ones it needs (family, coworkers, the
// organization's people, the host, the other couple), then friends, then people from earlier hangouts.
func hangoutPeople(t hangoutTemplate, c hgCircle, host string) []string {
	var l []string
	if host != "" {
		l = append(l, host)
	}
	switch t.ID {
	case "meet_the_family":
		l = append(l, c.Family...)
	case "after_work_drinks":
		l = append(l, c.Coworkers...)
	case "clubhouse_hangout":
		l = append(l, c.OrgPeople...)
	case "business_networking_dinner":
		l = append(l, c.Business...)
	case "political_reception":
		l = append(l, c.OrgPeople...)
	case "birthday_party":
		if c.Birthday != "" {
			l = append(l, c.Birthday)
		}
	case "double_date": // another real couple from their friends (Vice Hearts)
		for _, k := range c.Friends {
			hrtMu.Lock()
			hrtLoad()
			for _, p := range hrtPartners(k) {
				if o := hrtOther(p, k); o != "player" && !containsStr(l, k) {
					l = append(l, k, o)
				}
			}
			hrtMu.Unlock()
			if len(l) >= 2 {
				break
			}
		}
	}
	l = append(l, c.Friends...)
	l = append(l, c.Previous...)
	return uniqStrings(l)
}

// hangoutVenues: registered properties that can host it (the host's and organiser's own places first, then
// public ones of the right kind near), as game places for the outing's PLACES list.
func hangoutVenues(t hangoutTemplate, g NPC, c hgCircle, host, prop string) []string {
	var out []string
	if prop != "" {
		return []string{prop}
	}
	for _, k := range []string{host, g.Key} {
		if k != "" {
			out = append(out, c.Hosts[k]...)
		}
	}
	if r := hangoutReqs[t.ID]; r.Host && host == "" {
		keys := make([]string, 0, len(c.Hosts))
		for k := range c.Hosts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, c.Hosts[k]...)
		}
	}
	return uniqStrings(out)
}

// hangoutWorldText: the prompt's part about the organiser's people and venues for this template.
func hangoutWorldText(g NPC, p *hangoutPlan) string {
	t, ok := hangoutTemplateByID(p.Template)
	if !ok && p.PropertyID == "" && p.HostKey == "" {
		return ""
	}
	c := hangoutCircle(g)
	var b strings.Builder
	if ok {
		people := hangoutPeople(t, c, p.HostKey)
		var names []string
		for _, k := range people {
			if n, ok := personaByKey(k); ok && n.VNID != "" {
				tag := ""
				switch {
				case k == p.HostKey:
					tag = ", the host"
				case containsStr(c.Family, k):
					tag = ", family"
				case containsStr(c.Coworkers, k):
					tag = ", coworker"
				case containsStr(c.OrgPeople, k):
					tag = ", same organization"
				case containsStr(c.Previous, k):
					tag = ", was at an earlier hangout"
				}
				names = append(names, fmt.Sprintf("%s (%s%s)", n.Name, n.VNID, tag))
			}
			if len(names) >= 8 {
				break
			}
		}
		if len(names) > 0 {
			b.WriteString("- PEOPLE FOR THIS OUTING (people " + g.Name + " really knows, best first: use these before anyone new): " + strings.Join(names, "; ") + ".\n")
		}
		if hangoutReqs[t.ID].NewPeople && C().HangoutNewPeople {
			b.WriteString("- Someone new in new_people only if nobody above fits a part; " + playerName() + " learns their name when they're introduced.\n")
		} else {
			b.WriteString("- No new people for this one: only the people above.\n")
		}
		if c.Birthday != "" && t.ID == "birthday_party" {
			if n, ok := personaByKey(c.Birthday); ok {
				b.WriteString("- It's " + n.Name + "'s birthday today (their real date of birth).\n")
			}
		}
	}
	var vs []string
	for _, id := range hangoutVenues(t, g, c, p.HostKey, p.PropertyID) {
		if pr, ok := propertyByID(id); ok && pr.Place != "" {
			vs = append(vs, fmt.Sprintf("%s (registered property %s, at the place \"%s\"; meet outside unless it's open to the public)", pr.Name, pr.ID, pr.Place))
		}
	}
	if len(vs) > 0 {
		if p.PropertyID != "" {
			b.WriteString("- THE VENUE (agreed: use exactly this place for the outing's main step, no other): " + vs[0] + ".\n")
		} else {
			b.WriteString("- Registered places that can host it: " + strings.Join(vs, "; ") + ".\n")
		}
	}
	return b.String()
}

// hangoutVenueCheck: the venue agreed is the one used (never quietly another), and the property IDs go on the
// quest's locations and its world context.
func hangoutVenueCheck(p *hangoutPlan, q *Quest) error {
	var props []string
	if p.PropertyID != "" {
		props = []string{p.PropertyID}
	} else if t, ok := hangoutTemplateByID(p.Template); ok {
		if g, ok := personaByKey(p.Organizer); ok {
			props = hangoutVenues(t, g, hangoutCircle(g), p.HostKey, "")
		}
	}
	used := false
	var bound []string
	for _, id := range props {
		pr, ok := propertyByID(id)
		if !ok || pr.Place == "" {
			continue
		}
		for _, l := range q.Locations {
			if l != nil && strings.EqualFold(l.Place, pr.Place) {
				l.PropertyID = id
				if id == p.PropertyID {
					used = true
				}
				bound = append(bound, id)
			}
		}
	}
	if p.PropertyID != "" && !used {
		pr, _ := propertyByID(p.PropertyID)
		return fmt.Errorf("the agreed venue is %s (the place \"%s\"): use it, not another place", pr.Name, pr.Place)
	}
	if len(bound) > 0 || p.HostKey != "" {
		if q.WorldCtx == nil {
			q.WorldCtx = &QuestWorldCtx{Category: "hangout"}
		}
		q.WorldCtx.PropertyIDs = uniqStrings(append(q.WorldCtx.PropertyIDs, bound...))
		if h, ok := personaByKey(p.HostKey); ok && h.VNID != "" {
			q.WorldCtx.ActorIDs = uniqStrings(append(q.WorldCtx.ActorIDs, h.VNID))
		}
	}
	if p.Template != "" {
		q.TemplateID = p.Template
	}
	return nil
}

// hangoutPreview: what a hangout would be, without IntelEngine or anyone spawned (the dashboard's preview).
func hangoutPreview(orgID, tpl, host, prop string) (map[string]any, error) {
	g, ok := apiPerson(orgID)
	if !ok || g.Key == "" {
		return nil, fmt.Errorf("no such person")
	}
	hk := ""
	if host != "" {
		h, ok := apiPerson(host)
		if !ok {
			return nil, fmt.Errorf("no such host")
		}
		hk = h.Key
	}
	c := hangoutCircle(g)
	out := map[string]any{"organizer": g.Name}
	var t hangoutTemplate
	if tpl == "random" || tpl == "" {
		var ok2 bool
		if t, ok2 = randomHangoutTemplateFor(g); !ok2 {
			return nil, fmt.Errorf("no template fits %s now", g.Name)
		}
	} else if t, ok = hangoutTemplateByID(tpl); !ok {
		return nil, fmt.Errorf("no such template")
	}
	why := hangoutTemplateOK(t, g, c, hk, prop)
	names := func(l []string) []string {
		out := []string{}
		for _, k := range l {
			if n, ok := personaByKey(k); ok {
				out = append(out, n.Name)
			}
		}
		return out
	}
	var venues []map[string]any
	for _, id := range hangoutVenues(t, g, c, hk, prop) {
		if pr, ok := propertyByID(id); ok {
			venues = append(venues, map[string]any{"propertyId": id, "name": pr.Name, "place": pr.Place, "access": pr.Access, "ok": hangoutVenueOK(id, g, hk, c) == ""})
		}
	}
	if venues == nil {
		venues = []map[string]any{}
	}
	people := hangoutPeople(t, c, hk)
	if len(people) > 8 {
		people = people[:8]
	}
	out["template"], out["name"], out["steps"], out["activity"], out["tier"] = t.ID, t.Name, t.Steps, t.Activity, t.Tier
	out["eligible"], out["reason"] = why == "", why
	out["participants"], out["venues"] = names(people), venues
	out["circle"] = map[string]any{"friends": names(c.Friends), "family": names(c.Family), "coworkers": names(c.Coworkers), "organization": names(c.OrgPeople),
		"previous": names(c.Previous), "business": names(c.Business), "partner": c.Partner, "birthday": names([]string{c.Birthday}), "political": c.Political}
	out["newPeopleAllowed"] = hangoutReqs[t.ID].NewPeople && C().HangoutNewPeople
	return out, nil
}

// hangoutCategory: the dashboard's filter for a template.
func hangoutCategory(t hangoutTemplate) string {
	switch t.Activity {
	case "family":
		return "Family activities"
	case "private_party", "private_relaxation", "private_social":
		return "Private gatherings"
	case "professional_social":
		if t.ID == "political_reception" {
			return "Political social events"
		}
		return "Professional networking"
	case "organization_social":
		return "Organization gatherings"
	case "celebration":
		return "Celebrations"
	}
	switch t.ID {
	case "double_date":
		return "Romantic activities"
	case "upscale_dinner":
		return "Wealth-based activities"
	case "meet_the_crew", "meet_my_friends", "beach_with_friends", "social_circle_intro", "night_out":
		return "Group hangouts"
	}
	return "Casual outings"
}

// hangoutVenuePlaces: the game places of the registered venues that can host this hangout (usable ones only:
// the same off-limits and closed checks as every outing place).
func hangoutVenuePlaces(g NPC, p *hangoutPlan) []Place {
	t, ok := hangoutTemplateByID(p.Template)
	if !ok && p.PropertyID == "" && p.HostKey == "" {
		return nil
	}
	c := hangoutCircle(g)
	var out []Place
	for _, id := range hangoutVenues(t, g, c, p.HostKey, p.PropertyID) {
		pr, ok := propertyByID(id)
		if !ok || pr.Place == "" || hangoutVenueOK(id, g, p.HostKey, c) != "" {
			continue
		}
		for _, pl := range places {
			if strings.EqualFold(pl.Name, pr.Place) && placeUsable(pl) {
				out = append(out, pl)
				break
			}
		}
	}
	return out
}
