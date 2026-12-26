package main

// (2.2.56) What people know from the World Registry, and the World Context Query Service.
//
// Knowledge is by who they are, not everything for everyone:
//   - anyone, when it comes up: the Governor, the Mayor, the parties, publicly known officials, who owns a
//     government building (public knowledge: knowing the Governor's name isn't knowing the Governor);
//   - government staff: their department, its head, its buildings;
//   - party members: their party's leadership;
//   - locals (they live or work within 300 m): who owns a private building nearby, which crew uses it;
//   - gang members: their own gang, their role, its leader, its allies and rivals, its places;
//   - police: the publicly known gangs and their leaders.
// Only what was asked about goes in a prompt (a few short lines), and every name in it is a record: the
// prompt says no office holder exists but those.

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	ownTopicRe    = regexp.MustCompile(`(?i)\b(who owns|whose (place|building|house|land|property)|owner|owns (this|that|it|the)|landlord|who runs|in charge|who'?s the boss|who manages|who uses (this|that)|belongs to)\b`)
	politicsRe    = regexp.MustCompile(`(?i)\b(governor|mayor|senator|congress(man|woman)?|representative|council(man|woman| member)?|commissioner|politic\w*|party|republican|democrat\w*|elect\w*|government|city hall|official|administration|department|director)\b`)
	gangTopicRe   = regexp.MustCompile(`(?i)\b(gang|crew|set|cartel|mafia|mob|turf|territory|who (are|were) (those|these|they)|run(s)? (this|that|the) (block|area|street|neighborhood|hood)|polilla|kingfishers|cash city|guardia|gravellis|san 4 san|final chapter|m7|kolt|fap|ptt|3am)\b`)
	govEmployerRe = regexp.MustCompile(`(?i)^(gov_|dept_|office_|council_|leg_)`)
)

// worldNotes: the registry lines for someone's prompt (empty when nothing applies).
func worldNotes(n NPC, target string) []string {
	if !C().WorldRegistry || n.Key == "" {
		return nil
	}
	worldEnsure()
	said := ""
	if target == "player" {
		if t, at := lastPlayerLineTo(firstNonEmpty(n.ID, n.Key)); t != "" && time.Since(at) < 90*time.Second {
			said = t
		}
	}
	var out []string
	out = append(out, worldSelfNotes(n)...)
	if said != "" {
		if ownTopicRe.MatchString(said) {
			out = append(out, worldPropertyNote(n)...)
		}
		if politicsRe.MatchString(said) {
			out = append(out, worldPoliticsNote(n)...)
		}
		if gangTopicRe.MatchString(said) {
			out = append(out, worldGangNote(n)...)
		}
	}
	// (2.2.58) real opportunities they could bring up: when asked, and now and then otherwise (one in eight lines)
	if target == "player" {
		if asked := said != "" && opportunityAskRe.MatchString(said); asked || rand.Intn(8) == 0 {
			out = append(out, worldOpportunityNote(n, asked)...)
		}
	}
	return out
}

