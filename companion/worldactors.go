package main

// (2.2.56) People in the World Registry: lightweight records (the Governor's name, party, office) that become
// full ViceNet characters only when they have to (the player meets them, a job needs them, they text the
// player). Their look comes from the game's own ped models by what they do (a suit for a senator, the gang's
// own models for a gang member), picked once and kept; their car comes from their office's vehicle profile,
// checked against the game's own vehicle list. Offices: one holder each, and an elected office never goes to
// someone who already holds another.

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func currentChainName() string { return filepath.Base(chainDir()) }

// ActorView: what anyone sees of a person in the registry, wherever they're kept.
type ActorView struct {
	ID         string `json:"actorId"`
	Name       string `json:"name"`
	Occupation string `json:"occupation"`
	VN         string `json:"vnId,omitempty"`
	Lazy       bool   `json:"lazy"`
	Dead       bool   `json:"dead"`
}

// actorViewLocked: a registry actor (wa_...), a ViceNet person (vn-...), or the player.
func actorViewLocked(id string) (ActorView, bool) {
	if id == "" {
		return ActorView{}, false
	}
	if id == "player" {
		return ActorView{ID: "player", Name: playerName(), Occupation: ""}, true
	}
	if a := wr.Actors[id]; a != nil {
		var e WRActor
		effectiveLocked("actor", id, &e)
		v := ActorView{ID: id, Name: e.Name(), Occupation: e.Occupation, VN: e.ResolvedVN, Lazy: e.ResolvedVN == "", Dead: e.Status == "dead"}
		if e.ResolvedVN != "" {
			if n, ok := personaByID(e.ResolvedVN); ok {
				v.Name, v.Dead = n.Name, n.Deceased
			}
		}
		return v, true
	}
	vn := strings.TrimPrefix(id, "vn:")
	if n, ok := personaByID(vn); ok {
		return ActorView{ID: n.VNID, Name: n.Name, Occupation: n.Occupation, VN: n.VNID, Dead: n.Deceased}, true
	}
	return ActorView{}, false
}

func actorView(id string) (ActorView, bool) {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	return actorViewLocked(id)
}

// actorIDsForVN: the registry IDs that are this ViceNet person (their vn id, and any lazy actor resolved to them).
func actorIDsForVNLocked(vn string) []string {
	if vn == "" {
		return nil
	}
	out := []string{vn}
	for _, a := range wr.Actors {
		if a.ResolvedVN == vn {
			out = append(out, a.ID)
		}
	}
	return out
}

// ---------------------------------------------------------------- offices

// officeConflictLocked: holder can take this office: a unique office has one holder, and nobody holds two
// elected offices (or an elected office and a department directorship) at once. Party posts are compatible.
func officeConflictLocked(officeID, holder string) error {
	of := wr.Offices[officeID]
	if of == nil {
		return fmt.Errorf("no office %q", officeID)
	}
	ids := map[string]bool{holder: true}
	if a := wr.Actors[holder]; a != nil && a.ResolvedVN != "" {
		ids[a.ResolvedVN] = true
	}
	if strings.HasPrefix(holder, "vn-") {
		for _, x := range actorIDsForVNLocked(holder) {
			ids[x] = true
		}
	}
	for _, o := range wr.Offices {
		if o.ID == officeID {
			continue
		}
		var e WROffice
		effectiveLocked("government_office", o.ID, &e)
		if !ids[e.HolderID] {
			continue
		}
		if e.Kind == "party" || of.Kind == "party" {
			continue // a party post goes with an office
		}
		return fmt.Errorf("%s already holds %s: offices that conflict can't go to the same person", holder, e.Title)
	}
	return nil
}

