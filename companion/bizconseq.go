package main

// (2.2.51) What a business visit sets in motion, and what the next visits know. A threat that matters becomes real:
// the insurance man who said "you say no, we call the VCPD" files it, and the VCPD comes to the place (a police
// visit, planned for later that day). Every visit can end in more ways than yes or no, each with what comes of it:
//   - one of them killed: payback from a crew, the police from anyone else;
//   - the player came, then left before it was settled: they come back about it (never when the player agreed and
//     went off to do what was asked: the follow-up mission sends them elsewhere on purpose);
//   - the player pulled a gun on them: a crew fights, anyone else backs off, leaves and calls the police.
// Consequences are kept with the staff file, shown on the Missions & Hangouts page, and fed to the planner of the
// next visit at that place, along with what happened there before.

import (
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type BizConsequence struct {
	Place   string    `json:"place"`
	Kind    string    `json:"kind"` // police | payback | return | complaint
	Why     string    `json:"why"`
	Group   string    `json:"group"`     // who it came from
	From    string    `json:"from_kind"` // the kind of visit it came from
	At      time.Time `json:"at"`        // real time
	Day     string    `json:"day"`       // game day
	Planned bool      `json:"planned"`   // a visit has been planned for it
	Done    bool      `json:"done"`      // it happened (or was dropped)
	Result  string    `json:"result,omitempty"`
}

var bizPoliceRe = regexp.MustCompile(`(?i)\b(vcpd|police|cops?|the law|report (it|you|this|him|the station|the place)|file (a |the )?(formal )?(complaint|report|charges)|press charges|call (in )?(the )?(feds|authorities))\b`)
var bizCrewKinds = map[string]bool{"protection_racket": true, "rival_crew": true}

// bizAddConsequence: kept, and planned as a visit when it's one that brings people.
func bizAddConsequence(ev *bizEvent, kind, why string) {
	if ev == nil || ev.Place == "" {
		return
	}
	day := ""
	if s := currentWorld(); s != nil {
		day = gameDayKey(s)
	}
	c := BizConsequence{Place: ev.Place, Kind: kind, Why: why, Group: ev.Group, From: ev.Kind, At: time.Now(), Day: day}
	loadStaff()
	staffMu.Lock()
	for _, x := range staff.BizConseq { // one of each kind per place at a time
		if !x.Done && x.Place == c.Place && x.Kind == c.Kind {
			staffMu.Unlock()
			return
		}
	}
	staff.BizConseq = append(staff.BizConseq, c)
	if len(staff.BizConseq) > 60 {
		staff.BizConseq = staff.BizConseq[len(staff.BizConseq)-60:]
	}
	saveStaffLocked()
	staffMu.Unlock()
	docWrite("intel", fmt.Sprintf("business visit at %s set something in motion (%s): %s", ev.Place, kind, why))
	emitEvent("business_consequence", map[string]any{"place": ev.Place, "kind": kind}, ev.Leader, "player",
		EmitOpts{Text: fmt.Sprintf("After the visit at %s: %s", ev.Place, why), Importance: 4, TTL: 2 * time.Hour})
}

// bizAfterEnding: what the way it ended sets in motion. how: yes | no | end | left | killed | threatened
func bizAfterEnding(ev *bizEvent, how string) {
	if ev == nil {
		return
	}
	crew := bizCrewKinds[ev.Kind]
	switch how {
	case "no", "end":
		txt := ev.IfNo
		for _, o := range ev.Outcomes {
			if o.ID == "refuse" || (how == "end" && o.ID == "end") {
				txt += " " + o.Description + " " + o.Business
			}
		}
		if ev.Kind != "police_inquiry" && bizPoliceRe.MatchString(txt) {
			bizAddConsequence(ev, "police", fmt.Sprintf("%s said they'd go to the police after %s turned them down, and did: the VCPD will come by %s", capFirst(ev.Group), playerName(), ev.Place))
		} else if crew && ev.IfNoDo != "attack" {
			bizAddConsequence(ev, "payback", fmt.Sprintf("%s left angry after %s refused them: they'll be back with more people", capFirst(ev.Group), playerName()))
		}
	case "left":
		bizAddConsequence(ev, "return", fmt.Sprintf("%s came about %s, and %s left before it was settled: they'll come back about it", capFirst(ev.Group), ev.Purpose, playerName()))
	case "killed":
		if crew {
			bizAddConsequence(ev, "payback", fmt.Sprintf("one of %s was killed at %s: their people want payback", ev.Group, ev.Place))
		} else if ev.Kind != "police_inquiry" {
			bizAddConsequence(ev, "police", fmt.Sprintf("one of %s was killed at %s: the VCPD is investigating", ev.Group, ev.Place))
		} else {
			bizAddConsequence(ev, "police", fmt.Sprintf("a police officer was killed at %s: the VCPD is coming back in force", ev.Place))
		}
	case "threatened":
		if !crew {
			bizAddConsequence(ev, "police", fmt.Sprintf("%s pulled a gun on %s at %s: they called the VCPD", playerName(), ev.Group, ev.Place))
		}
	}
}

// bizConsequencePlan (from bizTick): a consequence with people in it that hasn't been planned yet is planned as a
// visit to its place, 1 to 3 game hours on (the next morning when it's late), whatever the day's roll said.
func bizConsequencePlan(day string, now int) {
	loadStaff()
	staffMu.Lock()
	var c *BizConsequence
	for i := range staff.BizConseq {
		x := &staff.BizConseq[i]
		if !x.Done && !x.Planned && (x.Kind == "police" || x.Kind == "payback" || x.Kind == "return") {
			c = x
			break
		}
	}
	if c == nil {
		staffMu.Unlock()
		return
	}
	c.Planned = true
	cp := *c
	saveStaffLocked()
	staffMu.Unlock()
	x, y, ok := bizPlaceXY(cp.Place)
	if !ok {
		bizConsequenceDone(cp.Place, cp.Kind, "dropped: the place isn't known any more")
		return
	}
	kind := map[string]string{"police": "police_inquiry", "payback": firstNonEmpty(cp.From, "rival_crew"), "return": cp.From}[cp.Kind]
	if kind == "" || indexOf(bizKinds, kind) < 0 {
		kind = "police_inquiry"
	}
	pday, at := day, now+60+rand.Intn(120)
	if at > 23*60 {
		pday, at = nextGameDay(day), 9*60+rand.Intn(180)
	}
	go func() {
		pick, err := planBizSeeded(cp.Place, kind, fmt.Sprintf("%02d:%02d", at/60, at%60), cp.Why)
		if err != nil {
			bizConsequenceDone(cp.Place, cp.Kind, "not planned: "+err.Error())
			return
		}
		z := 0.0
		for _, w := range workplaces() {
			if strings.EqualFold(w.Name, cp.Place) {
				z = w.Z
			}
		}
		bizMu.Lock()
		bizPlans = append(bizPlans, &bizPlan{Place: cp.Place, X: x, Y: y, Z: z, Day: pday, Hour: at / 60, Min: at % 60, Pick: pick, Conseq: cp.Kind})
		bizMu.Unlock()
		docWrite("intel", fmt.Sprintf("business visit planned at %s for %s %02d:%02d because of what happened before (%s): %s", cp.Place, pday, at/60, at%60, cp.Why, pick.Group))
	}()
}

func bizConsequenceDone(place, kind, result string) {
	staffMu.Lock()
	for i := range staff.BizConseq {
		x := &staff.BizConseq[i]
		if !x.Done && x.Place == place && x.Kind == kind {
			x.Done, x.Result = true, result
		}
	}
	saveStaffLocked()
	staffMu.Unlock()
}

// bizConsequenceLines: what's in motion or happened at a place, for the planner.
func bizConsequenceLines(place string) []string {
	staffMu.Lock()
	defer staffMu.Unlock()
	var out []string
	for _, x := range staff.BizConseq {
		if !strings.EqualFold(x.Place, place) {
			continue
		}
		st := "still coming"
		if x.Done {
			st = "happened: " + firstNonEmpty(x.Result, "done")
		}
		out = append(out, fmt.Sprintf("- %s (%s; %s)", x.Why, x.Kind, st))
	}
	if len(out) > 8 {
		out = out[len(out)-8:]
	}
	return out
}

func nextGameDay(day string) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, 1).Format("2006-01-02")
}