// worldSelfNotes: who they are in the world: office, party, employer and its head, gang, crew. Short.
func worldSelfNotes(n NPC) []string {
	wrMu.Lock()
	defer wrMu.Unlock()
	ids := map[string]bool{}
	if n.VNID != "" {
		for _, x := range actorIDsForVNLocked(n.VNID) {
			ids[x] = true
		}
	}
	var parts []string
	for _, of := range officesOfLocked(ids) {
		s := "Office: " + of.Title
		if o := wr.Orgs[of.OrgID]; o != nil {
			s += " (" + o.Name + ")"
		}
		if p := wr.Props[of.PropertyID]; p != nil {
			s += ", office at " + p.Name
		}
		parts = append(parts, s)
	}
	var gangLine string
	for _, a := range affiliationsOfLocked(ids, &n) {
		var o WROrg
		if !effectiveLocked("organization", a.OrgID, &o) {
			continue
		}
		switch {
		case a.Kind == "party":
			s := "Party: " + o.Name
			if o.LeaderID != "" && !ids[o.LeaderID] {
				if v, ok := actorViewLocked(o.LeaderID); ok {
					s += " (its state chair: " + v.Name + ")"
				}
			}
			parts = append(parts, s)
		case a.Kind == "gang" || isGangType(o.Type):
			gangLine = gangSelfLineLocked(o, a, ids)
		case a.Kind == "crew" || o.Type == "player_crew":
			parts = append(parts, fmt.Sprintf("You're in %s (%s)", o.Name, firstNonEmpty(a.Role, "member")))
		case a.Kind == "employer" && govEmployerRe.MatchString(o.ID):
			s := "Employer: " + o.Name
			if o.LeaderID != "" && !ids[o.LeaderID] {
				if v, ok := actorViewLocked(o.LeaderID); ok {
					s += " (head: " + v.Name + ")"
				}
			}
			if a.Role != "" && !strings.EqualFold(a.Role, "member") && !hasOfficeTitle(parts, a.Role) {
				s += ", as " + a.Role
			}
			parts = append(parts, s)
		default:
			parts = append(parts, fmt.Sprintf("Member of %s (%s)", o.Name, firstNonEmpty(a.Role, "member")))
		}
	}
	var out []string
	if len(parts) > 0 {
		out = append(out, "[YOUR PLACE IN THE WORLD] "+strings.Join(parts, ". ")+".")
	}
	if gangLine != "" {
		out = append(out, gangLine)
	}
	// what they own or manage (a count and the one that matters)
	owned, managed := 0, 0
	var first string
	for _, p := range wr.Props {
		var e WRProperty
		effectiveLocked("property", p.ID, &e)
		if ids[e.OwnerID] {
			owned++
			if first == "" {
				first = e.Name
			}
		} else if ids[e.ManagerID] || ids[e.ResponsibleID] {
			managed++
		}
	}
	if owned > 0 || managed > 0 {
		s := "[YOUR PROPERTY]"
		if owned > 0 {
			s += fmt.Sprintf(" You own %d propert%s (%s%s).", owned, map[bool]string{true: "y", false: "ies"}[owned == 1], first, map[bool]string{true: "", false: " among them"}[owned == 1])
		}
		if managed > 0 {
			s += fmt.Sprintf(" You manage or are responsible for %d you don't own.", managed)
		}
		out = append(out, s)
	}
	return out
}

func hasOfficeTitle(parts []string, role string) bool {
	for _, p := range parts {
		if strings.Contains(p, role) {
			return true
		}
	}
	return false
}

func isGangType(t string) bool {
	switch t {
	case "street_gang", "criminal_organization", "motorcycle_club", "criminal_syndicate", "organized_crime_family", "cartel", "independent_crew", "prison_gang":
		return true
	}
	return false
}

// gangSelfLineLocked: a gang member's own knowledge: their gang, role, leader, allies and rivals, a few places.
func gangSelfLineLocked(o WROrg, a WRAffiliation, ids map[string]bool) string {
	s := fmt.Sprintf("[YOUR GANG] You're with %s (%s).", o.Name, firstNonEmpty(a.Role, "member"))
	if o.LeaderID != "" {
		if ids[o.LeaderID] {
			s += " You lead it."
		} else if v, ok := actorViewLocked(o.LeaderID); ok && !v.Dead {
			s += " It's led by " + v.Name + "."
		}
	} else if o.Vacant {
		s += " Nobody leads it right now."
	}
	var allies, rivals []string
	for _, r := range wr.Rels {
		var other string
		switch {
		case r.Src == o.ID:
			other = r.Tgt
		case r.Tgt == o.ID:
			other = r.Src
		default:
			continue
		}
		if x := wr.Orgs[other]; x != nil {
			switch r.Rel {
			case "allied", "friendly", "affiliated", "commercial_partner":
				allies = append(allies, x.Name)
			case "rival", "hostile":
				rivals = append(rivals, x.Name)
			}
		}
	}
	if len(allies) > 0 {
		s += " Friendly with: " + strings.Join(allies, ", ") + "."
	}
	if len(rivals) > 0 {
		s += " Rivals: " + strings.Join(rivals, ", ") + "."
	}
	var ps []string
	for _, p := range wr.Props {
		if p.OccupyingOrgID == o.ID || p.OwnerID == o.ID {
			ps = append(ps, p.Name)
		}
	}
	for _, t := range wr.Terrs {
		if t.OrgID == o.ID && t.District != "" {
			ps = append(ps, t.District)
		}
	}
	if len(ps) > 0 {
		sort.Strings(ps)
		if len(ps) > 3 {
			ps = ps[:3]
		}
		s += " Your places: " + strings.Join(ps, ", ") + "."
	}
	return s
}