// assignOffice: a new holder (from the dashboard or a mod), with the events; the old one is "removed".
func assignOffice(officeID, holder, by string) error {
	worldEnsure()
	wrMu.Lock()
	of := wr.Offices[officeID]
	if of == nil {
		wrMu.Unlock()
		return fmt.Errorf("no office %q", officeID)
	}
	if holder != "" && !actorExistsLocked(holder) {
		wrMu.Unlock()
		return fmt.Errorf("no person %q", holder)
	}
	if holder != "" {
		if err := officeConflictLocked(officeID, holder); err != nil {
			wrMu.Unlock()
			return err
		}
	}
	var cur WROffice
	effectiveLocked("government_office", officeID, &cur)
	old := cur.HolderID
	wrMu.Unlock()
	if by == "" || by == "core" {
		wrMu.Lock()
		of.HolderID = holder
		bumpRevisionLocked("government_office", officeID)
		saveWorldLocked()
		wrMu.Unlock()
	} else if _, err := wrSetOverride(by, "government_office", officeID, map[string]any{"holderId": holder}, 100, true); err != nil {
		return err
	}
	ov, _ := actorView(old)
	nv, _ := actorView(holder)
	if old != "" && old != holder {
		worldEvent("government.official_removed", map[string]any{"officeId": officeID, "actorId": old}, ov.Name+" no longer holds "+of.Title)
	}
	if holder != "" {
		worldEvent("government.official_assigned", map[string]any{"officeId": officeID, "actorId": holder, "by": by}, nv.Name+" holds "+of.Title)
		if of.Kind == "elected" || of.Kind == "administration" {
			worldEvent("politics.official_appointed", map[string]any{"officeId": officeID, "actorId": holder}, "")
		}
	}
	wrMu.Lock()
	wrHistLocked("office", of.OrgID, fmt.Sprintf("%s: %s → %s (%s)", of.Title, firstNonEmpty(ov.Name, "vacant"), firstNonEmpty(nv.Name, "vacant"), firstNonEmpty(by, "core")))
	saveWorldLocked()
	wrMu.Unlock()
	return nil
}

