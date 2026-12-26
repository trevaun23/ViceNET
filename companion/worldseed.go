package main

// (2.2.56) The World Registry's starting records: fictional institutions for Leonida (federal, state, Vice City),
// the two parties, the offices and their (static, fictional) holders, official vehicle profiles, government
// buildings from the game's own places, the game's own gangs (its relationship groups and gang ped models), the
// player's crew and the player's own businesses. Deterministic: the same save chain always gets the same
// people. Seeding only ever adds what's missing: nothing the player or a mod changed is touched.

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const worldSeedVersion = 1

type orgSeed struct{ id, name, typ, parent, juris, wealth, desc string }

var worldOrgSeeds = []orgSeed{
	// federal
	{"gov_us_federal", "United States Federal Government", "government", "", "United States", "institutional", ""},
	{"gov_us_senate", "United States Senate", "government_department", "gov_us_federal", "United States", "institutional", ""},
	{"gov_us_house", "United States House of Representatives", "government_department", "gov_us_federal", "United States", "institutional", ""},
	{"gov_us_federal_le", "Federal law enforcement", "government_department", "gov_us_federal", "United States", "institutional", "the federal agencies (as a group: ViceNet keeps no agency names the game doesn't give)"},
	// state
	{"gov_leonida", "Government of Leonida", "government", "", "Leonida", "institutional", ""},
	{"office_gov_leonida", "Office of the Governor", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"office_ltgov_leonida", "Office of the Lieutenant Governor", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"leg_leonida_senate", "Leonida State Senate", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"leg_leonida_house", "Leonida House of Representatives", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_transportation", "Leonida Department of Transportation", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_justice", "Leonida Department of Justice", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_public_safety", "Leonida Department of Public Safety", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_education", "Leonida Department of Education", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_health", "Leonida Department of Health", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_revenue", "Leonida Department of Revenue", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_housing", "Leonida Department of Housing", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	{"dept_environment", "Leonida Department of Environmental Protection", "government_department", "gov_leonida", "Leonida", "institutional", ""},
	// Vice City
	{"gov_vice_city", "Vice City Municipal Government", "government", "gov_leonida", "Vice City", "institutional", ""},
	{"office_mayor_vc", "Office of the Mayor of Vice City", "government_department", "gov_vice_city", "Vice City", "institutional", ""},
	{"council_vc", "Vice City Council", "government_department", "gov_vice_city", "Vice City", "institutional", ""},
	{"dept_vc_police", "Vice City Police Department (VCPD)", "government_department", "gov_vice_city", "Vice City", "institutional", "the city's police (the game's VCPD)"},
	{"dept_vc_planning", "Vice City Planning Department", "government_department", "gov_vice_city", "Vice City", "institutional", ""},
	{"dept_vc_housing", "Vice City Housing Authority", "government_department", "gov_vice_city", "Vice City", "institutional", ""},
	{"dept_vc_fire", "City of Vice Fire Rescue", "government_department", "gov_vice_city", "Vice City", "institutional", ""},
	// parties (fictional politicians; no party is portrayed as anything: the people are who they are)
	{"party_republican_leonida", "Republican Party", "political_party", "", "Leonida", "institutional", ""},
	{"party_democratic_leonida", "Democratic Party", "political_party", "", "Leonida", "institutional", ""},
	// the player's crew: a persistent organization; members only when assigned
	{"crew_player", "", "player_crew", "", "", "", "the player's own crew: members only when the player assigns them"},
}

type officeSeed struct {
	id, title, org, juris, seat, occupation, kind, veh, sec string
	party, public                                           bool
}

var worldOfficeSeeds = []officeSeed{
	{"office_us_senator_leonida_1", "United States Senator for Leonida (seat 1)", "gov_us_senate", "Leonida", "Leonida seat 1", "United States Senator", "elected", "government_executive", "standard", true, true},
	{"office_us_senator_leonida_2", "United States Senator for Leonida (seat 2)", "gov_us_senate", "Leonida", "Leonida seat 2", "United States Senator", "elected", "government_executive", "standard", true, true},
	{"office_us_rep_leonida_1", "United States Representative, Leonida District 1 (Vice City)", "gov_us_house", "Leonida", "District 1", "United States Representative", "elected", "government_standard", "", true, true},
	{"office_us_rep_leonida_2", "United States Representative, Leonida District 2", "gov_us_house", "Leonida", "District 2", "United States Representative", "elected", "government_standard", "", true, false},
	{"office_leonida_governor", "Governor of Leonida", "office_gov_leonida", "Leonida", "", "Governor", "elected", "government_executive", "executive", true, true},
	{"office_leonida_lt_governor", "Lieutenant Governor of Leonida", "office_ltgov_leonida", "Leonida", "", "Lieutenant Governor", "elected", "government_executive", "standard", true, true},
	{"office_state_senator_vc_1", "State Senator, Vice City (District 1)", "leg_leonida_senate", "Vice City", "Senate District 1", "State Senator", "elected", "government_standard", "", true, false},
	{"office_state_senator_vc_2", "State Senator, Vice City (District 2)", "leg_leonida_senate", "Vice City", "Senate District 2", "State Senator", "elected", "government_standard", "", true, false},
	{"office_state_rep_vc_1", "State Representative, Vice City (District 1)", "leg_leonida_house", "Vice City", "House District 1", "State Representative", "elected", "government_standard", "", true, false},
	{"office_state_rep_vc_2", "State Representative, Vice City (District 2)", "leg_leonida_house", "Vice City", "House District 2", "State Representative", "elected", "government_standard", "", true, false},
	{"office_vc_mayor", "Mayor of Vice City", "office_mayor_vc", "Vice City", "", "Mayor", "elected", "municipal_official", "standard", true, true},
	{"office_vc_deputy_mayor", "Deputy Mayor of Vice City", "office_mayor_vc", "Vice City", "", "Deputy Mayor", "administration", "municipal_official", "", false, false},
	{"office_vc_council_1", "Vice City Council Member (District 1)", "council_vc", "Vice City", "District 1", "City Council Member", "elected", "municipal_official", "", true, false},
	{"office_vc_council_2", "Vice City Council Member (District 2)", "council_vc", "Vice City", "District 2", "City Council Member", "elected", "municipal_official", "", true, false},
	{"office_vc_council_3", "Vice City Council Member (District 3)", "council_vc", "Vice City", "District 3", "City Council Member", "elected", "municipal_official", "", true, false},
	{"office_vicedale_commissioner", "Vice-Dale County Commissioner", "gov_leonida", "Vice-Dale County", "", "County Commissioner", "elected", "government_standard", "", true, false},
	// party leadership
	{"office_party_rep_chair", "Republican Party of Leonida State Chair", "party_republican_leonida", "Leonida", "", "State Party Chair", "party", "political_campaign", "", true, true},
	{"office_party_dem_chair", "Democratic Party of Leonida State Chair", "party_democratic_leonida", "Leonida", "", "State Party Chair", "party", "political_campaign", "", true, true},
	// department directors (administration: not partisan by default)
	{"office_dir_transportation", "Director, Department of Transportation", "dept_transportation", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_justice", "Director, Department of Justice", "dept_justice", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_public_safety", "Director, Department of Public Safety", "dept_public_safety", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_education", "Director, Department of Education", "dept_education", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_health", "Director, Department of Health", "dept_health", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_revenue", "Director, Department of Revenue", "dept_revenue", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_housing", "Director, Department of Housing", "dept_housing", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_dir_environment", "Director, Department of Environmental Protection", "dept_environment", "Leonida", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_vc_planning_dir", "Director, Vice City Planning Department", "dept_vc_planning", "Vice City", "", "Municipal Administrator", "administration", "government_standard", "", false, false},
	{"office_vc_housing_dir", "Director, Vice City Housing Authority", "dept_vc_housing", "Vice City", "", "Government Department Director", "administration", "government_standard", "", false, false},
	{"office_vc_chief_of_staff", "Chief of Staff to the Mayor", "office_mayor_vc", "Vice City", "", "Chief of Staff", "administration", "government_standard", "", false, false},
	{"office_gov_chief_of_staff", "Chief of Staff to the Governor", "office_gov_leonida", "Leonida", "", "Chief of Staff", "administration", "government_standard", "", false, false},
}

var worldVehSeeds = []WRVehProfile{
	{ID: "government_executive", Name: "Government executive", Models: []string{"cavalcade3", "granger3600lx", "schafter3", "xls", "baller2"}, Colors: []string{"black", "black", "dark gray", "navy"}, Condition: "spotless", Driver: true, Security: 2},
	{ID: "government_standard", Name: "Government standard", Models: []string{"stanierg2", "granger", "schafters", "aleutian"}, Colors: []string{"black", "gray", "white", "silver"}, Condition: "clean"},
	{ID: "government_security", Name: "Government security", Models: []string{"cavalcade3", "granger3600lx", "granger"}, Colors: []string{"black", "black", "dark gray"}, Condition: "spotless", Security: 3},
	{ID: "municipal_official", Name: "Municipal official", Models: []string{"schafters", "stanierg2", "granger", "cavalcade3"}, Colors: []string{"black", "dark blue", "gray", "silver"}, Condition: "clean", Driver: false},
	{ID: "political_campaign", Name: "Political campaign", Models: []string{"stanierg2", "allander", "granger", "akane", "schafters"}, Colors: []string{"black", "white", "silver", "dark blue"}, Condition: "clean"},
	{ID: "government_transport", Name: "Government transport", Models: []string{"vivanite", "minivan", "granger"}, Colors: []string{"white", "black", "silver"}, Condition: "clean"},
}

// worldSeedLocked guard
func seedWorld() {
	wrMu.Lock()
	defer wrMu.Unlock()
	if wr.Seeded >= worldSeedVersion && len(wr.Orgs) > 0 {
		// the places can come later (or a newer place list): government buildings and the game's gangs are added
		// whenever they're missing; nothing that's there is touched
		n := len(wr.Props) + len(wr.Orgs)
		seedGovPropertiesLocked()
		seedNativeGangsLocked()
		if repairPartyOfficesLocked() > 0 || len(wr.Props)+len(wr.Orgs) != n {
			saveWorldLocked()
		}
		return
	}
	for _, s := range worldOrgSeeds {
		if wr.Orgs[s.id] != nil {
			continue
		}
		name := s.name
		if s.id == "crew_player" {
			name = firstNonEmpty(playerName(), "The player") + "'s crew"
		}
		wr.Orgs[s.id] = &WROrg{ID: s.id, Name: name, Type: s.typ, ParentID: s.parent, Jurisdiction: s.juris, WealthTier: s.wealth,
			Source: "core", Roles: map[string]string{}, Publicly: s.typ != "player_crew", Description: s.desc, LeaderSource: "core"}
		if s.id == "crew_player" {
			wr.Orgs[s.id].LeaderID, wr.Orgs[s.id].LeaderSource = "player", "player"
		}
	}
	for _, v := range worldVehSeeds {
		if wr.VehProfiles[v.ID] == nil {
			c := v
			c.Source = "core"
			wr.VehProfiles[v.ID] = &c
		}
	}
	for _, s := range worldOfficeSeeds {
		if wr.Offices[s.id] != nil {
			continue
		}
		wr.Offices[s.id] = &WROffice{ID: s.id, Title: s.title, OrgID: s.org, Jurisdiction: s.juris, Seat: s.seat, Occupation: s.occupation,
			Kind: s.kind, VehicleProfile: s.veh, SecurityProfile: s.sec, Unique: true, Party: s.party, Public: s.public}
	}
	// the holders: static, fictional, one office each
	ids := make([]string, 0, len(wr.Offices))
	for id := range wr.Offices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		o := wr.Offices[id]
		if o.HolderID != "" {
			continue
		}
		a := newLazyActorLocked("office:"+id, o.Occupation, o.OrgID, id, officeWealth(o))
		o.HolderID = a.ID
		if o.Party {
			p := partyFor("office:" + id)
			if org := wr.Orgs[o.OrgID]; org != nil && org.Type == "political_party" {
				p = o.OrgID // (2.2.58) a party's own chair belongs to that party
			}
			if p != "" {
				wr.Affils["aff_"+a.ID+"_party"] = &WRAffiliation{ID: "aff_" + a.ID + "_party", ActorID: a.ID, OrgID: p, Kind: "party", Role: "member", Since: wrNow(), Source: "procedural"}
			}
		}
		wr.Affils["aff_"+a.ID+"_emp"] = &WRAffiliation{ID: "aff_" + a.ID + "_emp", ActorID: a.ID, OrgID: o.OrgID, Kind: "employer", Role: o.Title, Since: wrNow(), Source: "procedural"}
		if org := wr.Orgs[o.OrgID]; org != nil && org.Type == "political_party" && strings.Contains(o.Title, "Chair") {
			org.LeaderID, org.LeaderSource = a.ID, "procedural"
			org.Roles[a.ID] = "state chair"
		}
	}
	// organization leaders from their head office
	for oid, lead := range map[string]string{"office_gov_leonida": "office_leonida_governor", "gov_leonida": "office_leonida_governor",
		"office_ltgov_leonida": "office_leonida_lt_governor", "gov_vice_city": "office_vc_mayor", "office_mayor_vc": "office_vc_mayor",
		"dept_transportation": "office_dir_transportation", "dept_justice": "office_dir_justice", "dept_public_safety": "office_dir_public_safety",
		"dept_education": "office_dir_education", "dept_health": "office_dir_health", "dept_revenue": "office_dir_revenue",
		"dept_housing": "office_dir_housing", "dept_environment": "office_dir_environment", "dept_vc_planning": "office_vc_planning_dir",
		"dept_vc_housing": "office_vc_housing_dir"} {
		if org, of := wr.Orgs[oid], wr.Offices[lead]; org != nil && of != nil && org.LeaderID == "" {
			org.LeaderID, org.LeaderSource = of.HolderID, "procedural"
		}
	}
	seedGovPropertiesLocked()
	seedNativeGangsLocked()
	repairPartyOfficesLocked()
	wr.Seeded = worldSeedVersion
	saveWorldLocked()
}

