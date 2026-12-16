package main

import (
	"fmt"
	"math"
	"strings"
)

// Job and usual day agree (2.0.17). A construction worker you found on the job works on job sites, not at a
// travel agency. The work places offered for someone's usual day are the ones that fit their job (a cook: food
// places; retail: shops; a construction worker: the site you found them on, industrial yards); if you found them
// working, where they stood is their workplace. Whatever the model picks, a work place that doesn't fit the job is
// swapped for one that does, and usual days written before this that don't fit are written again.

type jobKindDef struct {
	kind  string
	words []string // in the occupation or the ped model
}

var jobKinds = []jobKindDef{
	{"emergency", []string{"police", "officer", "firefighter", "fire marshal", "coast guard", "ranger", "navy", "swat", "sheriff", "deputy", "dispatcher", "federal agent", "emt", "paramedic"}},
	{"construction", []string{"construction", "laborer", "labourer", "builder", "roofer", "carpenter", "electrician", "plumber", "hvac", "landscap", "mason", "welder", "drywall", "contractor", "handyman", "road crew", "concrete", "painter"}},
	{"food", []string{"cook", "chef", "waiter", "waitress", "server", "bartender", "barback", "barista", "dishwasher", "line cook", "fast-food", "fast food", "kitchen", "food truck", "busser", "host at"}},
	{"hotel", []string{"hotel", "housekeep", "concierge", "bellhop", "front desk", "motel", "valet"}},
	{"retail", []string{"retail", "cashier", "store", "shop", "clerk", "sales associate", "stocker", "boutique"}},
	{"medical", []string{"nurse", "doctor", "surgeon", "paramedic", "medic", "pharmac", "dental", "hygienist", "clinic"}},
	{"gas", []string{"gas station", "car wash", "mechanic", "auto shop", "tow"}},
	{"entertainment", []string{"dancer", "stripper", "dj", "psychic", "fortune teller", "promoter", "musician", "club", "casino", "bowling", "arcade"}},
	{"office", []string{"office", "accountant", "lawyer", "attorney", "paralegal", "insurance", "real estate", "travel agent", "marketing", "banker", "bank teller", "teller", "hr ", "manager", "it support", "tech", "consultant", "broker", "analyst", "developer", "receptionist", "secretary"}},
	{"industrial", []string{"warehouse", "dock", "port", "factory", "plant", "trucker", "forklift", "mill", "farm", "refinery", "logging", "mining"}},
	{"security", []string{"security", "guard", "bouncer", "doorman"}},
	{"beach", []string{"lifeguard", "surf", "boat", "marina", "fisher", "charter"}},
}

// jobKind: what kind of work they do ("" = can't tell / no job).
func jobKind(n NPC) string {
	occ := " " + strings.ToLower(n.Occupation) + " "
	if strings.Contains(occ, "retired") || strings.Contains(occ, "unemployed") || strings.Contains(occ, "between jobs") || strings.Contains(occ, "homeless") || strings.Contains(occ, "student") || strings.Contains(occ, "tourist") ||
		strings.Contains(occ, "gang") || strings.Contains(occ, "mafia") || strings.Contains(occ, "cartel") || strings.Contains(occ, "organized crime") || strings.Contains(occ, "criminal") ||
		strings.Contains(occ, "scammer") || strings.Contains(occ, "hitman") || strings.Contains(occ, "bookie") || strings.Contains(occ, "smuggler") || strings.Contains(occ, "inmate") {
		// (2.0.25) crime is no workplace job; nor is being a tourist, retired, homeless
		return ""
	}
	if n.Police {
		return "emergency"
	}
	model := strings.ToLower(n.ModelName)
	for _, k := range jobKinds {
		for _, w := range k.words {
			if strings.Contains(occ, w) {
				return k.kind
			}
		}
	}
	for _, k := range jobKinds {
		for _, w := range k.words {
			if strings.Contains(model, strings.ReplaceAll(w, " ", "")) {
				return k.kind
			}
		}
	}
	return ""
}

// jobFits: could someone with this kind of job work here?
func jobFits(kind string, p Place) bool {
	if kind == "" {
		return true
	}
	name := strings.ToLower(p.Name)
	cat := p.Category
	has := func(ws ...string) bool {
		for _, w := range ws {
			if strings.Contains(name, w) {
				return true
			}
		}
		return false
	}
	switch kind {
	case "construction":
		return strings.Contains(cat, "Industrial") || has("construction", "builders", "lumber", "aggregate", "concrete", "site", "supply", "hardware", "depot", "yard", "contractor")
	case "food":
		return strings.Contains(cat, "Food")
	case "retail":
		return strings.Contains(cat, "Shops")
	case "hotel":
		return strings.Contains(cat, "Hotel")
	case "medical":
		return has("hospital", "clinic", "medical", "pharmacy", "dental", "health", "care") || (strings.Contains(cat, "Emergency") && !has("police", "sheriff", "fire"))
	case "gas":
		return strings.Contains(cat, "Gas") || has("auto", "garage", "car wash", "tow", "motor", "tire")
	case "office":
		return strings.Contains(cat, "Business") || strings.Contains(cat, "Services") || has("bank", "office", "tower", "plaza", "agency", "realty", "insurance", "law")
	case "industrial":
		return strings.Contains(cat, "Industrial") || strings.Contains(cat, "Transport") || has("port", "dock", "warehouse", "farm", "mill")
	case "security":
		return !strings.Contains(cat, "Nature") && !strings.Contains(cat, "Homes")
	case "entertainment":
		return strings.Contains(cat, "Entertainment") || has("club", "bar", "lounge", "casino")
	case "beach":
		return strings.Contains(cat, "Nature") || has("beach", "marina", "pier", "dock", "boat", "surf")
	case "emergency":
		return strings.Contains(cat, "Emergency")
	}
	return true
}