// officesOfLocked: the offices this person holds now.
func officesOfLocked(ids map[string]bool) []WROffice {
	var out []WROffice
	for _, o := range wr.Offices {
		var e WROffice
		effectiveLocked("government_office", o.ID, &e)
		if e.HolderID != "" && ids[e.HolderID] {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ---------------------------------------------------------------- membership

// affiliationsOfLocked: someone's live memberships (explicit records, plus a gang the game puts them in).
func affiliationsOfLocked(ids map[string]bool, n *NPC) []WRAffiliation {
	var out []WRAffiliation
	for _, a := range wr.Affils {
		var e WRAffiliation
		effectiveLocked("affiliation", a.ID, &e)
		if ids[e.ActorID] && e.Ended == "" {
			out = append(out, e)
		}
	}
	if n != nil {
		if g := npcGang(*n); g != "" {
			dup := false
			for _, a := range out {
				if a.OrgID == g {
					dup = true
				}
			}
			if !dup {
				src := "native_game"
				if gangOfGroup(n.Group) == "" {
					src = "native_game (their gang ped model)"
				}
				out = append(out, WRAffiliation{ID: "native:" + n.VNID + ":" + g, ActorID: firstNonEmpty(n.VNID, n.Key), OrgID: g, Kind: "gang", Role: gangRoleOfModel(n.ModelName), Source: src})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OrgID < out[j].OrgID })
	return out
}

// gangRoleOfModel: what the game's model name says of their place in the gang (_ldr_ leader, _grd_ guard).
func gangRoleOfModel(model string) string {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "_ldr_"):
		return "crew leader"
	case strings.Contains(m, "_grd_"):
		return "enforcer"
	}
	return "member"
}

// addAffiliation: a membership (the dashboard, a mod, or ViceNet itself).
func addAffiliation(actor, org, kind, role, source string) (WRAffiliation, error) {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	if !actorExistsLocked(actor) {
		return WRAffiliation{}, fmt.Errorf("no person %q", actor)
	}
	o := wr.Orgs[org]
	if o == nil {
		return WRAffiliation{}, fmt.Errorf("no organization %q", org)
	}
	if kind == "" {
		kind = "member"
		switch o.Type {
		case "political_party":
			kind = "party"
		case "player_crew":
			kind = "crew"
		case "street_gang", "criminal_organization", "motorcycle_club", "criminal_syndicate", "organized_crime_family", "cartel", "independent_crew", "prison_gang":
			kind = "gang"
		}
	}
	if kind == "party" { // one party at a time
		for _, a := range wr.Affils {
			if a.ActorID == actor && a.Kind == "party" && a.Ended == "" && a.OrgID != org {
				a.Ended = wrNow()
			}
		}
	}
	for _, a := range wr.Affils {
		if a.ActorID == actor && a.OrgID == org && a.Ended == "" {
			a.Role = firstNonEmpty(role, a.Role)
			saveWorldLocked()
			return *a, nil
		}
	}
	id := wrNewIDLocked("aff")
	a := &WRAffiliation{ID: id, ActorID: actor, OrgID: org, Kind: kind, Role: firstNonEmpty(role, "member"), Since: wrNow(), Source: firstNonEmpty(source, "player")}
	wr.Affils[id] = a
	if a.Role != "member" {
		o.Roles[actor] = a.Role
	}
	saveWorldLocked()
	go worldEvent("organization.member_joined", map[string]any{"organizationId": org, "actorId": actor, "role": a.Role}, "")
	if kind == "party" {
		go worldEvent("politics.party_membership_changed", map[string]any{"partyId": org, "actorId": actor, "joined": true}, "")
	}
	return *a, nil
}

// endAffiliation: a membership ends (kept as history).
func endAffiliation(id string) bool {
	worldEnsure()
	wrMu.Lock()
	a := wr.Affils[id]
	if a == nil || a.Ended != "" {
		wrMu.Unlock()
		return false
	}
	a.Ended = wrNow()
	if o := wr.Orgs[a.OrgID]; o != nil {
		delete(o.Roles, a.ActorID)
	}
	org, actor, kind := a.OrgID, a.ActorID, a.Kind
	saveWorldLocked()
	wrMu.Unlock()
	worldEvent("organization.member_left", map[string]any{"organizationId": org, "actorId": actor}, "")
	if kind == "party" {
		worldEvent("politics.party_membership_changed", map[string]any{"partyId": org, "actorId": actor, "joined": false}, "")
	}
	return true
}

// MemberView: one member of an organization.
type MemberView struct {
	ActorView
	Role   string `json:"role"`
	Source string `json:"source"`
}

// orgMembersLocked: an organization's members: explicit memberships, office holders under it, and (for the
// game's gangs) the people ViceNet keeps whose relationship group or gang model is theirs.
func orgMembersLocked(org string, max int) []MemberView {
	seen := map[string]bool{}
	var out []MemberView
	add := func(id, role, src string) {
		if id == "" || seen[id] || (max > 0 && len(out) >= max) {
			return
		}
		v, ok := actorViewLocked(id)
		if !ok {
			return
		}
		seen[id] = true
		if v.VN != "" {
			seen[v.VN] = true
		}
		out = append(out, MemberView{ActorView: v, Role: role, Source: src})
	}
	var o WROrg
	if !effectiveLocked("organization", org, &o) {
		return nil
	}
	if o.LeaderID != "" {
		add(o.LeaderID, firstNonEmpty(o.Roles[o.LeaderID], "leader"), firstNonEmpty(o.LeaderSource, "procedural"))
	}
	for _, a := range wr.Affils {
		if a.OrgID == org && a.Ended == "" {
			add(a.ActorID, a.Role, a.Source)
		}
	}
	for _, of := range wr.Offices {
		var e WROffice
		effectiveLocked("government_office", of.ID, &e)
		if e.OrgID == org {
			add(e.HolderID, e.Title, "office")
		}
	}
	if len(o.NativeGroups) > 0 {
		for _, n := range personas() {
			if n.VNID == "" || n.Deceased {
				continue
			}
			if npcGang(n) == org {
				add(n.VNID, gangRoleOfModel(n.ModelName), "native_game")
			}
		}
	}
	return out
}

func orgMembers(org string, max int) []MemberView {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	return orgMembersLocked(org, max)
}

// ---------------------------------------------------------------- the look and the car

type pedProfile struct {
	name     string
	male     []string
	female   []string
	fallback string // an occupation word in the catalogue
}

// pedProfiles: occupation → the game's own models that fit (looked up in ViceNet's catalogue: a name not in it
// is never used). Suitability for the job, never anything about politics.
var pedProfiles = map[string]pedProfile{
	"executive": {"senior official / executive", []string{"a_m_m_aa_corporate_formal_mixed_high_00", "a_m_x_aa_wealthyoldmoney_mixed_mixed_high_00"}, []string{"a_f_m_aa_corporate_formal_mixed_high_00", "a_f_x_aa_wealthyoldmoney_mixed_mixed_high_00"}, "corporate"},
	"staff":     {"aide / office staff", []string{"s_m_x_aa_officeworkermid_00", "s_m_x_aa_officeworkercasual_00"}, []string{"s_f_x_aa_officeworkermid_00", "s_f_x_aa_officeworkercasual_00"}, "officeworker"},
	"security":  {"government security", []string{"s_m_x_aa_privatesecurityhighend_00"}, []string{"s_f_x_aa_privatesecurityhighend_00"}, "security"},
	"driver":    {"official driver", []string{"a_m_x_aa_rydemepremiumdriver_mixed_mixed_mid_00"}, []string{"a_f_x_aa_rydemepremiumdriver_mixed_mixed_mid_00"}, "driver"},
	"volunteer": {"campaign volunteer", []string{"s_m_x_aa_officeworkercasual_00"}, []string{"s_f_x_aa_officeworkercasual_00"}, "casual"},
	"investor":  {"property investor", []string{"a_m_x_aa_wealthyoldmoney_mixed_mixed_high_00", "a_m_m_aa_corporate_formal_mixed_high_00"}, []string{"a_f_x_aa_wealthyoldmoney_mixed_mixed_high_00", "a_f_m_aa_corporate_formal_mixed_high_00"}, "wealthy"},
}

// occupationProfile: which look an occupation gets.
func occupationProfile(occ string) string {
	o := strings.ToLower(occ)
	switch {
	case strings.Contains(o, "security") || strings.Contains(o, "protection"):
		return "security"
	case strings.Contains(o, "driver"):
		return "driver"
	case strings.Contains(o, "volunteer") || strings.Contains(o, "organizer"):
		return "volunteer"
	case strings.Contains(o, "assistant") || strings.Contains(o, "aide") || strings.Contains(o, "communications") || strings.Contains(o, "press") || strings.Contains(o, "auditor") || strings.Contains(o, "administrator") || strings.Contains(o, "attorney"):
		return "staff"
	case strings.Contains(o, "investor") || strings.Contains(o, "landlord") || strings.Contains(o, "donor") || strings.Contains(o, "developer"):
		return "investor"
	}
	return "executive"
}

// pedModelFor: the model for an actor: the gang's own models for a gang member, else the occupation's profile;
// only names in ViceNet's catalogue, seeded so it's always the same one.
func pedModelFor(seed, occupation string, male bool, gangModels []string, leader bool) string {
	known := map[string]bool{}
	for _, m := range pedModelNames() {
		known[m] = true
	}
	pick := func(l []string) string {
		var ok []string
		for _, m := range l {
			if known[strings.ToLower(m)] {
				ok = append(ok, strings.ToLower(m))
			}
		}
		if len(ok) == 0 {
			return ""
		}
		return ok[int(seeded(seed, "model")%uint32(len(ok)))]
	}
	if len(gangModels) > 0 {
		var mine, lead []string
		for _, m := range gangModels {
			f := strings.HasPrefix(m, "g_f_")
			if f == !male {
				mine = append(mine, m)
				if strings.Contains(m, "_ldr_") {
					lead = append(lead, m)
				}
			}
		}
		if leader && len(lead) > 0 {
			return pick(lead)
		}
		var plain []string
		for _, m := range mine {
			if !strings.Contains(m, "_ldr_") {
				plain = append(plain, m)
			}
		}
		if m := pick(plain); m != "" {
			return m
		}
		if m := pick(mine); m != "" {
			return m
		}
	}
	p := pedProfiles[occupationProfile(occupation)]
	if male {
		return pick(p.male)
	}
	return pick(p.female)
}

// vehicleFor: an official car from a vehicle profile: a model the game has, a profile colour, kept clean.
func vehicleFor(profile, seed string) *Car {
	worldEnsure()
	wrMu.Lock()
	var vp WRVehProfile
	ok := effectiveLocked("vehicle_profile", profile, &vp)
	wrMu.Unlock()
	if !ok || len(vp.Models) == 0 {
		return nil
	}
	loadRuntimeData()
	r := seeded(seed, "officialcar")
	for i := range vp.Models {
		m := vp.Models[(int(r)+i)%len(vp.Models)]
		mk := modelKeyOf(m)
		if len(rtVehicles) > 0 && !rtHas(mk) {
			continue // the game doesn't have it: never assumed
		}
		name := m
		if v, ok := rtVehicles[mk]; ok {
			name = strings.TrimSpace(enName(v.Make + " " + firstNonEmpty(v.Label, m)))
		}
		color := "black"
		if len(vp.Colors) > 0 {
			color = vp.Colors[int(r>>7)%len(vp.Colors)]
		}
		kind := "sedan"
		for _, t := range carTiers {
			for _, c := range t {
				if c.model == m {
					kind = c.kind
				}
			}
		}
		return &Car{Model: m, MK: mk, Name: name, Kind: kind, Color: color, Plate: plateFor(seed), Condition: firstNonEmpty(vp.Condition, "clean"),
			Why: "official car (" + firstNonEmpty(vp.Name, profile) + ")"}
	}
	return nil
}

// ---------------------------------------------------------------- resolving a lazy actor

// resolveActor: the full ViceNet character for a registry actor, made the first time it's needed (the player
// meets them, a job needs them). Same person every time after that. why: what needed them (logged).
func wrResolveActor(id, why string) (string, error) {
	worldEnsure()
	wrMu.Lock()
	a := wr.Actors[id]
	if a == nil {
		wrMu.Unlock()
		if n, ok := personaByID(strings.TrimPrefix(id, "vn:")); ok {
			return n.VNID, nil
		}
		return "", fmt.Errorf("no person %q in the world registry", id)
	}
	var e WRActor
	effectiveLocked("actor", id, &e)
	if e.ResolvedVN != "" {
		if n, ok := personaByID(e.ResolvedVN); ok && n.Key != "" {
			wrMu.Unlock()
			return e.ResolvedVN, nil
		}
	}
	if e.Status == "dead" {
		wrMu.Unlock()
		return "", fmt.Errorf("%s is dead", e.Name())
	}
	// their gang's models, if they're in one; their office's car
	var gangModels []string
	leader := false
	veh := ""
	for _, of := range wr.Offices {
		if of.HolderID == id {
			veh = of.VehicleProfile
		}
	}
	for _, o := range wr.Orgs {
		if len(o.NativeModels) > 0 {
			member := o.LeaderID == id
			for _, af := range wr.Affils {
				if af.ActorID == id && af.OrgID == o.ID && af.Ended == "" {
					member = true
				}
			}
			if member {
				gangModels, leader = o.NativeModels, o.LeaderID == id
				veh = firstNonEmpty(veh, o.VehicleProfile)
			}
		}
		if o.ID == e.OrgID && veh == "" {
			veh = o.VehicleProfile
		}
	}
	model := e.Model
	if model == "" {
		model = pedModelFor(chainSeed()+id, e.Occupation, e.Male, gangModels, leader)
	}
	wrMu.Unlock()
	if model == "" {
		return "", fmt.Errorf("no ped model in the catalogue fits %s (%s)", e.Name(), e.Occupation)
	}
	vn, err := newWorldPerson(e, model, why)
	if err != nil {
		return "", err
	}
	if veh != "" {
		if c := vehicleFor(veh, vn); c != nil {
			withNPC("vn:"+vn, func(n *NPC) { n.Car = c })
			go worldEvent("vehicle.official_profile_assigned", map[string]any{"actorId": id, "vnId": vn, "profileId": veh, "model": c.Model}, e.Name()+": "+c.Name+" ("+veh+")")
		}
	}
	wrMu.Lock()
	if x := wr.Actors[id]; x != nil {
		x.ResolvedVN, x.Model = vn, model
		x.Revision++
	}
	saveWorldLocked()
	wrMu.Unlock()
	docWrite("world", fmt.Sprintf("%s became a full character (%s, %s) for %s", e.Name(), vn, model, why))
	return vn, nil
}

// newWorldPerson: the persistent ViceNet person for a registry actor (like a mission's new person: a record, a
// name, a look; spawned only when a step or a visit brings them).
func newWorldPerson(a WRActor, model, why string) (string, error) {
	name := a.Name()
	chainMu.Lock()
	if chainState.Next < 1 {
		chainState.Next = 1
	}
	vn := fmt.Sprintf("vn-%04d", chainState.Next)
	chainState.Next++
	chainMu.Unlock()
	saveChainState()
	key := "vn:" + vn
	n := &NPC{Key: key, VNID: vn, Name: name, First: a.First, KeepFirst: true, Male: a.Male, Occupation: a.Occupation,
		ModelKey: modelKeyOf(model), ModelName: model, Persistent: true, PersistedAt: time.Now(),
		PersistReason: "from the world registry (" + a.ID + "): " + why, LastSeen: time.Now()}
	splitNameParts(n)
	n.First, n.KeepFirst = a.First, true
	n.Spoken = 2
	n.GameLabel = gameLabel(n)
	npcMu.Lock()
	npcs[key] = n
	npcMu.Unlock()
	addMemory(key, "You are "+a.Occupation+".")
	go saveNPCStore()
	return vn, nil
}

// ---------------------------------------------------------------- deaths and leadership

// worldOnDeath: someone died: their offices fall vacant, a leader's organization gets a successor from its own
// members (the most senior role, then the longest-standing), and the people in it learn it. Once.
func worldOnDeath(vn, how string) {
	worldEnsure()
	wrMu.Lock()
	ids := map[string]bool{}
	for _, x := range actorIDsForVNLocked(vn) {
		ids[x] = true
		if a := wr.Actors[x]; a != nil {
			a.Status = "dead"
		}
	}
	type change struct{ org, oldName, newID string }
	var changes []change
	var vacated []string
	for _, of := range wr.Offices {
		var e WROffice
		effectiveLocked("government_office", of.ID, &e)
		if ids[e.HolderID] {
			of.HolderID = ""
			for id, o := range wr.Overrides { // a mod's or your holder who died: the office is vacant for everyone
				if o.RecordType == "government_office" && o.RecordID == of.ID {
					if _, has := o.Fields["holderId"]; has {
						delete(o.Fields, "holderId")
						if len(o.Fields) == 0 {
							delete(wr.Overrides, id)
						}
					}
				}
			}
			bumpRevisionLocked("government_office", of.ID)
			vacated = append(vacated, of.ID)
		}
	}
	for _, af := range wr.Affils {
		if ids[af.ActorID] && af.Ended == "" {
			af.Ended = wrNow()
			go worldEvent("organization.member_died", map[string]any{"organizationId": af.OrgID, "actorId": af.ActorID}, "")
		}
	}
	for _, o := range wr.Orgs {
		if !ids[o.LeaderID] {
			continue
		}
		v, _ := actorViewLocked(o.LeaderID)
		next := successorLocked(o, ids)
		o.LeaderID, o.Vacant = next, next == ""
		if next != "" {
			o.LeaderSource = "succession"
			o.Roles[next] = "leader"
		}
		bumpRevisionLocked("organization", o.ID)
		changes = append(changes, change{o.ID, v.Name, next})
	}
	if len(vacated) > 0 || len(changes) > 0 {
		saveWorldLocked()
	}
	wrMu.Unlock()
	for _, id := range vacated {
		worldEvent("government.official_removed", map[string]any{"officeId": id, "actorId": vn, "reason": "died"}, "")
	}
	for _, c := range changes {
		wrMu.Lock()
		o := wr.Orgs[c.org]
		nv, _ := actorViewLocked(c.newID)
		name := ""
		if o != nil {
			name = o.Name
		}
		if c.newID == "" {
			wrHistLocked("leadership_vacant", c.org, c.oldName+" died ("+how+"): nobody leads "+name+" now")
		} else {
			wrHistLocked("leader_changed", c.org, c.oldName+" died ("+how+"): "+nv.Name+" leads "+name+" now")
		}
		members := orgMembersLocked(c.org, 30)
		saveWorldLocked()
		wrMu.Unlock()
		if c.newID == "" {
			worldEvent("organization.leadership_vacant", map[string]any{"organizationId": c.org, "previous": c.oldName}, name+": leadership vacant")
		} else {
			worldEvent("organization.leader_changed", map[string]any{"organizationId": c.org, "leaderId": c.newID, "previous": c.oldName}, nv.Name+" leads "+name+" now")
		}
		// the people in it know: a plain memory each (a meaningful change; no AI call)
		for _, m := range members {
			if m.VN == "" || m.VN == vn {
				continue
			}
			t := fmt.Sprintf("%s, who led %s, died (%s).", c.oldName, name, how)
			if c.newID != "" {
				if m.ID == c.newID || m.VN == nv.VN {
					t += " You lead it now."
				} else {
					t += " " + nv.Name + " leads it now."
				}
			}
			addMemory("vn:"+m.VN, t)
		}
	}
}

var roleRank = map[string]int{"leader": 9, "second-in-command": 8, "lieutenant": 7, "crew leader": 6, "senior member": 5, "advisor": 5, "enforcer": 4, "member": 3, "driver": 3, "associate": 2, "recruit": 1}

// successorLocked: the next leader from the organization's own living members, or "" (vacant: never a random
// new person).
func successorLocked(o *WROrg, dead map[string]bool) string {
	type c struct {
		id    string
		rank  int
		since string
	}
	var cs []c
	for _, a := range wr.Affils {
		if a.OrgID != o.ID || a.Ended != "" || dead[a.ActorID] {
			continue
		}
		if v, ok := actorViewLocked(a.ActorID); !ok || v.Dead {
			continue
		}
		cs = append(cs, c{a.ActorID, roleRank[strings.ToLower(a.Role)], a.Since})
	}
	if len(o.NativeGroups) > 0 {
		for _, n := range personas() {
			if n.VNID == "" || n.Deceased || dead[n.VNID] || npcGang(n) != o.ID {
				continue
			}
			cs = append(cs, c{n.VNID, roleRank[gangRoleOfModel(n.ModelName)], n.PersistedAt.Format(time.RFC3339)})
		}
	}
	if len(cs) == 0 {
		return ""
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].rank != cs[j].rank {
			return cs[i].rank > cs[j].rank
		}
		return cs[i].since < cs[j].since
	})
	return cs[0].id
}