// repairPartyOfficesLocked (2.2.58): a party's own offices (its chair) are held by members of that party. 2.2.56
// gave each chair a party by the random split, so the Republican chair could be a Democrat. Only procedural
// memberships are put right; one the player or a mod set (its source, or an override on it) is left as it is.
// Returns how many were repaired.
func repairPartyOfficesLocked() int {
	ids := make([]string, 0, len(wr.Offices))
	for id := range wr.Offices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	fixed := 0
	for _, id := range ids {
		o := wr.Offices[id]
		org := wr.Orgs[o.OrgID]
		if org == nil || org.Type != "political_party" || o.HolderID == "" {
			continue
		}
		var party []*WRAffiliation
		for _, a := range wr.Affils {
			if a.ActorID == o.HolderID && a.Kind == "party" && a.Ended == "" {
				party = append(party, a)
			}
		}
		sort.Slice(party, func(i, j int) bool { return party[i].ID < party[j].ID })
		good, userSet := false, false
		for _, a := range party {
			if a.OrgID == o.OrgID {
				good = true
			}
			if a.Source != "procedural" || len(overridesForLocked("affiliation", a.ID)) > 0 {
				userSet = true
			}
		}
		if good || userSet {
			continue
		}
		if len(party) > 0 {
			party[0].OrgID = o.OrgID
			for _, a := range party[1:] {
				a.Ended = wrNow()
			}
		} else {
			aid := "aff_" + o.HolderID + "_party"
			wr.Affils[aid] = &WRAffiliation{ID: aid, ActorID: o.HolderID, OrgID: o.OrgID, Kind: "party", Role: "member", Since: wrNow(), Source: "procedural"}
		}
		fixed++
	}
	if fixed > 0 {
		wrCache = map[string]any{}
	}
	return fixed
}