// isLocalTo: they live or work within r metres of x,y (or are there now and have been seen around before).
func isLocalTo(n NPC, x, y, r float64) bool {
	if a := homeOf(n); a != nil && (a.X != 0 || a.Y != 0) && math.Hypot(a.X-x, a.Y-y) <= r {
		return true
	}
	if wp, ok := workplaceOf(n); ok && (wp.LocationCoords[0] != 0 || wp.LocationCoords[1] != 0) && math.Hypot(wp.LocationCoords[0]-x, wp.LocationCoords[1]-y) <= r {
		return true
	}
	if e, ok := employeeByKey(n.Key); ok && e.Status == "active" && math.Hypot(e.WorkX-x, e.WorkY-y) <= r {
		return true
	}
	return false
}

// worldPropertyNote: "who owns this building?": the property where the player is (within 60 m of the nearest
// place), as this person would know it.
func worldPropertyNote(n NPC) []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	pl, d := nearestPlace(s.Player.X, s.Player.Y)
	if pl.Name == "" || d > 80 {
		return nil
	}
	p, ok := propertyAt(pl.X, pl.Y, pl.Name, 40)
	if !ok {
		return nil
	}
	wrMu.Lock()
	defer wrMu.Unlock()
	ids := map[string]bool{}
	if n.VNID != "" {
		for _, x := range actorIDsForVNLocked(n.VNID) {
			ids[x] = true
		}
	}
	owner := ownerWordsLocked(p)
	insider := ids[p.OwnerID] || ids[p.ManagerID] || ids[p.ResponsibleID]
	for _, o := range p.OccupantIDs {
		if ids[o] {
			insider = true
		}
	}
	if e, ok := employeeByKey(n.Key); ok && e.Status == "active" && strings.EqualFold(e.WorkName, p.Place) {
		insider = true
	}
	local := insider || isLocalTo(n, p.X, p.Y, 300)
	var b strings.Builder
	b.WriteString("[THIS PLACE: " + p.Name + "] ")
	switch {
	case ids[p.OwnerID]:
		b.WriteString("It's yours: you own it.")
	case p.PublicKnownOwner:
		fmt.Fprintf(&b, "Everyone knows: it belongs to %s.", owner)
		if p.ManagedBy != "" && p.ManagedBy != p.OwnerID {
			if o := wr.Orgs[p.ManagedBy]; o != nil {
				fmt.Fprintf(&b, " %s uses it.", o.Name)
			}
		}
		if p.ResponsibleID != "" {
			if v, ok := actorViewLocked(p.ResponsibleID); ok && !v.Dead {
				fmt.Fprintf(&b, " The one in charge is %s, as far as you know (you know of them; you don't know them personally).", v.Name)
			}
		}
	case local:
		fmt.Fprintf(&b, "You know who owns it: %s.", owner)
		if p.ManagerID != "" {
			if v, ok := actorViewLocked(p.ManagerID); ok {
				fmt.Fprintf(&b, " %s manages it.", v.Name)
			}
		}
	default:
		b.WriteString("You don't know who owns it: say so (\"no idea\", or a guess you call a guess).")
	}
	if len(p.Businesses) > 0 && (local || insider) { // (2.2.58) who runs the business(es) there, not who owns the building
		var bits []string
		for _, bz := range p.Businesses {
			who := ""
			if bz.Operator == "player" {
				who = playerName()
			} else if v, ok := actorViewLocked(bz.Operator); ok {
				who = v.Name
			}
			if who != "" {
				bits = append(bits, bz.Name+" is run by "+who)
			}
		}
		if len(bits) > 0 {
			b.WriteString(" " + strings.Join(bits, "; ") + " (running a business there is not owning the building).")
		}
	}
	if p.OccupyingOrgID != "" && (local || n.Police) {
		if o := wr.Orgs[p.OccupyingOrgID]; o != nil {
			fmt.Fprintf(&b, " %s uses the place (that's not the same as owning it).", o.Name)
		}
	}
	b.WriteString(" Only these facts: never make up an owner.")
	return []string{b.String()}
}