// setOrgLeader: the player or a mod names a leader (a member or not); by "" is the core record.
func setOrgLeader(org, leader, by string) error {
	worldEnsure()
	wrMu.Lock()
	o := wr.Orgs[org]
	if o == nil {
		wrMu.Unlock()
		return fmt.Errorf("no organization %q", org)
	}
	if leader != "" && !actorExistsLocked(leader) {
		wrMu.Unlock()
		return fmt.Errorf("no person %q", leader)
	}
	var cur WROrg
	effectiveLocked("organization", org, &cur)
	old := cur.LeaderID
	name := o.Name
	wrMu.Unlock()
	src := firstNonEmpty(by, "core")
	if by == "dashboard" {
		src = "player"
	} else if by != "" {
		src = "mod:" + by
	}
	if _, err := wrSetOverride(firstNonEmpty(by, "dashboard"), "organization", org, map[string]any{"leaderId": leader, "leaderSource": src, "leadershipVacant": leader == ""}, 100, true); err != nil {
		return err
	}
	if old != leader {
		nv, _ := actorView(leader)
		worldEvent("organization.leader_changed", map[string]any{"organizationId": org, "leaderId": leader, "previous": old, "by": by}, nv.Name+" leads "+name)
		if o.Type == "political_party" {
			worldEvent("politics.party_leader_changed", map[string]any{"partyId": org, "leaderId": leader}, "")
		}
	}
	return nil
}