func officeWealth(o *WROffice) string {
	switch o.Occupation {
	case "Governor", "United States Senator", "Mayor", "State Party Chair":
		return "wealthy"
	case "United States Representative", "Lieutenant Governor", "State Senator":
		return "upper"
	}
	return "middle"
}

// partyFor: the party of a partisan office holder, by the configurable split (Settings: world_party_split, the
// share for the Republican Party, and world_independent_share). Seeded by the office: never by who they are or
// how they look.
func partyFor(seed string) string {
	c := C()
	rep := c.WorldPartySplit
	if rep <= 0 || rep >= 100 {
		rep = 50
	}
	ind := c.WorldIndependentShare
	if ind < 0 || ind > 50 {
		ind = 8
	}
	r := int(seeded(chainSeed()+seed, "party") % 100)
	switch {
	case r < ind:
		return "" // independent
	case r < ind+(100-ind)*rep/100:
		return "party_republican_leonida"
	}
	return "party_democratic_leonida"
}

// chainSeed: what makes one save chain's people differ from another's.
func chainSeed() string { return strings.ToLower(currentChainName()) }

// newLazyActorLocked: a lightweight person (deterministic name from the seed).
func newLazyActorLocked(seed, occupation, org, office, wealth string) *WRActor {
	male := seeded(chainSeed()+seed, "sex")%2 == 0
	first, last := lazyName(seed, male)
	id := wrNewIDLocked("wa")
	a := &WRActor{ID: id, First: first, Last: last, Male: male, Occupation: occupation, OrgID: org, OfficeID: office, WealthTier: wealth, Status: "active", Source: "procedural"}
	wr.Actors[id] = a
	return a
}

