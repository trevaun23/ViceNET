package main

// (2.2.58) The World Registry in IntelEngine's jobs: what records a job is given depends on what it's about (a
// property, the government, an organization, a business, a hangout), not a fixed list of offices. References only
// (IDs with a name and the one fact that matters), within a budget, so a prompt never carries the registry.

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
)

// worldCtx: what a job (or a line of dialogue) is about, for picking its records. Every field is optional.
type worldCtx struct {
	Category        string  `json:"eventCategory,omitempty"` // property, government, political, organization, gang, business, hangout
	TemplateID      string  `json:"templateId,omitempty"`
	GiverID         string  `json:"giverId,omitempty"`
	TargetActorID   string  `json:"targetActorId,omitempty"`
	OrganizationID  string  `json:"organizationId,omitempty"`
	PropertyID      string  `json:"propertyId,omitempty"`
	BusinessID      string  `json:"businessId,omitempty"`
	Location        string  `json:"location,omitempty"`
	X               float64 `json:"x,omitempty"`
	Y               float64 `json:"y,omitempty"`
	PreviousQuestID string  `json:"previousQuestId,omitempty"`
	Dialogue        bool    `json:"-"` // the smaller budget (a line of dialogue, not a job)
}

// budgets in characters (about 4 to a token): a job 150-350 tokens, a line 50-150
const (
	wcIntelChars    = 1400
	wcDialogueChars = 600
)