// ---------------------------------------------------------------- property owners, lazily

var ownerKinds = []struct{ ownerType, occupation, wealth string }{
	{"individual", "Property Owner", "upper"}, {"individual", "Property Investor", "wealthy"}, {"family", "Property Owner", "upper"},
	{"corporation", "", "institutional"}, {"business", "", "middle"},
}

// propertyAt: the registry's property at a place (made the first time someone asks, with a deterministic owner).
//
// (2.2.58) Matching, in order: the same place name at a compatible location (within 80 m); then, with no name
// given, the nearest property within `near` whose height fits. A different named building nearby is never taken
// for this one: two neighbouring buildings were one record because both were within the radius. Ties: the lower
// ID.
func propertyAt(x, y float64, name string, near float64) (WRProperty, bool) {
	return propertyAtZ(x, y, 0, name, near)
}

func propertyAtZ(x, y, z float64, name string, near float64) (WRProperty, bool) {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	if p := matchPropertyLocked(x, y, z, name, near); p != nil {
		var e WRProperty
		effectiveLocked("property", p.ID, &e)
		return e, true
	}
	if name == "" {
		return WRProperty{}, false
	}
	p := newPropertyLocked(name, x, y)
	if z != 0 {
		p.Z = z
	}
	var e WRProperty
	effectiveLocked("property", p.ID, &e)
	return e, true
}