// lazyName: a first and last name nobody in ViceNet has yet (seeded).
func lazyName(seed string, male bool) (string, string) {
	bgs := []string{"white", "latino", "black", "caribbean", "asian"}
	taken := map[string]bool{}
	for _, a := range wr.Actors {
		taken[strings.ToLower(a.Name())] = true
	}
	for k := range takenNames() {
		taken[k] = true
	}
	for i := 0; i < 40; i++ {
		r := seeded(chainSeed()+seed, fmt.Sprintf("name%d", i))
		bg := bgs[int(r)%len(bgs)]
		fl := firstNames[bg]
		var list []string
		if male {
			list = fl[0]
		} else {
			list = fl[1]
		}
		ln := lastNamesBy[bg]
		if len(list) == 0 || len(ln) == 0 {
			continue
		}
		f, l := list[int(r>>5)%len(list)], ln[int(r>>13)%len(ln)]
		if !taken[strings.ToLower(f+" "+l)] {
			return f, l
		}
	}
	return "Alex", fmt.Sprintf("Morgan%d", seeded(seed, "n")%100)
}

// ---------------------------------------------------------------- government buildings from the game's places

type govRule struct {
	re                                *regexp.Regexp
	typ, owner, managed, resp, access string
	vcOnly                            bool
}

