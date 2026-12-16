package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// (2.1.2) Crossing into another county, town/city or district is an event, for the NPCs and companions around
// the player:
//   - county: "county_change", from the county lines in the lore pack (world_knowledge\counties, which marks
//     them as proposed, not confirmed) and the game's own county district names; a town the lore pack doesn't
//     place in a county fires no county event;
//   - area: "area_change" - Vice City, Vice Beach, a town (Port Gellhorn, Capri...), the Leonida Keys;
//   - district: "district_change" - Downtown, Little Cuba, Ocean Beach, a key... from the place data
//     (locations.txt), the game's own district points (gamedata\runtime\districts.tsv) where it has none.
// A new value counts once it has held for 15 s (no flicker at a border). Nothing fires at start-up, indoors,
// or while dead/arrested. Companions with you say something when you change county or town (once in 3 min).

type areaLevel struct {
	settled, cand, last string // last: the last known place (settled can be "": between towns)
	since               time.Time
}

var (
	areaCounty, areaTown, areaDistrict areaLevel
	areaLastLook                       time.Time
	areaLastSay                        time.Time
)

const areaSettle = 15 * time.Second

// game district names that the Portuguese-to-English glossary leaves as they are
var districtEN = map[string]string{
	"Transversal": "Crosstown", "Areias Poentes": "Waning Sands", "Pântano Buckskin": "Buckskin Swamp",
	"District Decor": "Decor District", "Vice City International Airport": "Airport",
	"District Vice-Dale (West)": "", "Estaleiro": "",
}

func districtNameEN(s string) string {
	if v, ok := districtEN[s]; ok {
		return v
	}
	return s
}

// countyOfName: the county a town / district / region belongs to ("" if unknown).
func countyOfName(names ...string) string {
	loreList() // fills loreCounty
	loreMu.Lock()
	defer loreMu.Unlock()
	for _, n := range names {
		l := strings.ToLower(strings.TrimSpace(n))
		if l == "" {
			continue
		}
		if strings.HasSuffix(l, " county") {
			return strings.TrimSpace(n)
		}
		if strings.Contains(l, "vice-dale county") {
			return "Vice-Dale County"
		}
		if strings.Contains(l, "kelly county") {
			return "Kelly County"
		}
		if c := loreCounty[l]; c != "" {
			return c
		}
	}
	return ""
}

// areaNow: county, town/city and district at a position. The place data (locations.txt) decides: its nearest
// place's region and district. The game's own district points only fill in a Vice City / Vice Beach district
// the place data leaves as "Other" (they're sparse, and nearest-point is unreliable away from the city).
func areaNow(x, y float64) (county, town, district string) {
	l := nearestPlaces(x, y, 1, nil)
	if len(l) == 0 || math.Hypot(l[0].X-x, l[0].Y-y) > 2500 {
		return
	}
	p := l[0]
	pd := p.District
	if strings.EqualFold(pd, "Other") || strings.Contains(strings.ToLower(pd), "unspecified") {
		pd = ""
	}
	switch p.Region {
	case "Vice City", "Vice Beach":
		town, district = p.Region, pd
		if district == "" {
			loadRuntimeData()
			district = districtNameEN(districtAt(x, y))
		}
	case "Towns":
		town = pd
	case "Keys & Islands":
		town, district = "the Leonida Keys", pd
	case "Counties & Wilderness":
		if strings.HasSuffix(strings.ToLower(pd), " county") {
			county = pd // the countryside of that county
		}
	}
	if strings.Contains(strings.ToLower(district), "county") || district == town {
		district = ""
	}
	if county == "" {
		names := []string{pd, town, p.Region}
		if town == "the Leonida Keys" {
			names = append(names, "Leonida Keys")
		}
		county = countyOfName(names...)
	}
	return
}

// step: a new value (or "" = none here, e.g. the countryside between towns) counts once it has held for
// areaSettle. changed: it settled on a known place other than the last known one (from = that one).
func (a *areaLevel) step(v string, now time.Time) (from string, changed bool) {
	if v == a.settled {
		a.cand, a.since = "", time.Time{}
		return "", false
	}
	if v != a.cand || a.since.IsZero() {
		a.cand, a.since = v, now
		return "", false
	}
	if now.Sub(a.since) < areaSettle {
		return "", false
	}
	a.settled, a.cand, a.since = v, "", time.Time{}
	if v == "" {
		return "", false
	}
	from, a.last = a.last, v
	return from, from != "" && from != v
}

func resetAreaWatch() {
	areaCounty, areaTown, areaDistrict = areaLevel{}, areaLevel{}, areaLevel{}
}

// watchArea runs with every snapshot pair (events.go), and looks every 2 s.
func watchArea(cur *Snapshot) {
	if cur == nil || !C().AreaEvents {
		return
	}
	now := time.Now()
	if now.Sub(areaLastLook) < 2*time.Second {
		return
	}
	areaLastLook = now
	pl := cur.Player
	if pl.Interior != 0 || pl.Arr || pl.PDead || pl.HP <= 0 {
		return
	}
	county, town, district := areaNow(pl.X, pl.Y)
	who := playerName()
	how := "on foot"
	if pl.Veh {
		how = "driving"
	}
	if from, ok := areaCounty.step(county, now); ok {
		text := fmt.Sprintf("%s left %s and crossed into %s", who, from, county)
		addEventData(cur, "county_change", "county-ch", 20*time.Second, 2, text, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"from": from, "to": county})
		docWrite("area", text)
		areaReact(cur, fmt.Sprintf("(You and %s just left %s and crossed into %s. Say something about it if it means something to you: where you're headed, what this part of Leonida is like, what you think of the people here.)", who, from, county))
	}
	if from, ok := areaTown.step(town, now); ok {
		text := fmt.Sprintf("%s left %s and is now in %s (%s)", who, from, town, how)
		addEventData(cur, "area_change", "area-ch", 20*time.Second, 2, text, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"from": from, "to": town})
		docWrite("area", text)
		areaReact(cur, fmt.Sprintf("(You and %s just left %s and are now in %s. Say something about it if it means something to you: the place, why you'd come here, someone you know here.)", who, from, town))
	}
	if from, ok := areaDistrict.step(district, now); ok {
		text := fmt.Sprintf("%s left %s and is now in %s", who, from, district)
		if town != "" && town != district {
			text += " (" + town + ")"
		}
		addEventData(cur, "district_change", "district-ch", 20*time.Second, 1, text, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"from": from, "to": district, "area": town})
	}
}

// areaReact: one companion with you speaks up about a county or town change (once in 3 min).
func areaReact(cur *Snapshot, trig string) {
	if !C().AreaReactions || time.Since(areaLastSay) < 3*time.Minute || cur.Player.Wanted > 0 {
		return
	}
	areaLastSay = time.Now()
	companionsReact(cur, trig)
}

// areaNote: where you are now, for companions' prompts (county / town / district).
func areaNote(n NPC) []string {
	if !isCompanionNPC(n) || !C().AreaEvents {
		return nil
	}
	var p []string
	if areaDistrict.settled != "" {
		p = append(p, areaDistrict.settled)
	}
	if areaTown.settled != "" && areaTown.settled != areaDistrict.settled {
		p = append(p, areaTown.settled)
	}
	if areaCounty.settled != "" {
		p = append(p, areaCounty.settled)
	}
	if len(p) == 0 {
		return nil
	}
	return []string{"You and " + playerName() + " are in " + strings.Join(p, ", ") + "."}
}