// propertyByID: one property as it is now (overrides applied).
func propertyByID(id string) (WRProperty, bool) {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	var e WRProperty
	ok := effectiveLocked("property", id, &e)
	return e, ok
}

// matchPropertyLocked: the registered property this is (see propertyAt), or nil.
func matchPropertyLocked(x, y, z float64, name string, near float64) *WRProperty {
	ids := make([]string, 0, len(wr.Props))
	for id := range wr.Props {
		ids = append(ids, id)
	}
	sort.Strings(ids) // deterministic: the lower ID wins a tie
	heightOK := func(p *WRProperty) bool { return z == 0 || p.Z == 0 || math.Abs(p.Z-z) <= 8 }
	if name != "" {
		var best *WRProperty
		bd := 80.0
		for _, id := range ids {
			p := wr.Props[id]
			if !strings.EqualFold(p.Place, name) && !strings.EqualFold(p.Name, name) {
				continue
			}
			if p.X == 0 && p.Y == 0 {
				continue
			}
			if d := wrDist(p.X, p.Y, x, y); d < bd && heightOK(p) {
				best, bd = p, d
			}
		}
		return best // a named place: only a record of that name (nothing else nearby is it)
	}
	var best *WRProperty
	bd := near
	for _, id := range ids {
		p := wr.Props[id]
		if p.X == 0 && p.Y == 0 || !heightOK(p) {
			continue
		}
		if d := wrDist(p.X, p.Y, x, y); d < bd {
			best, bd = p, d
		}
	}
	return best
}