var govRules = []govRule{
	{regexp.MustCompile(`(?i)united states courthouse|federal courthouse`), "courthouse", "gov_us_federal", "gov_us_federal", "", "public", false},
	{regexp.MustCompile(`(?i)national coast guard|air force|air station|radar base|presidential bunker`), "federal_facility", "gov_us_federal", "gov_us_federal", "", "authorized_only", false},
	{regexp.MustCompile(`(?i)u\.?s\.? national mail service`), "post_office", "gov_us_federal", "gov_us_federal", "", "public", false},
	{regexp.MustCompile(`(?i)leonida state prison`), "prison", "gov_leonida", "dept_justice", "office_dir_justice", "authorized_only", false},
	{regexp.MustCompile(`(?i)state park`), "public_park", "gov_leonida", "dept_environment", "office_dir_environment", "public", false},
	{regexp.MustCompile(`(?i)national park`), "public_park", "gov_us_federal", "gov_us_federal", "", "public", false},
	{regexp.MustCompile(`(?i)^vice city hall$`), "government_office", "gov_vice_city", "office_mayor_vc", "office_vc_mayor", "public", true},
	{regexp.MustCompile(`(?i)city hall`), "government_office", "@town", "@town", "", "public", false},
	{regexp.MustCompile(`(?i)sheriff`), "police_station", "@county", "@county", "", "restricted", false},
	{regexp.MustCompile(`(?i)police`), "police_station", "@city", "@police", "", "restricted", false},
	{regexp.MustCompile(`(?i)fire (rescue|station|dept|district)|fire rescue|volunteer fire`), "fire_station", "@city", "@fire", "", "restricted", false},
	{regexp.MustCompile(`(?i)public library`), "public_library", "@city", "@city", "", "public", false},
	{regexp.MustCompile(`(?i)community (center|centre|hall)`), "community_center", "@city", "@city", "", "public", false},
}

var vcRegions = map[string]bool{"vice city": true}