// intelWorldSection: the registry records a job may use. With no context: the giver's own memberships, the
// gangs around their part of town, and the government a job is most likely to touch (the Governor and Mayor and
// the offices nearest the giver). People here can be in steps as "rec:<id>".
func intelWorldSection(g NPC, ctxs ...*worldCtx) string {
	if !C().WorldRegistry {
		return ""
	}
	var c worldCtx
	if len(ctxs) > 0 && ctxs[0] != nil {
		c = *ctxs[0]
	}
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	budget := wcIntelChars
	if c.Dialogue {
		budget = wcDialogueChars
	}
	var lines []string
	used, seen := 0, map[string]bool{}
	add := func(s string) {
		if s == "" || seen[s] || used+len(s) > budget {
			return
		}
		seen[s] = true
		used += len(s) + 1
		lines = append(lines, s)
	}
	gx, gy := c.X, c.Y
	if gx == 0 && gy == 0 {
		if h := homeOf(g); h != nil {
			gx, gy = h.X, h.Y
		}
	}
	gids := map[string]bool{}
	for _, x := range actorIDsForVNLocked(g.VNID) {
		gids[x] = true
	}
	// what it's bound to comes first: those records are the job's
	if c.TargetActorID != "" {
		if p := wcPersonLocked(c.TargetActorID); p != "" {
			add("- The person it's about: " + p + wcOfficeOfLocked(c.TargetActorID))
		}
	}
	if c.PropertyID != "" {
		add(wcPropertyLineLocked(c.PropertyID, true))
	}
	if c.OrganizationID != "" {
		add(wcOrgLineLocked(c.OrganizationID, gids))
	}
	cat := c.Category
	switch cat {
	case "property":
		for _, id := range wcNearbyPropsLocked(gx, gy, 600, 4, c.PropertyID) {
			add(wcPropertyLineLocked(id, false))
		}
		for _, id := range wcOwnedByLocked(gids, 2) {
			add(wcPropertyLineLocked(id, false))
		}
	case "government":
		for _, id := range wcOfficesNearLocked(gx, gy, 5, false) {
			add(wcOfficeLineLocked(id))
		}
	case "political":
		for _, id := range wcOfficesNearLocked(gx, gy, 5, true) {
			add(wcOfficeLineLocked(id))
		}
	case "organization", "gang":
		for _, l := range wcGiverOrgsLocked(g, gids) {
			add(l)
		}
		for _, l := range wcGangsNearLocked(gx, gy, 3) {
			add(l)
		}
	case "business":
		for _, id := range wcPlayerBusinessPropsLocked(3) {
			add(wcPropertyLineLocked(id, true))
		}
		for _, l := range wcGiverOrgsLocked(g, gids) {
			add(l)
		}
	case "hangout":
		for _, l := range wcGiverOrgsLocked(g, gids) {
			add(l)
		}
		for _, id := range wcOwnedByLocked(gids, 2) {
			add(wcPropertyLineLocked(id, false))
		}
	default:
		for _, l := range wcGiverOrgsLocked(g, gids) {
			add(l)
		}
		for _, id := range []string{"office_leonida_governor", "office_vc_mayor"} {
			add(wcOfficeLineLocked(id))
		}
		for _, id := range wcOfficesNearLocked(gx, gy, 4, false) {
			add(wcOfficeLineLocked(id))
		}
		for _, l := range wcGangsNearLocked(gx, gy, 2) {
			add(l)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if c.Dialogue {
		return "\n[WORLD RECORDS] " + strings.Join(lines, " ") + "\n"
	}
	return "\nWORLD RECORDS (real: these office holders, owners and organizations are the only ones; never invent another office holder, owner, party official or gang leader). Someone here can be in a step by the ID in brackets (\"rec:...\" becomes a real person for it); they have no home or work on record, so their step needs a \"locationKey\" to a place from PLACES (their office, when it's listed there):\n" + strings.Join(lines, "\n") + "\n"
}

// wcPersonLocked: "Name (ref), party" for a living person, "" otherwise.
func wcPersonLocked(id string) string {
	v, ok := actorViewLocked(id)
	if !ok || v.Dead {
		return ""
	}
	ref := "rec:" + id
	if v.VN != "" {
		ref = v.VN
	} else if strings.HasPrefix(id, "vn-") || id == "player" {
		ref = id
	}
	s := v.Name + " (" + ref + ")"
	if p := partyOfLocked(id); p != "" {
		s += ", " + p
	}
	return s
}

func wcOfficeOfLocked(actor string) string {
	for _, id := range wrSortedOfficeIDsLocked() {
		var e WROffice
		if effectiveLocked("government_office", id, &e) && e.HolderID == actor {
			return ", " + e.Title
		}
	}
	return ""
}

func wrSortedOfficeIDsLocked() []string {
	ids := make([]string, 0, len(wr.Offices))
	for id := range wr.Offices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func wcOfficeLineLocked(id string) string {
	var e WROffice
	if !effectiveLocked("government_office", id, &e) || e.HolderID == "" {
		return ""
	}
	p := wcPersonLocked(e.HolderID)
	if p == "" {
		return ""
	}
	s := "- " + e.Title + ": " + p
	if pr := wr.Props[e.PropertyID]; pr != nil {
		s += "; office: " + pr.Name + " (" + pr.ID + ")"
	}
	return s
}

// wcOfficesNearLocked: offices whose building is nearest (x,y); political = partisan offices and party chairs
// first. Ties by ID.
func wcOfficesNearLocked(x, y float64, n int, political bool) []string {
	type od struct {
		id string
		d  float64
	}
	var l []od
	for _, id := range wrSortedOfficeIDsLocked() {
		var e WROffice
		if !effectiveLocked("government_office", id, &e) || e.HolderID == "" {
			continue
		}
		if political && !e.Party && e.Kind != "party" {
			continue
		}
		d := 1e9
		if pr := wr.Props[e.PropertyID]; pr != nil && (pr.X != 0 || pr.Y != 0) && (x != 0 || y != 0) {
			d = math.Hypot(pr.X-x, pr.Y-y)
		}
		if e.Kind == "party" && political {
			d -= 1e8 // the parties' own people, first, for a political job
		}
		l = append(l, od{id, d})
	}
	sort.SliceStable(l, func(i, j int) bool {
		if l[i].d != l[j].d {
			return l[i].d < l[j].d
		}
		return l[i].id < l[j].id
	})
	var out []string
	for i := 0; i < len(l) && len(out) < n; i++ {
		out = append(out, l[i].id)
	}
	return out
}

// wcPropertyLineLocked: a property, its owner (by reference) and who answers for it.
func wcPropertyLineLocked(id string, full bool) string {
	var p WRProperty
	if !effectiveLocked("property", id, &p) {
		return ""
	}
	s := fmt.Sprintf("- Property %s (%s, %s): owner %s", p.Name, p.ID, firstNonEmpty(p.Type, "property"), wcOwnerRefLocked(p))
	if full {
		if p.ResponsibleID != "" {
			if r := wcPersonLocked(p.ResponsibleID); r != "" {
				s += "; responsible: " + r
			}
		}
		if p.ManagerID != "" {
			if r := wcPersonLocked(p.ManagerID); r != "" {
				s += "; manager: " + r
			}
		}
		if p.Access != "" && p.Access != "public" {
			s += "; access: " + p.Access + " (meet outside unless invited)"
		}
	}
	for _, b := range p.Businesses {
		if b.Operator == "player" {
			s += "; " + playerName() + "'s business " + b.Name + " is there"
		}
	}
	return s
}

func wcOwnerRefLocked(p WRProperty) string {
	if p.OwnerID == "player" {
		return playerName()
	}
	if o := wr.Orgs[p.OwnerID]; o != nil {
		s := o.Name + " (" + o.ID + ")"
		if o.LeaderID != "" {
			if l := wcPersonLocked(o.LeaderID); l != "" {
				s += ", led by " + l
			}
		}
		return s
	}
	if r := wcPersonLocked(p.OwnerID); r != "" {
		return r
	}
	return "unknown"
}

// wcNearbyPropsLocked: properties within r of (x,y), nearest first, ties by ID.
func wcNearbyPropsLocked(x, y, r float64, n int, skip string) []string {
	if x == 0 && y == 0 {
		return nil
	}
	type pd struct {
		id string
		d  float64
	}
	var l []pd
	for _, id := range wrSortedPropIDsLocked() {
		p := wr.Props[id]
		if id == skip || p.ProviderRemovedBy != "" || (p.X == 0 && p.Y == 0) {
			continue
		}
		if d := math.Hypot(p.X-x, p.Y-y); d <= r {
			l = append(l, pd{id, d})
		}
	}
	sort.SliceStable(l, func(i, j int) bool { return l[i].d < l[j].d })
	var out []string
	for i := 0; i < len(l) && i < n; i++ {
		out = append(out, l[i].id)
	}
	return out
}

func wcOwnedByLocked(ids map[string]bool, n int) []string {
	var out []string
	for _, id := range wrSortedPropIDsLocked() {
		var p WRProperty
		if effectiveLocked("property", id, &p) && ids[p.OwnerID] {
			out = append(out, id)
			if len(out) >= n {
				break
			}
		}
	}
	return out
}

func wcPlayerBusinessPropsLocked(n int) []string {
	var out []string
	for _, id := range wrSortedPropIDsLocked() {
		var p WRProperty
		if effectiveLocked("property", id, &p) && playerRunsBusinessIn(p) {
			out = append(out, id)
			if len(out) >= n {
				break
			}
		}
	}
	return out
}

func wcOrgLineLocked(id string, gids map[string]bool) string {
	var o WROrg
	if !effectiveLocked("organization", id, &o) {
		return ""
	}
	s := fmt.Sprintf("- Organization %s (%s, %s)", o.Name, o.ID, o.Type)
	if o.LeaderID != "" && !gids[o.LeaderID] {
		if p := wcPersonLocked(o.LeaderID); p != "" {
			s += ": led by " + p
		}
	}
	return s
}

// wcGiverOrgsLocked: the giver's own memberships.
func wcGiverOrgsLocked(g NPC, gids map[string]bool) []string {
	var out []string
	affs := affiliationsOfLocked(gids, &g)
	sort.Slice(affs, func(i, j int) bool { return affs[i].ID < affs[j].ID })
	for _, a := range affs {
		var o WROrg
		if effectiveLocked("organization", a.OrgID, &o) {
			s := fmt.Sprintf("- %s is in %s (%s, %s)", g.Name, o.Name, o.ID, firstNonEmpty(a.Role, "member"))
			if o.LeaderID != "" && !gids[o.LeaderID] {
				if p := wcPersonLocked(o.LeaderID); p != "" {
					s += "; led by " + p
				}
			}
			out = append(out, s)
		}
	}
	return out
}

// wcGangsNearLocked: gangs with a territory near (x,y), with their leader.
func wcGangsNearLocked(x, y float64, n int) []string {
	if x == 0 && y == 0 {
		return nil
	}
	tids := make([]string, 0, len(wr.Terrs))
	for id := range wr.Terrs {
		tids = append(tids, id)
	}
	sort.Strings(tids)
	var out []string
	done := map[string]bool{}
	for _, tid := range tids {
		t := wr.Terrs[tid]
		o := wr.Orgs[t.OrgID]
		if o == nil || done[o.ID] || !isGangType(o.Type) || o.LeaderID == "" || math.Hypot(x-t.X, y-t.Y) > t.R+600 {
			continue
		}
		if p := wcPersonLocked(o.LeaderID); p != "" {
			done[o.ID] = true
			out = append(out, "- "+o.Name+" ("+o.ID+", a gang around "+t.District+"): led by "+p)
			if len(out) >= n {
				break
			}
		}
	}
	return out
}

// wrContext: the records that matter at a spot (and for one person), for IntelEngine and mods. (2.2.58) The
// property there by reference: its ID, owner (ID, name, type), responsible person, manager, occupants,
// organizations, access and coordinates, from the effective records (mod and dashboard changes applied); the
// properties around sorted by distance (ties by ID); the organizations and gangs with influence; that person's
// memberships.
func wrContext(x, y float64, actor string, radius float64) map[string]any {
	worldEnsure()
	if radius <= 0 {
		radius = 150
	}
	out := map[string]any{}
	pl, d := nearestPlace(x, y)
	var here string
	if pl.Name != "" && d < 80 {
		if p, ok := propertyAt(pl.X, pl.Y, pl.Name, 40); ok {
			here = p.ID
		}
	}
	wrMu.Lock()
	defer wrMu.Unlock()
	if here != "" {
		var p WRProperty
		effectiveLocked("property", here, &p)
		out["locationId"] = p.ID
		out["property"] = p
		out["propertyRef"] = wcPropRefLocked(p, x, y)
		out["propertyOwner"] = ownerWordsLocked(p)
		if o := wr.Orgs[p.ManagedBy]; o != nil {
			out["managingOrganization"] = o.Name
		}
		if v, ok := actorViewLocked(p.ResponsibleID); ok {
			out["responsibleOfficial"] = v
		}
	}
	type pd struct {
		ref map[string]any
		d   float64
		id  string
	}
	var near []pd
	var pol []map[string]any
	for _, id := range wrSortedPropIDsLocked() {
		var e WRProperty
		effectiveLocked("property", id, &e)
		if e.ProviderRemovedBy != "" || (e.X == 0 && e.Y == 0) {
			continue
		}
		dd := math.Hypot(e.X-x, e.Y-y)
		if dd > radius {
			continue
		}
		near = append(near, pd{wcPropRefLocked(e, x, y), dd, id})
		if o := wr.Orgs[e.OwnerID]; o != nil && (o.Type == "political_party" || o.Type == "political_campaign" || o.Type == "political_committee") {
			pol = append(pol, map[string]any{"organizationId": o.ID, "name": o.Name, "propertyId": e.ID})
		}
	}
	sort.SliceStable(near, func(i, j int) bool {
		if near[i].d != near[j].d {
			return near[i].d < near[j].d
		}
		return near[i].id < near[j].id
	})
	var owners []map[string]any
	for i := 0; i < len(near) && i < 8; i++ {
		owners = append(owners, near[i].ref)
	}
	out["relevantPropertyOwners"] = orEmptyMaps(owners)
	out["nearbyPoliticalOrganizations"] = orEmptyMaps(pol)
	var gangs []map[string]any
	tids := make([]string, 0, len(wr.Terrs))
	for id := range wr.Terrs {
		tids = append(tids, id)
	}
	sort.Strings(tids)
	for _, tid := range tids {
		t := wr.Terrs[tid]
		if t.R > 0 && math.Hypot(t.X-x, t.Y-y) <= t.R+radius {
			if o := wr.Orgs[t.OrgID]; o != nil {
				gangs = append(gangs, map[string]any{"organizationId": o.ID, "name": o.Name, "territoryId": t.ID, "kind": t.Kind, "influence": t.Influence})
			}
		}
	}
	out["territories"] = orEmptyMaps(gangs)
	if actor != "" {
		ids := map[string]bool{actor: true}
		var np *NPC
		if n, ok := apiPerson(actor); ok {
			np = &n
			for _, x := range actorIDsForVNLocked(n.VNID) {
				ids[x] = true
			}
		}
		out["affiliations"] = affiliationsOfLocked(ids, np)
		out["offices"] = officesOfLocked(ids)
	}
	return out
}

// wcPropRefLocked: a property as references (never a copy of the people).
func wcPropRefLocked(e WRProperty, x, y float64) map[string]any {
	ownerName := ownerWordsLocked(e)
	var orgs []string
	if e.ManagedBy != "" {
		orgs = append(orgs, e.ManagedBy)
	}
	if e.OccupyingOrgID != "" && e.OccupyingOrgID != e.ManagedBy {
		orgs = append(orgs, e.OccupyingOrgID)
	}
	orgs = append(orgs, e.InfluenceOrgIDs...)
	var biz []string
	for _, b := range e.Businesses {
		biz = append(biz, b.ID)
	}
	return map[string]any{
		"propertyId": e.ID, "name": e.Name, "propertyType": e.Type,
		"ownerId": e.OwnerID, "ownerName": ownerName, "ownerType": e.OwnerType, "owner": ownerName,
		"responsibleActorId": e.ResponsibleID, "managerId": e.ManagerID,
		"occupantIds": orEmptyStrs(e.OccupantIDs), "organizationIds": orEmptyStrs(orgs), "businessIds": orEmptyStrs(biz),
		"access": e.Access, "x": e.X, "y": e.Y, "z": e.Z, "distanceM": math.Round(math.Hypot(e.X-x, e.Y-y)),
	}
}

func orEmptyMaps(l []map[string]any) []map[string]any {
	if l == nil {
		return []map[string]any{}
	}
	return l
}

func orEmptyStrs(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// ---------------------------------------------------------------- opportunities in conversation (2.2.58)

// opportunityAskRe: the player asking for something an opportunity answers.
var opportunityAskRe = regexp.MustCompile(`(?i)\b(let'?s do something( fun)?|introduce me|meet your (friends|family|boss|people|crew)|visit your (family|folks|parents|place)|know anyone (who|that)|anyone who owns|who owns (property|buildings?)|business owners?|any (work|jobs?) for me|got (any )?work|need (any )?help with anything|can i meet)\b`)

func relLevelRank(level string) int {
	return map[string]int{"met once": 1, "acquaintance": 2, "friend": 3, "close friend": 4, "partner": 4, "confidant": 5}[level]
}

// worldOpportunityNote: real things this person could bring up (a friend's place, their family, their
// organization's people, another building of theirs), by how well they know the player: nothing private for an
// acquaintance, family and private places for a friend, their organization's leader for a close friend. Only
// facts on record; it becomes a plan only through the usual actions when the player wants it.
func worldOpportunityNote(n NPC, asked bool) []string {
	if n.Key == "" || n.VNID == "" {
		return nil
	}
	lv := relLevelRank(relationLevel(getRelation(n.Key, "player")))
	if lv < 2 {
		return nil
	}
	c := hangoutCircle(n)
	var facts []string
	add := func(s string) {
		if len(facts) < 3 {
			facts = append(facts, s)
		}
	}
	if ids := hostPropsOf(n); len(ids) > 0 {
		if p, ok := propertyByID(ids[0]); ok && lv >= 2 {
			add("you have " + p.Name + " (you could show it to " + playerName() + ")")
		}
	}
	keys := make([]string, 0, len(c.Hosts))
	for k := range c.Hosts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == n.Key || len(c.Hosts[k]) == 0 || lv < 3 {
			continue
		}
		if f, ok := personaByKey(k); ok {
			if p, ok := propertyByID(c.Hosts[k][0]); ok {
				add("your friend " + f.Name + " has " + p.Name)
			}
		}
	}
	if lv >= 3 && len(c.Family) > 0 {
		var names []string
		for _, k := range c.Family {
			if f, ok := personaByKey(k); ok {
				names = append(names, f.Name)
			}
		}
		if len(names) > 0 {
			add("your family (" + strings.Join(names, ", ") + ") could meet " + playerName())
		}
	}
	if len(c.Business) > 0 && lv >= 2 {
		for _, k := range c.Business {
			if k == n.Key {
				continue
			}
			if f, ok := personaByKey(k); ok {
				add("you know " + f.Name + " (" + firstNonEmpty(f.Occupation, "in business") + ")")
				break
			}
		}
	}
	if len(c.OrgPeople) > 0 && lv >= 3 {
		add("the people from your organization get together; you could bring " + playerName())
	}
	if len(facts) == 0 {
		return nil
	}
	if asked {
		return []string{"[OPPORTUNITIES YOU KNOW OF] Real things you could offer, if they answer what " + playerName() + " asked: " + strings.Join(facts, "; ") + ". Only these (never make up a person, a place or an event). Saying it isn't a plan: if he says yes, make it real with the usual actions (a hangout or an invitation)."}
	}
	return []string{"[SOMETHING YOU COULD MENTION] Only if it fits what you're talking about, and at most one: " + facts[rand.Intn(len(facts))] + ". Mentioning it isn't a plan or a job."}
}