// newPropertyLocked: a property for a place nobody registered: an owner from its kind and district (an investor
// who owns several in the district gets them all: a portfolio), never a government by guesswork.
func newPropertyLocked(name string, x, y float64) *WRProperty {
	id := wrNewIDLocked("prop")
	district := districtAt(x, y)
	typ := propertyTypeOf(name)
	p := &WRProperty{ID: id, Name: name, Type: typ, Access: "public", X: x, Y: y, District: district, Place: name,
		Source: "procedural", Persistent: true, CreatedAt: wrNow(), OwnershipSource: "procedural"}
	if typ == "residence" {
		p.Access = "private_residence"
	}
	proceduralOwnerLocked(p)
	wr.Props[id] = p
	saveWorldLocked()
	go worldEvent("property.registered", map[string]any{"propertyId": id, "name": name, "ownerType": p.OwnerType, "source": "procedural"}, "")
	return p
}

// proceduralOwnerLocked (2.2.58, from newPropertyLocked): the deterministic owner of a property by its name and
// spot (the same each time for the same save).
func proceduralOwnerLocked(p *WRProperty) {
	seed := chainSeed() + strings.ToLower(p.Place) + fmt.Sprintf("%d,%d", int(p.X/40), int(p.Y/40))
	k := ownerKinds[int(seeded(seed, "ownerkind")%uint32(len(ownerKinds)))]
	p.OwnerType = k.ownerType
	switch k.ownerType {
	case "corporation", "business":
		p.OwnerID = corporationForLocked(p.District, seed, k.ownerType)
	default:
		// a portfolio: one in three properties of a district go to that district's investor
		if seeded(seed, "portfolio")%3 == 0 {
			p.OwnerID = districtInvestorLocked(p.District)
			p.OwnerType = "individual"
		} else {
			a := newLazyActorLocked("owner:"+seed, k.occupation, "", "", k.wealth)
			p.OwnerID = a.ID
		}
	}
}