func slug(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// localGovLocked: a town's or county's government (procedural: the game names the town, not its government).
func localGovLocked(kind, name string) string {
	if name == "" {
		return "gov_leonida"
	}
	id := "gov_" + kind + "_" + slug(name)
	if wr.Orgs[id] == nil {
		label := map[string]string{"town": "Town of " + name, "city": "City of " + name, "county": name + " Government"}[kind]
		if kind == "county" && !strings.Contains(strings.ToLower(name), "county") {
			label = name + " County Government"
		}
		wr.Orgs[id] = &WROrg{ID: id, Name: label, Type: "government", ParentID: "gov_leonida", Jurisdiction: name, WealthTier: "institutional",
			Source: "procedural", Roles: map[string]string{}, Publicly: true, LeaderSource: "procedural"}
	}
	return id
}

var countyRe = regexp.MustCompile(`(?i)([A-Z][A-Za-z\-]+) County`)

func seedGovPropertiesLocked() {
	seen := map[string]bool{}
	for _, p := range wr.Props {
		if p.Place != "" {
			seen[strings.ToLower(p.Place)+fmt.Sprintf("@%d,%d", int(p.X/50), int(p.Y/50))] = true
		}
	}
	for _, pl := range places {
		if pl.Name == "" || (pl.Category != "Emergency & Government" && !strings.Contains(pl.Name, "Park")) {
			continue
		}
		var rule *govRule
		for i := range govRules {
			if govRules[i].re.MatchString(pl.Name) {
				rule = &govRules[i]
				break
			}
		}
		if rule == nil {
			continue // a place that isn't clearly government: no owner is assigned
		}
		vc := vcRegions[strings.ToLower(pl.Region)]
		town := func() string {
			if strings.EqualFold(pl.Region, "Vice Beach") { // its own city, with its own city hall and police
				return localGovLocked("city", "Vice Beach")
			}
			return localGovLocked("town", pl.District)
		}
		if rule.vcOnly && !vc {
			continue
		}
		k := strings.ToLower(pl.Name) + fmt.Sprintf("@%d,%d", int(pl.X/50), int(pl.Y/50))
		if seen[k] {
			continue
		}
		seen[k] = true
		owner, managed := rule.owner, rule.managed
		resolve := func(s string) string {
			switch s {
			case "@city", "@town":
				if vc {
					return "gov_vice_city"
				}
				return town()
			case "@police":
				if vc {
					return "dept_vc_police"
				}
				return town()
			case "@fire":
				if vc {
					return "dept_vc_fire"
				}
				return town()
			case "@county":
				c := pl.District
				if m := countyRe.FindStringSubmatch(pl.Name); m != nil {
					c = m[1] + " County"
				}
				return localGovLocked("county", c)
			}
			return s
		}
		owner, managed = resolve(owner), resolve(managed)
		ownerType := "government"
		if o := wr.Orgs[owner]; o != nil && o.Type == "government_department" {
			ownerType = "government_department"
		}
		id := wrNewIDLocked("prop")
		resp := ""
		if rule.resp != "" {
			if of := wr.Offices[rule.resp]; of != nil {
				resp = of.HolderID
			}
		}
		wr.Props[id] = &WRProperty{ID: id, Name: pl.Name, Type: rule.typ, OwnerType: ownerType, OwnerID: owner, ManagedBy: managed, ResponsibleID: resp,
			Access: rule.access, X: pl.X, Y: pl.Y, Z: pl.Z, District: firstNonEmpty(pl.District, pl.Area), Place: pl.Name, Source: "core",
			Persistent: true, PublicKnownOwner: true, OwnerConfirmed: true, CreatedAt: wrNow()}
		if rule.resp == "office_vc_mayor" {
			for _, oid := range []string{"office_vc_mayor", "office_vc_deputy_mayor", "office_vc_council_1", "office_vc_council_2", "office_vc_council_3", "office_vc_chief_of_staff"} {
				if of := wr.Offices[oid]; of != nil && of.PropertyID == "" {
					of.PropertyID = id
				}
			}
		}
	}
}

// ---------------------------------------------------------------- the game's own gangs

type nativeGang struct{ group, name, typ, token string }

// nativeGangs: the gangs the game itself defines (its REL_GANG_* relationship groups), with the token their gang
// ped models carry (g_m_m_<token>_...), where the model list has one. Nothing here is invented: the names are
// the groups' own; a gang without models gets none.
var nativeGangs = []nativeGang{
	{"REL_GANG_KOLT_AND_ASSOCIATES", "Kolt & Associates", "criminal_organization", "koltandassoc"},
	{"REL_GANG_FAP", "FAP", "street_gang", "fap"},
	{"REL_GANG_KINGFISHERS", "the Kingfishers", "street_gang", "kingfishers"},
	{"REL_GANG_M7", "M7", "street_gang", "m7mara"},
	{"REL_GANG_CASHCITY", "Cash City", "street_gang", "cashcity"},
	{"REL_GANG_LA_POLILLA_NEGRA", "La Polilla Negra", "street_gang", "polillanegra"},
	{"REL_GANG_GUARDIA", "Guardia", "criminal_organization", "guardia"},
	{"REL_GANG_GRAVELLIS", "the Gravellis", "organized_crime_family", ""},
	{"REL_GANG_RUSSIANMAFIA", "the Russian mafia", "organized_crime_family", ""},
	{"REL_GANG_PTT", "PTT", "street_gang", ""},
	{"REL_GANG_FINAL_CHAPTER", "Final Chapter", "street_gang", "finalchapter"},
	{"REL_GANG_3AM_CLUB", "3AM Club", "street_gang", ""},
	{"REL_GANG_SAN_4_SAN", "San 4 San", "street_gang", "san4san"},
}

func gangOrgID(group string) string { return "gang_" + slug(strings.TrimPrefix(group, "REL_GANG_")) }

func seedNativeGangsLocked() {
	models := pedModelNames()
	for _, g := range nativeGangs {
		id := gangOrgID(g.group)
		if wr.Orgs[id] != nil {
			continue
		}
		var ms []string
		if g.token != "" {
			for _, m := range models {
				if strings.HasPrefix(m, "g_") && strings.Contains(m, "_"+g.token+"_") {
					ms = append(ms, m)
				}
			}
		}
		wr.Orgs[id] = &WROrg{ID: id, Name: g.name, Type: g.typ, Source: "native_game", NativeGroups: []string{g.group}, NativeModels: ms,
			Roles: map[string]string{}, Publicly: true, LeaderSource: "", Description: "one of the game's own gangs (its relationship group " + g.group + ")"}
		wrHistLocked("native_detected", id, g.name+" registered from the game's relationship group "+g.group)
		go worldEvent("organization.native_detected", map[string]any{"organizationId": id, "nativeGroup": g.group, "models": len(ms)}, "")
	}
}

// pedModelNames: every ped model name in ViceNet's catalogue (the game's own list).
func pedModelNames() []string {
	var out []string
	for _, l := range strings.Split(pedModelsData, "\n") {
		if _, m, ok := strings.Cut(strings.TrimSpace(l), "|"); ok && m != "" {
			out = append(out, strings.ToLower(m))
		}
	}
	return out
}

// gangOfGroup: the registry's gang for a relationship group ("" none): the game's own gangs, or a mapping a mod
// or the player registered (an organization's nativeGroupIds).
func gangOfGroup(group string) string {
	if group == "" {
		return ""
	}
	if id := mappedGang(func(o WROrg) bool {
		for _, g := range o.NativeGroups {
			if strings.EqualFold(g, group) {
				return true
			}
		}
		return false
	}); id != "" {
		return id
	}
	for _, g := range nativeGangs {
		if strings.EqualFold(g.group, group) {
			return gangOrgID(g.group)
		}
	}
	return ""
}

// gangOfModel: the gang a gang ped model belongs to ("" none): an organization's own model list first (a mod's
// mapping), else the model's own name.
func gangOfModel(model string) string {
	m := strings.ToLower(model)
	if m == "" {
		return ""
	}
	if id := mappedGang(func(o WROrg) bool {
		for _, x := range o.NativeModels {
			if strings.EqualFold(x, m) {
				return true
			}
		}
		return false
	}); id != "" {
		return id
	}
	if !strings.HasPrefix(m, "g_") {
		return ""
	}
	for _, g := range nativeGangs {
		if g.token != "" && strings.Contains(m, "_"+g.token+"_") {
			return gangOrgID(g.group)
		}
	}
	return ""
}

// mappedGang: the gang organization (as it is now, with overrides) a test picks ("" none).
func mappedGang(match func(WROrg) bool) string {
	wrGangMu.Lock()
	l := wrGangOrgs
	wrGangMu.Unlock()
	for _, o := range l {
		if match(o) {
			return o.ID
		}
	}
	return ""
}

// wrGangOrgs: the gang organizations with mappings, rebuilt on each registry save (read without the registry's
// lock: gangs are looked up while it's held).
var (
	wrGangMu   sync.Mutex
	wrGangOrgs []WROrg
)

func rebuildGangCacheLocked() {
	var l []WROrg
	ids := make([]string, 0, len(wr.Orgs))
	for id := range wr.Orgs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		o := wr.Orgs[id]
		if !isGangType(o.Type) {
			continue
		}
		var e WROrg
		if effectiveLocked("organization", id, &e) && (len(e.NativeGroups) > 0 || len(e.NativeModels) > 0) {
			l = append(l, e)
		}
	}
	wrGangMu.Lock()
	wrGangOrgs = l
	wrGangMu.Unlock()
}

