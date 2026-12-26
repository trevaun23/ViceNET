package main

// (2.2.56) The World Registry's upkeep: not a simulation. Every 10 minutes (and at the start): the player's
// businesses as their property, the people ViceNet keeps whom the game puts in a gang noted as members once, and
// where each gang's people have been seen as its territory (observed, never invented). Cheap: a pass over the
// people ViceNet already keeps.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

func runWorldUpkeep() {
	time.Sleep(15 * time.Second)
	for {
		worldUpkeep()
		time.Sleep(10 * time.Minute)
	}
}

func worldUpkeep() {
	loadWorld()
	syncPlayerProperties()
	observeGangs()
}

// observeGangs: members identified (once each) and the territory their people show.
func observeGangs() {
	type pt struct{ x, y float64 }
	byOrg := map[string]map[string][]pt{} // org -> district -> points
	var newly [][2]string
	ps := personas()
	wrMu.Lock()
	for _, n := range ps {
		if n.VNID == "" || n.Deceased {
			continue
		}
		g := npcGang(n)
		if g == "" || wr.Orgs[g] == nil {
			continue
		}
		if wr.Identified[n.VNID] != g {
			wr.Identified[n.VNID] = g
			newly = append(newly, [2]string{g, n.VNID})
		}
		x, y := n.LastPos[0], n.LastPos[1]
		if x == 0 && y == 0 {
			continue
		}
		d := districtAt(x, y)
		if d == "" {
			continue
		}
		if byOrg[g] == nil {
			byOrg[g] = map[string][]pt{}
		}
		byOrg[g][d] = append(byOrg[g][d], pt{x, y})
	}
	changed := len(newly) > 0
	var contested []string
	for org, ds := range byOrg {
		for d, l := range ds {
			id := "terr_" + strings.TrimPrefix(org, "gang_") + "_" + slug(d)
			var cx, cy float64
			for _, p := range l {
				cx += p.x
				cy += p.y
			}
			cx, cy = cx/float64(len(l)), cy/float64(len(l))
			r := 120.0
			for _, p := range l {
				r = math.Max(r, math.Hypot(p.x-cx, p.y-cy)+60)
			}
			inf := int(math.Min(100, float64(20*len(l))))
			kind := "limited"
			if len(l) >= 3 {
				kind = "primary"
			}
			t := wr.Terrs[id]
			if t == nil {
				t = &WRTerritory{ID: id, OrgID: org, District: d, Source: "observed"}
				wr.Terrs[id] = t
				go worldEvent("organization.territory_registered", map[string]any{"territoryId": id, "organizationId": org, "district": d, "source": "observed"}, "")
				changed = true
			}
			if t.Source != "observed" {
				continue // the player's or a mod's: left as they set it
			}
			if t.Influence != inf {
				go worldEvent("organization.territory_influence_changed", map[string]any{"territoryId": id, "organizationId": org, "influence": inf}, "")
				changed = true
			}
			t.X, t.Y, t.R, t.Influence, t.Kind = cx, cy, math.Min(r, 600), inf, kind
		}
	}
	// a district two gangs show up in is contested (for both)
	byDistrict := map[string][]*WRTerritory{}
	for _, t := range wr.Terrs {
		byDistrict[t.District] = append(byDistrict[t.District], t)
	}
	for d, l := range byDistrict {
		if len(l) < 2 {
			continue
		}
		sort.Slice(l, func(i, j int) bool { return l[i].ID < l[j].ID })
		for _, t := range l {
			if t.Source == "observed" && t.Kind != "contested" {
				t.Kind = "contested"
				changed = true
				contested = append(contested, fmt.Sprintf("%s|%s", t.OrgID, d))
			}
		}
	}
	if changed {
		saveWorldLocked()
	}
	wrMu.Unlock()
	for _, m := range newly {
		worldEvent("organization.member_identified", map[string]any{"organizationId": m[0], "actorId": m[1], "source": "native_game"}, "")
	}
	for _, c := range contested {
		org, d, _ := strings.Cut(c, "|")
		worldEvent("organization.territory_contested", map[string]any{"organizationId": org, "district": d}, "")
	}
}