// foundWorking: when the usual day is written, they're on the job where they stand (a staff model or a work
// activity at a business, the game's service group, or a work-model at a work-looking spot).
func foundWorking(n NPC) (Ped, bool) {
	s := currentWorld()
	if s == nil {
		return Ped{}, false
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Veh {
		return p, false
	}
	if atWork(p) || groupName(uint32(p.Grp)) == "REL_SERVICE" || groupName(uint32(p.Grp)) == "REL_CONSTRUCTION" {
		return p, true
	}
	sc := strings.ToLower(scenarioName(p.Scnt))
	if strings.HasPrefix(strings.ToLower(n.ModelName), "s_") && (strings.Contains(sc, "hammer") || strings.Contains(sc, "drill") || strings.Contains(sc, "construction") ||
		strings.Contains(sc, "clipboard") || strings.Contains(sc, "work") || strings.Contains(sc, "welding") || strings.Contains(sc, "leaf") || strings.Contains(sc, "gardener")) {
		return p, true
	}
	return p, false
}

// workHere: the workplace for someone found working at (x, y): the nearest place within 70 m that fits their job,
// else the spot itself (a job site).
func workHere(n NPC, kind string, x, y float64) Place {
	for _, p := range nearestPlaces(x, y, 8, nil) {
		if math.Hypot(p.X-x, p.Y-y) <= 70 && p.Name != "" && jobFits(kind, p) && !strings.Contains(p.Category, "Homes") && !strings.Contains(p.Category, "Nature") {
			return p
		}
	}
	what := "the job site"
	if kind == "" {
		what = "the place"
	}
	area := describeLocation(x, y, 0)
	return Place{X: x, Y: y, Name: fmt.Sprintf("%s where you were found working (%s)", what, area), Category: "Industrial & Utilities"}
}

// scheduleFitsJob: their usual day's work entries fit their job.
func scheduleFitsJob(n NPC) bool {
	if vp, ok := jobVenue(n, 0, 0); ok { // (2.0.25) a job at a named place: their work entries are there
		vk := venueKey(vp.Name)
		for _, it := range scheduleOf(n) {
			if it.Category == "work" && venueKey(it.LocationName) != vk && !strings.HasPrefix(venueKey(it.LocationName), vk) {
				return false
			}
		}
		return true
	}
	kind := jobKind(n)
	if kind == "" {
		return true
	}
	for _, it := range scheduleOf(n) {
		if it.Category != "work" {
			continue
		}
		if strings.Contains(it.LocationName, "where you were found working") {
			continue
		}
		if p, ok := placeNamed(it.LocationName); ok && !jobFits(kind, p) {
			return false
		}
	}
	return true
}

func placeNamed(name string) (Place, bool) {
	for _, p := range places {
		if p.Name == name {
			return p, true
		}
	}
	return Place{}, false
}

// jobVenue (2.0.25): a job at a named place ("exotic dancer (stripper) at the Nine 1 Nine club", "Burger Shot
// worker", "bartender at The Vault") works at that place: the nearest place of that name to (x, y).
func jobVenue(n NPC, x, y float64) (Place, bool) {
	occ := n.Occupation
	var name string
	if i := strings.LastIndex(occ, " at "); i >= 0 {
		name = strings.TrimSpace(occ[i+4:])
		name = strings.TrimPrefix(strings.TrimPrefix(name, "the "), "The ")
		if name == "" || name[0] < 'A' || name[0] > 'Z' {
			return Place{}, false // "at a strip club", "at an upscale restaurant": no particular place
		}
	} else if w := strings.Fields(occ); len(w) >= 2 && w[0][0] >= 'A' && w[0][0] <= 'Z' && strings.HasSuffix(occ, "worker") {
		name = strings.TrimSuffix(occ, " worker") // "Burger Shot worker"
	}
	key := venueKey(name)
	if len(key) < 4 {
		return Place{}, false
	}
	best, bd := Place{}, math.MaxFloat64
	for _, p := range places {
		pk := venueKey(p.Name)
		if pk == "" || (pk != key && !strings.HasPrefix(pk, key) && !strings.HasPrefix(key, pk)) || len(pk) < 4 {
			continue
		}
		if d := math.Hypot(p.X-x, p.Y-y); d < bd {
			best, bd = p, d
		}
	}
	return best, bd < math.MaxFloat64
}

// venueKey: a place name for matching: letters and digits only, lower case, without a generic last word.
func venueKey(s string) string {
	s = strings.ToLower(s)
	for _, g := range []string{" strip club", " club", " restaurant", " bar", " salon", " barbershop", " pizza", " shoes", " bank", " salon"} {
		s = strings.TrimSuffix(s, g)
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