// npcGang: a ViceNet person's gang, from what the game says (their relationship group, else their gang model),
// or an explicit membership.
func npcGang(n NPC) string {
	if g := gangOfGroup(n.Group); g != "" {
		return g
	}
	if g := gangOfModel(n.ModelName); g != "" {
		return g
	}
	return ""
}

// ---------------------------------------------------------------- the player's own places

// syncPlayerProperties: the player's businesses (the places their staff work) are businesses in a property.
// (2.2.58) The building is the registry's own record when there is one (its owner kept: the player's business can
// rent); one is made with its deterministic owner when there isn't. The player is the building's legal owner only
// when that was confirmed (the dashboard, a mod, or a verified purchase): running a business there doesn't make
// them its owner. 2.2.56 made every business's building the player's automatically: those are put back to their
// procedural owner (an override from the dashboard or a mod still wins over it).
func syncPlayerProperties() {
	worldEnsure()
	wps := workplaces()
	wrMu.Lock()
	defer wrMu.Unlock()
	changed := false
	for _, w := range wps {
		if w.Name == "" {
			continue
		}
		var found *WRProperty
		for _, id := range wrSortedPropIDsLocked() { // the 2.2.56 record of it, wherever it was put
			if p := wr.Props[id]; p.Source == "player" && strings.EqualFold(p.Place, w.Name) {
				found = p
				break
			}
		}
		if found == nil && (w.X != 0 || w.Y != 0) {
			found = matchPropertyLocked(w.X, w.Y, w.Z, w.Name, 0)
		}
		if found == nil {
			if w.X == 0 && w.Y == 0 {
				continue // nowhere known yet
			}
			found = newPropertyLocked(w.Name, w.X, w.Y)
			found.Z = w.Z
			changed = true
		}
		if found.Source == "player" && found.OwnerID == "player" && found.OwnershipSource == "" {
			// 2.2.56's automatic ownership: back to the building's procedural owner
			if found.X == 0 && found.Y == 0 {
				found.X, found.Y = w.X, w.Y
			}
			if found.District == "" {
				found.District = districtAt(found.X, found.Y)
			}
			proceduralOwnerLocked(found)
			found.Source, found.OwnerConfirmed, found.OwnershipSource, found.ManagerID = "procedural", false, "procedural", ""
			found.Revision++
			changed = true
			go worldEvent("property.ownership_repaired", map[string]any{"propertyId": found.ID, "name": found.Name}, "")
		}
		bid := "business:" + slug(w.Name)
		mgr := ""
		if m, ok := placeManager(w.Name); ok {
			if mn, ok2 := personaByKey(m.Key); ok2 {
				mgr = mn.VNID
			}
		}
		at := -1
		for i, b := range found.Businesses {
			if b.ID == bid {
				at = i
			}
		}
		if at < 0 {
			found.Businesses = append(found.Businesses, WRBusinessRef{ID: bid, Name: w.Name, Operator: "player", ManagerID: mgr})
			changed = true
		} else if found.Businesses[at].ManagerID != mgr {
			found.Businesses[at].ManagerID = mgr
			changed = true
		}
		if found.BusinessID == "" {
			found.BusinessID = bid
			changed = true
		}
		if found.OwnerID == "player" && mgr != "" && found.ManagerID != mgr { // the player's own building: their manager runs it
			found.ManagerID = mgr
			changed = true
		}
	}
	if changed {
		saveWorldLocked()
	}
}