// apiBizVisits: the Missions & Hangouts page's Business visits tab.
func apiBizVisits(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("GET /api/v1/business/visit-log", func(w http.ResponseWriter, r *http.Request) {
		type planView struct {
			Place, Day, Time, Group, Purpose, Kind, Conseq, State string
			// (2.2.58) the detail card: the scenario, who's coming (names and jobs), the building and organization,
			// and the live lifecycle (stage, people and cars expected and made, outcomes, the blocker)
			Scenario     string         `json:"Scenario,omitempty"`
			Visitors     []string       `json:"Visitors,omitempty"`
			Occupations  []string       `json:"Occupations,omitempty"`
			Organization string         `json:"Organization,omitempty"`
			Property     string         `json:"Property,omitempty"`
			Live         map[string]any `json:"Live,omitempty"`
		}
		var plans []planView
		var evs []*bizEvent
		bizMu.Lock()
		for _, p := range bizPlans {
			st := "planned"
			switch {
			case p.Done:
				continue
			case p.Spawned:
				st = "going on"
			case !p.Announced.IsZero():
				st = "called"
			}
			v := planView{Place: p.Place, Day: p.Day, Time: fmt.Sprintf("%02d:%02d", p.Hour, p.Min), Group: p.Pick.Group, Purpose: p.Pick.Purpose, Kind: p.Pick.Kind, Conseq: p.Conseq, State: st, Scenario: p.Pick.Scenario}
			evs = append(evs, p.Ev)
			v.Property, v.Organization = p.Pick.PropertyID, p.Pick.OrgID
			for _, k := range p.Pick.VisitorKeys {
				v.Visitors = append(v.Visitors, k)
			}
			plans = append(plans, v)
		}
		bizMu.Unlock()
		for i := range plans { // names and jobs, outside the lock
			if evs[i] != nil {
				plans[i].Live = bizView(evs[i], currentWorld())
			}
			for j, k := range plans[i].Visitors {
				if n, ok := personaByKey(k); ok {
					plans[i].Visitors[j] = n.Name
					plans[i].Occupations = append(plans[i].Occupations, firstNonEmpty(currentRole(n), "-"))
				}
			}
			if plans[i].Property != "" {
				if pr, ok := propertyByID(plans[i].Property); ok {
					plans[i].Property = pr.Name + " (" + pr.ID + ")"
				}
			}
			if plans[i].Organization != "" {
				worldEnsure()
				wrMu.Lock()
				if o := wr.Orgs[plans[i].Organization]; o != nil {
					plans[i].Organization = o.Name
				}
				wrMu.Unlock()
			}
		}
		loadStaff()
		staffMu.Lock()
		hist := append([]BizVisit(nil), staff.BizHistory...)
		cons := append([]BizConsequence(nil), staff.BizConseq...)
		staffMu.Unlock()
		for i, j := 0, len(hist)-1; i < j; i, j = i+1, j-1 {
			hist[i], hist[j] = hist[j], hist[i]
		}
		for i, j := 0, len(cons)-1; i < j; i, j = i+1, j-1 {
			cons[i], cons[j] = cons[j], cons[i]
		}
		var places []string
		for _, wp := range workplaces() {
			places = append(places, wp.Name)
		}
		var scs []map[string]any
		for _, sc := range bizScenarios {
			scs = append(scs, map[string]any{"id": sc.ID, "name": sc.Name, "kind": sc.Kind})
		}
		ok(w, map[string]any{"plans": plans, "history": hist, "consequences": cons, "places": orEmptyStrs(places), "scenarios": scs, "kinds": bizKinds})
	})
	// (2.2.58) the dashboard's business visit tests: a scenario with real people, previewed or run; a visit called off
	h("POST /api/v1/business/scenarios/preview", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Place, Scenario, VisitorID, OrganizationID string }
		_ = readJSON(r, &in)
		ok(w, bizScenarioPreview(in.Place, in.Scenario, in.VisitorID, in.OrganizationID))
	})
	h("POST /api/v1/business/scenarios", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Place, Scenario, VisitorID, OrganizationID string }
		if readJSON(r, &in) != nil || in.Place == "" || in.Scenario == "" {
			fail(w, 400, `{"place": "one of your workplaces", "scenario": "an id from /api/v1/business/visit-log scenarios", "visitorId": "optional", "organizationId": "optional"}`)
			return
		}
		msg, err := startBizScenario(in.Place, in.Scenario, in.VisitorID, in.OrganizationID)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"result": msg})
	})
	h("POST /api/v1/business/visits/cancel", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Place string }
		_ = readJSON(r, &in)
		msg, err := cancelBizPlan(in.Place)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"result": msg})
	})
}

// bizAreaLines (2.2.51): fights near the place lately (Fight Summaries' last dozen), for the planner: the area's
// trouble shapes who turns up next.
func bizAreaLines(place string) []string {
	x, y, ok := bizPlaceXY(place)
	if !ok {
		return nil
	}
	fsMu.Lock()
	defer fsMu.Unlock()
	var out []string
	for _, b := range fsDone {
		if b == nil || math.Hypot(b.X-x, b.Y-y) > 400 {
			continue
		}
		out = append(out, fmt.Sprintf("- a fight %s (%s, %s ago): %s", firstNonEmpty(b.Where, "nearby"), fsDur(b.End.Sub(b.Start)), fsDur(time.Since(b.End)), fsOverview(b)))
	}
	if len(out) > 5 {
		out = out[len(out)-5:]
	}
	return out
}