// ownerWordsLocked: the owner as people say it ("the Government of Leonida", "Marcus Hayes", "Hayes Holdings").
func ownerWordsLocked(p WRProperty) string {
	if p.OwnerID == "player" {
		return playerName()
	}
	if o := wr.Orgs[p.OwnerID]; o != nil {
		return o.Name
	}
	if v, ok := actorViewLocked(p.OwnerID); ok {
		return v.Name
	}
	return "someone nobody seems to know"
}

// worldPoliticsNote: the public offices (who holds them, their party), and the rule that nobody else does.
func worldPoliticsNote(n NPC) []string {
	wrMu.Lock()
	defer wrMu.Unlock()
	var lines []string
	ids := map[string]bool{}
	if n.VNID != "" {
		for _, x := range actorIDsForVNLocked(n.VNID) {
			ids[x] = true
		}
	}
	var offs []WROffice
	for _, o := range wr.Offices {
		var e WROffice
		effectiveLocked("government_office", o.ID, &e)
		offs = append(offs, e)
	}
	sort.Slice(offs, func(i, j int) bool { return officeOrder(offs[i]) < officeOrder(offs[j]) })
	govStaff := false
	for _, a := range affiliationsOfLocked(ids, &n) {
		if a.Kind == "employer" && govEmployerRe.MatchString(a.OrgID) {
			govStaff = true
		}
	}
	for _, e := range offs {
		if !e.Public && !govStaff {
			continue
		}
		who := "vacant right now"
		if e.HolderID != "" {
			v, ok := actorViewLocked(e.HolderID)
			if !ok || v.Dead {
				continue
			}
			who = v.Name
			if ids[e.HolderID] {
				who += " (you)"
			}
			if p := partyOfLocked(e.HolderID); p != "" {
				who += ", " + p
			} else if e.Party {
				who += ", independent"
			}
		}
		lines = append(lines, e.Title+": "+who)
		if len(lines) >= 8 {
			break
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return []string{"[PUBLIC OFFICES, as anyone who follows the news knows them] " + strings.Join(lines, "; ") +
		". Parties: the Republican Party and the Democratic Party. These are the only office holders: never name anyone else as holding one, and an office not listed here you don't know about. Knowing who they are isn't knowing them: you've never met them unless you have."}
}

func officeOrder(o WROffice) int {
	for i, id := range []string{"office_leonida_governor", "office_vc_mayor", "office_leonida_lt_governor", "office_us_senator_leonida_1", "office_us_senator_leonida_2", "office_us_rep_leonida_1", "office_party_rep_chair", "office_party_dem_chair"} {
		if o.ID == id {
			return i
		}
	}
	return 100
}

// partyOfLocked: someone's party ("" none).
func partyOfLocked(actor string) string {
	for _, a := range wr.Affils {
		if a.ActorID == actor && a.Kind == "party" && a.Ended == "" {
			if o := wr.Orgs[a.OrgID]; o != nil {
				return o.Name
			}
		}
	}
	if a := wr.Actors[actor]; a != nil && a.ResolvedVN != "" {
		for _, af := range wr.Affils {
			if af.ActorID == a.ResolvedVN && af.Kind == "party" && af.Ended == "" {
				if o := wr.Orgs[af.OrgID]; o != nil {
					return o.Name
				}
			}
		}
	}
	return ""
}

// worldGangNote: the gangs around here, as this person would know them.
func worldGangNote(n NPC) []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, p := range s.Peds {
		if p.Dead || s.distToPlayer(p) > 80 {
			continue
		}
		if g := gangOfGroup(groupName(uint32(p.Grp))); g != "" {
			seen[g] = true
		}
		if x := npcSnapshot(p.ID); x.ModelName != "" {
			if g := gangOfModel(x.ModelName); g != "" {
				seen[g] = true
			}
		}
	}
	wrMu.Lock()
	defer wrMu.Unlock()
	for _, t := range wr.Terrs {
		if t.R > 0 && math.Hypot(t.X-s.Player.X, t.Y-s.Player.Y) <= t.R+150 {
			seen[t.OrgID] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	own := npcGang(n)
	local := isLocalTo(n, s.Player.X, s.Player.Y, 400)
	var lines []string
	for id := range seen {
		var o WROrg
		if !effectiveLocked("organization", id, &o) {
			continue
		}
		if id == own {
			continue // their own: in [YOUR GANG]
		}
		switch {
		case n.Police:
			l := o.Name
			if o.LeaderID != "" && o.Publicly {
				if v, ok := actorViewLocked(o.LeaderID); ok && !v.Dead {
					l += " (known leader: " + v.Name + ")"
				}
			}
			lines = append(lines, l)
		case local:
			l := o.Name + " (you've seen them around here)"
			if o.LeaderID != "" && seeded(n.Key+id, "rumor")%2 == 0 {
				if v, ok := actorViewLocked(o.LeaderID); ok && !v.Dead {
					l += "; word is " + strings.Fields(v.Name)[0] + " runs it (a rumour)"
				}
			}
			lines = append(lines, l)
		default:
			lines = append(lines, "people from one of the local gangs (you don't know which)")
		}
	}
	sort.Strings(lines)
	if len(lines) == 0 {
		return nil
	}
	if len(lines) > 3 {
		lines = lines[:3]
	}
	return []string{"[GANGS AROUND HERE, as you know them] " + strings.Join(uniqStrings(lines), "; ") + ". Never make up a gang's name or who leads it."}
}

func uniqStrings(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range l {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---------------------------------------------------------------- World Context Query Service

var recRefRe = regexp.MustCompile(`^rec:([A-Za-z0-9_\-]+)$`)

// questActorRefs (2.2.58): every place a job names a person: each step's params (actorId, otherId, ownerId,
// passengerId and any other "...Id" or list of them), the participants, and the people locations belong to. Only
// those: never free text.
func questActorRefs(q *Quest, visit func(get func() any, set func(any))) {
	for _, o := range q.Objectives {
		if o == nil {
			continue
		}
		for k := range o.Params {
			k := k
			lk := strings.ToLower(k)
			if !(strings.HasSuffix(lk, "id") || strings.HasSuffix(lk, "ids") || lk == "participants" || lk == "people" || lk == "who") || lk == "locationkey" || lk == "questid" || lk == "itemid" {
				continue
			}
			o := o
			visit(func() any { return o.Params[k] }, func(v any) { o.Params[k] = v })
		}
	}
	for i := range q.Participants {
		i := i
		visit(func() any { return q.Participants[i].ActorID }, func(v any) {
			if s, ok := v.(string); ok {
				q.Participants[i].ActorID = s
			}
		})
	}
	for _, l := range q.Locations {
		if l == nil {
			continue
		}
		l := l
		visit(func() any { return l.ActorID }, func(v any) {
			if s, ok := v.(string); ok {
				l.ActorID = s
			}
		})
	}
}

// worldResolveRecRefs: "rec:<actor>" in a job becomes the real person. (2.2.58) Every reference is checked first
// (it exists, isn't dead or gone) and only then are the ones that need it made into full characters, so a bad
// answer leaves nobody made for nothing.
func worldResolveRecRefs(q *Quest) error {
	var refs []string
	collect := func(v any) {
		switch t := v.(type) {
		case string:
			if m := recRefRe.FindStringSubmatch(strings.TrimSpace(t)); m != nil {
				refs = append(refs, m[1])
			}
		case []any:
			for _, x := range t {
				if s, ok := x.(string); ok {
					if m := recRefRe.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
						refs = append(refs, m[1])
					}
				}
			}
		}
	}
	questActorRefs(q, func(get func() any, _ func(any)) { collect(get()) })
	if len(refs) == 0 {
		return nil
	}
	worldEnsure()
	wrMu.Lock()
	for _, id := range refs {
		a := wr.Actors[id]
		if a == nil {
			wrMu.Unlock()
			return fmt.Errorf("rec:%s isn't a person in WORLD RECORDS: use one listed there", id)
		}
		var e WRActor
		effectiveLocked("actor", id, &e)
		if e.Status == "dead" || e.Status == "left" {
			wrMu.Unlock()
			return fmt.Errorf("%s (rec:%s) is %s: they can't be in it", e.Name(), id, e.Status)
		}
		if e.ResolvedVN != "" {
			if n, ok := personaByID(e.ResolvedVN); ok && n.Deceased {
				wrMu.Unlock()
				return fmt.Errorf("%s is dead: they can't be in it", e.Name())
			}
		}
	}
	wrMu.Unlock()
	ids := map[string]string{}
	for _, id := range refs {
		if ids[id] != "" {
			continue
		}
		vn, err := wrResolveActor(id, "the job "+q.Title)
		if err != nil {
			return fmt.Errorf("rec:%s: %v", id, err)
		}
		ids[id] = vn
	}
	swap := func(v any) any {
		switch t := v.(type) {
		case string:
			if m := recRefRe.FindStringSubmatch(strings.TrimSpace(t)); m != nil {
				return ids[m[1]]
			}
		case []any:
			out := make([]any, len(t))
			for i, x := range t {
				out[i] = x
				if s, ok := x.(string); ok {
					if m := recRefRe.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
						out[i] = ids[m[1]]
					}
				}
			}
			return out
		}
		return v
	}
	questActorRefs(q, func(get func() any, set func(any)) { set(swap(get())) })
	return nil
}

// ---------------------------------------------------------------- decorators (for prompts and triggers)

func init() {
	deco("World", "property_owner", "place name", "string", "(2.2.56) Who owns the property at a place (the World Registry; made the first time it's asked).", `{{ property_owner("Vice City Hall") }}`, func(a []any) (any, error) {
		name := argStr(a, 0)
		for _, p := range places {
			if strings.EqualFold(p.Name, name) {
				if pr, ok := propertyAt(p.X, p.Y, p.Name, 40); ok {
					wrMu.Lock()
					defer wrMu.Unlock()
					return ownerWordsLocked(pr), nil
				}
			}
		}
		return "", nil
	})
	deco("World", "office_holder", "office id", "string", "(2.2.56) Who holds an office (\"office_leonida_governor\").", `{{ office_holder("office_vc_mayor") }}`, func(a []any) (any, error) {
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		var e WROffice
		if effectiveLocked("government_office", argStr(a, 0), &e) {
			if v, ok := actorViewLocked(e.HolderID); ok {
				return v.Name, nil
			}
		}
		return "", nil
	})
	deco("World", "party_of", "actor", "string", "(2.2.56) Someone's political party (\"\" none).", `{{ party_of(npc.UUID) }}`, func(a []any) (any, error) {
		worldEnsure()
		n, ok := apiPerson(argStr(a, 0))
		wrMu.Lock()
		defer wrMu.Unlock()
		if ok {
			for _, id := range actorIDsForVNLocked(n.VNID) {
				if p := partyOfLocked(id); p != "" {
					return p, nil
				}
			}
		}
		return partyOfLocked(argStr(a, 0)), nil
	})
	deco("World", "organizations_of", "actor", "string", "(2.2.56) The organizations someone belongs to, comma-separated.", `{{ organizations_of(npc.UUID) }}`, func(a []any) (any, error) {
		worldEnsure()
		n, ok := apiPerson(argStr(a, 0))
		wrMu.Lock()
		defer wrMu.Unlock()
		ids := map[string]bool{argStr(a, 0): true}
		var np *NPC
		if ok {
			np = &n
			for _, x := range actorIDsForVNLocked(n.VNID) {
				ids[x] = true
			}
		}
		var names []string
		for _, af := range affiliationsOfLocked(ids, np) {
			if o := wr.Orgs[af.OrgID]; o != nil {
				names = append(names, o.Name)
			}
		}
		return strings.Join(names, ", "), nil
	})
	deco("World", "is_public_official", "actor", "bool", "(2.2.56) They hold a government or party office.", `{% if is_public_official(npc.UUID) %}`, func(a []any) (any, error) {
		worldEnsure()
		n, ok := apiPerson(argStr(a, 0))
		wrMu.Lock()
		defer wrMu.Unlock()
		ids := map[string]bool{argStr(a, 0): true}
		if ok {
			for _, x := range actorIDsForVNLocked(n.VNID) {
				ids[x] = true
			}
		}
		return len(officesOfLocked(ids)) > 0, nil
	})
	deco("World", "gang_of", "actor", "string", "(2.2.56) The gang someone is with (the game's relationship group, their gang model, or a membership).", `{{ gang_of(npc.UUID) }}`, func(a []any) (any, error) {
		n, ok := apiPerson(argStr(a, 0))
		if !ok {
			return "", nil
		}
		worldEnsure()
		wrMu.Lock()
		defer wrMu.Unlock()
		for _, af := range affiliationsOfLocked(map[string]bool{n.VNID: true}, &n) {
			if o := wr.Orgs[af.OrgID]; o != nil && isGangType(o.Type) {
				return o.Name, nil
			}
		}
		return "", nil
	})
}