func wrSortedPropIDsLocked() []string {
	ids := make([]string, 0, len(wr.Props))
	for id := range wr.Props {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// confirmPlayerOwnership (2.2.58): the player is the building's legal owner, confirmed (how: "player_confirmed"
// from the dashboard, "purchase:<questId>" after a verified payment). Idempotent.
func confirmPlayerOwnership(propID, how string) error {
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	p := wr.Props[propID]
	if p == nil {
		return fmt.Errorf("no property %s", propID)
	}
	if p.OwnerID == "player" && p.OwnerConfirmed {
		return nil
	}
	prev := p.OwnerID
	p.OwnerID, p.OwnerType, p.OwnerConfirmed, p.OwnershipSource = "player", "player", true, how
	p.Revision++
	for _, b := range p.Businesses {
		if b.Operator == "player" && b.ManagerID != "" {
			p.ManagerID = b.ManagerID
		}
	}
	saveWorldLocked()
	go worldEvent("property.owner_changed", map[string]any{"propertyId": propID, "previousOwnerId": prev, "ownerId": "player", "how": how}, playerName()+" now owns "+p.Name)
	return nil
}

// playerRunsBusinessIn (2.2.58): the player's business is in this property (whoever owns the building).
func playerRunsBusinessIn(p WRProperty) bool {
	for _, b := range p.Businesses {
		if b.Operator == "player" {
			return true
		}
	}
	return false
}

func wrDist(ax, ay, bx, by float64) float64 { return math.Hypot(ax-bx, ay-by) }