func propertyTypeOf(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "apartment") || strings.Contains(n, "condo") || strings.Contains(n, "residence") || strings.Contains(n, "house") || strings.Contains(n, "home"):
		return "residence"
	case strings.Contains(n, "warehouse") || strings.Contains(n, "depósito") || strings.Contains(n, "storage"):
		return "warehouse"
	case strings.Contains(n, "garage") || strings.Contains(n, "auto") || strings.Contains(n, "motor"):
		return "garage"
	case strings.Contains(n, "club") || strings.Contains(n, "bar") || strings.Contains(n, "lounge"):
		return "nightlife"
	case strings.Contains(n, "hotel") || strings.Contains(n, "motel") || strings.Contains(n, "inn"):
		return "hotel"
	case strings.Contains(n, "lot") || strings.Contains(n, "land"):
		return "vacant_land"
	}
	return "commercial"
}

// districtInvestorLocked: the district's one big private owner (made once).
func districtInvestorLocked(district string) string {
	for _, a := range wr.Actors {
		if a.Occupation == "Property Investor" && a.OrgID == "district:"+district {
			return a.ID
		}
	}
	a := newLazyActorLocked("investor:"+district, "Property Investor", "", "", "wealthy")
	a.OrgID = "district:" + district
	return a.ID
}

var corpWords = [][2]string{{"Holdings", "corporation"}, {"Properties", "corporation"}, {"Realty Group", "corporation"}, {"Development Co.", "corporation"}, {"Investments", "corporation"}}

// corporationForLocked: a company that owns property in the district (a few per district, made once each).
func corporationForLocked(district, seed, kind string) string {
	n := int(seeded(seed, "corp") % 3)
	id := fmt.Sprintf("corp_%s_%d", slug(district), n)
	if wr.Orgs[id] == nil {
		r := seeded(chainSeed()+id, "corpname")
		_, last := lazyName(id, r%2 == 0)
		w := corpWords[int(r>>3)%len(corpWords)]
		typ := "corporation"
		if kind == "business" {
			typ = "private_organization"
		}
		wr.Orgs[id] = &WROrg{ID: id, Name: last + " " + w[0], Type: typ, Jurisdiction: district, WealthTier: "wealthy", Source: "procedural",
			Roles: map[string]string{}, LeaderSource: "procedural"}
		dir := newLazyActorLocked("director:"+id, "Corporate Director", id, "", "wealthy")
		wr.Orgs[id].LeaderID = dir.ID
		wr.Orgs[id].Roles[dir.ID] = "director"
		go worldEvent("organization.created", map[string]any{"organizationId": id, "type": typ, "source": "procedural"}, "")
	}
	return id
}
