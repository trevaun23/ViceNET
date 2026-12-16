package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Cars (1.16.2). Every persistent NPC has a car of their own, kept in their metadata: model, make, colour,
// plate, condition and what's in it. It fits their ped type and money: the broke drive old beaters, the middle
// class ordinary sedans and SUVs, the rich German saloons and Italian sports cars; tourists drive the kind of car
// a rental counter hands out unless they're really rich; rural types drive pickups, bikers motorcycles.
// Models come from the game's own vehicle list (gamedata/runtime/vehicles.tsv).

type Car struct {
	Model     string   `json:"model"` // game model name (e.g. "stanierg2")
	MK        string   `json:"mk"`    // 64-bit model key (hex)
	Name      string   `json:"name"`  // "Vapid Stanier G2"
	Kind      string   `json:"kind"`  // sedan, SUV, pickup, sports car...
	Color     string   `json:"color"`
	Plate     string   `json:"plate"`
	Condition string   `json:"condition"` // spotless, clean, worn, beat-up, rusting
	Rental    bool     `json:"rental,omitempty"`
	Trunk     []string `json:"trunk,omitempty"`
	Why       string   `json:"why,omitempty"`
	Police    bool     `json:"police,omitempty"` // (2.0.66) a police car (an officer's patrol car)
	// (2.0.67) how the real car looked: the car they were driving when they were met (looks.go), or a police build
	Seen        bool   `json:"seen,omitempty"`         // the car they were really driving, not one ViceNet picked
	Parts       string `json:"parts,omitempty"`        // slot:item,... (hex), the part in each slot
	Tint        []int  `json:"tint,omitempty"`         // r,g,b
	Paint       []int  `json:"paint,omitempty"`        // body paint r,g,b as read (not written back: no checked setter)
	Preset      string `json:"preset,omitempty"`       // a police build: the factory preset (hex)
	PoliceParts string `json:"police_parts,omitempty"` // a police build: its police part items (hex, comma-separated)
	// (2.0.68) what the car in the game looks like, read from it (the one they were driving, or theirs after it
	// was spawned): the visible parts by slot name, the body paint and the colour it's closest to
	LiveColor string    `json:"live_color,omitempty"`
	LivePaint []int     `json:"live_paint,omitempty"`
	LiveTint  []int     `json:"live_tint,omitempty"`
	LiveParts []string  `json:"live_parts,omitempty"`
	LiveOther int       `json:"live_other,omitempty"` // parts in slots without a known name, or not visible ones
	LiveAt    time.Time `json:"live_at,omitempty"`
}

type carPick struct{ model, kind string }

var carTiers = map[string][]carPick{
	"beater": {{"emperor", "old sedan"}, {"manana", "old convertible"}, {"picador", "old pickup coupe"}, {"tulip", "old sedan"},
		{"impaler6", "old sedan"}, {"parkland", "old wagon"}, {"stanier", "old sedan"}, {"primo", "sedan"}, {"blista2", "old hatchback"},
		{"feroci", "old sedan"}, {"asterope2", "sedan"}, {"intruder", "sedan"}, {"grouse", "old sedan"}, {"lasso", "old SUV"},
		{"willard", "old sedan"}, {"burrito", "old van"}, {"minivan", "minivan"}},
	"mid": {{"stanierg2", "sedan"}, {"meritlx", "sedan"}, {"sultan", "sedan"}, {"vectre", "coupe"}, {"allander", "SUV"},
		{"tailgater2", "sedan"}, {"buffalo6", "sedan"}, {"granger", "SUV"}, {"mesa", "SUV"}, {"landstalker2", "SUV"},
		{"chavosxs", "hatchback"}, {"sugoi", "hatchback"}, {"akane", "crossover"}, {"aleutian", "SUV"}, {"montagne", "SUV"},
		{"intruder", "sedan"}, {"penumbraff", "coupe"}, {"gresleyxt", "SUV"}, {"vivanite", "minivan"}, {"dominator", "muscle car"}},
	"rental": {{"stanierg2", "sedan"}, {"meritlx", "sedan"}, {"sultan", "sedan"}, {"akane", "crossover"}, {"sugoi", "hatchback"},
		{"allander", "SUV"}, {"chavosxs", "hatchback"}, {"minivan", "minivan"}, {"aleutian", "SUV"}, {"granger", "SUV"}},
	"high": {{"schafters", "luxury sedan"}, {"schafter3", "luxury sedan"}, {"xls", "luxury SUV"}, {"dubsta", "luxury SUV"},
		{"baller2", "luxury SUV"}, {"baller8", "luxury SUV"}, {"cavalcade3", "big SUV"}, {"granger3600lx", "big SUV"},
		{"coquette", "sports car"}, {"comet7", "sports car"}, {"astron", "luxury crossover"}, {"growler", "sports car"},
		{"reblagts", "luxury SUV"}, {"cypher", "sports coupe"}, {"drafter", "sports sedan"}, {"windsor2", "luxury convertible"},
		{"jubilee", "luxury SUV"}, {"paragon", "luxury sports car"}, {"neon", "electric sports car"}},
	"super": {{"thrax", "supercar"}, {"emerus", "supercar"}, {"tempesta", "supercar"}, {"italirsx", "supercar"},
		{"furia", "supercar"}, {"zorrusso", "supercar"}, {"jugular", "luxury sports car"}, {"infernus2", "classic supercar"}},
	"truck": {{"bobcatxl", "old pickup"}, {"rancher", "old pickup"}, {"walton", "old pickup"}, {"rebel", "old pickup"},
		{"bison", "pickup"}, {"contender", "pickup"}, {"riata", "pickup"}, {"sandkingxt", "big pickup"}, {"caracara4x4", "pickup"}},
	"muscle": {{"dominator", "muscle car"}, {"gauntlet4", "muscle car"}, {"buffalo", "muscle sedan"}, {"vigero3", "muscle convertible"},
		{"impaler5", "muscle car"}, {"ruiner", "old muscle car"}, {"phoenix", "old muscle car"}, {"stallion", "classic muscle car"}},
	"lowrider": {{"chino", "lowrider"}, {"buccaneer", "lowrider"}, {"youga2", "old van"}, {"impaler6", "lowrider sedan"}},
	"bike":     {{"cliffhanger", "chopper"}, {"zombieb", "bobber"}, {"avarus", "chopper"}, {"sovereign107", "cruiser"}, {"nightblade2", "cruiser"}},
}

var (
	colorsPlain  = []string{"white", "black", "silver", "gray", "dark blue", "red", "maroon", "beige", "dark green", "navy"}
	colorsRich   = []string{"black", "pearl white", "gunmetal gray", "midnight blue", "silver", "deep red", "matte black"}
	colorsBeater = []string{"faded red", "primer gray", "dull beige", "sun-bleached blue", "rusty brown", "mismatched white", "faded green"}
	trunkStuff   = []string{"a gym bag", "jumper cables", "a case of water", "beach chairs", "a spare tire", "work boots", "a toolbox",
		"grocery bags", "a cooler", "a stack of flyers", "a folded stroller", "a tarp", "a bat", "a duffel of clothes", "fishing rods",
		"a box of old records", "a bag of laundry", "an umbrella", "a first-aid kit"}
)

// carTierFor: which list fits the person (ped model, money, kind, visitor).
func carTierFor(n NPC) (tier string, rental bool, why string) {
	pp := parseModelName(n.ModelName)
	st := strings.ToLower(pp.Style + " " + n.Group + " " + n.Occupation)
	wealth := pp.Wealth
	if wealth == "" {
		wealth = wealthOf(n, 0)
	}
	vis := visitorKind(n)
	r := seeded(n.Key, "cartier")
	switch {
	case vis != "" && wealth == "high" && r%3 == 0:
		return "high", false, "a rich tourist: a nice rental"
	case vis != "":
		return "rental", true, "a tourist: a rental car"
	case strings.Contains(st, "biker"):
		return "bike", false, "a biker"
	case strings.Contains(st, "redneck") || strings.Contains(st, "rural") || strings.Contains(st, "trailer") || strings.Contains(st, "farm") || strings.Contains(st, "hillbilly"):
		if wealth == "low" || r%2 == 0 {
			return "truck", false, "country type: a pickup"
		}
	case strings.Contains(st, "gang") || strings.Contains(st, "street") || strings.Contains(st, "hood"):
		if r%2 == 0 {
			return "lowrider", false, "street style: a lowrider"
		}
		return "muscle", false, "street style: a muscle car"
	}
	switch wealth {
	case "low", "none":
		return "beater", false, "low income: an old car"
	case "high":
		if r%6 == 0 {
			return "super", false, "rich: a supercar"
		}
		return "high", false, "well off: a luxury car"
	}
	if pp.Age == "young" && r%4 == 0 {
		return "muscle", false, "young: a muscle car"
	}
	return "mid", false, "middle class: an ordinary car"
}

// assignCar: the person's car, picked once (seeded by who they are, so it never changes).
func assignCar(n NPC) *Car {
	if n.Police { // (2.0.66) an officer drives a police car
		if pc := policeCarFor(n); pc != nil {
			return pc
		}
	}
	tier, rental, why := carTierFor(n)
	list := carTiers[tier]
	r := seeded(n.Key, "car")
	pick := list[r%uint32(len(list))]
	loadRuntimeData()
	mk := modelKeyOf(pick.model)
	// (1.26) a model the game really has (the runtime vehicle list), or the car can't be spawned later
	if _, ok := rtVehicles[mk]; !ok && len(rtVehicles) > 0 {
		for i := range list {
			c := list[(r+uint32(i))%uint32(len(list))]
			if k := modelKeyOf(c.model); rtVehicles[k].Make != "" || rtHas(k) {
				pick, mk = c, k
				break
			}
		}
	}
	name := pick.model
	if v, ok := rtVehicles[mk]; ok {
		name = strings.TrimSpace(enName(v.Make + " " + firstNonEmpty(v.Label, pick.model)))
	}
	colors := colorsPlain
	cond := []string{"clean", "a little dusty", "worn", "well kept"}[(r>>3)%4]
	switch tier {
	case "high", "super":
		colors, cond = colorsRich, []string{"spotless", "freshly detailed", "spotless"}[(r>>3)%3]
	case "beater", "truck":
		colors, cond = colorsBeater, []string{"beat-up", "rusting", "dented", "held together with tape"}[(r>>3)%4]
	}
	if rental {
		cond = "rental, clean, a barcode sticker on the window"
	}
	c := &Car{Model: pick.model, MK: mk, Name: name, Kind: pick.kind, Color: colors[(r>>6)%uint32(len(colors))],
		Plate: plateFor(n.Key), Condition: cond, Rental: rental, Why: why}
	for i := 0; i < 2; i++ {
		t := trunkStuff[(r>>(9+3*i))%uint32(len(trunkStuff))]
		if i == 0 || t != c.Trunk[0] {
			c.Trunk = append(c.Trunk, t)
		}
	}
	return c
}

func plateFor(key string) string {
	const L, D = "ABCDEFGHJKLMNPRSTUVWXYZ", "0123456789"
	r := seeded(key, "plate")
	b := []byte{L[r%23], L[(r>>5)%23], L[(r>>10)%23], ' ', D[(r>>15)%10], D[(r>>19)%10], D[(r>>23)%10], D[(r>>27)%10]}
	return string(b)
}

// ensureCar: persistent NPCs (and anyone with a full bio) get their car once.
func ensureCar(id string) {
	withNPC(id, func(x *NPC) {
		if x.Car == nil && (x.Persistent || x.Bio != nil) && x.ModelName != "" {
			x.Car = assignCar(*x)
		}
	})
}

func carText(c *Car) string {
	if c == nil {
		return ""
	}
	if c.Police {
		return fmt.Sprintf("their patrol car: a %s in police livery, plate %s", c.Name, c.Plate)
	}
	col := c.Color
	if c.LiveColor != "" {
		col = c.LiveColor // (2.0.68) the colour the car in the game really is
	}
	s := fmt.Sprintf("a %s %s (%s), %s, plate %s", col, c.Name, c.Kind, c.Condition, c.Plate)
	if c.Seen && len(c.LiveParts) > 0 {
		p := c.LiveParts
		if len(p) > 5 {
			p = p[:5]
		}
		s += "; parts on it: " + strings.Join(p, ", ")
	}
	if c.Rental {
		s += "; it's a rental"
	}
	if len(c.Trunk) > 0 {
		s += "; in the trunk: " + strings.Join(c.Trunk, ", ")
	}
	return s
}

func rtHas(mk string) bool { _, ok := rtVehicles[mk]; return ok }

// basicCarMK (1.26): an ordinary car the game is known to have, for when someone's own model won't spawn.
func basicCarMK() string {
	loadRuntimeData()
	for _, t := range []string{"mid", "beater"} {
		for _, c := range carTiers[t] {
			mk := modelKeyOf(c.model)
			if len(rtVehicles) == 0 || rtHas(mk) {
				return mk
			}
		}
	}
	return ""
}

// carMK (1.27): the car's real model key. Cars assigned before 1.27 stored a broken key (the hex of the
// key's text), so none of them could ever be spawned; the key is worked out again from the model name.
func carMK(c *Car) string {
	if c == nil {
		return ""
	}
	if c.Police && len(c.MK) == 16 {
		return c.MK // (2.0.66) a police car: its key comes from the game's own model list (policecars.go)
	}
	if c.Model != "" {
		if mk := modelKeyOf(c.Model); len(rtVehicles) == 0 || rtHas(mk) {
			return mk
		}
	}
	if len(c.MK) == 16 && rtHas(c.MK) {
		return c.MK
	}
	return ""
}

// repairCars: fix the stored keys once at start.
func repairCars() {
	loadRuntimeData()
	n := 0
	for _, x := range allNPCs() {
		if x.Car == nil {
			continue
		}
		if mk := carMK(x.Car); mk != "" && mk != x.Car.MK {
			withNPC(x.Key, func(y *NPC) {
				if y.Car != nil {
					y.Car.MK = mk
				}
			})
			n++
		}
	}
	if n > 0 {
		logf("cars: repaired the model key of %d people's cars", n)
		saveNPCStore()
	}
}

// vehicleAssets (1.27): the game's vehicles (gamedata\runtime\vehicles.tsv) for Game Assets, with whose car
// each one is.
func vehicleAssets() []map[string]any {
	loadRuntimeData()
	owners := map[string][]string{}
	for _, n := range allNPCs() {
		if n.Car != nil {
			if mk := carMK(n.Car); mk != "" {
				owners[mk] = append(owners[mk], n.Name)
			}
		}
	}
	tier := map[string]string{}
	for t, l := range carTiers {
		for _, c := range l {
			tier[modelKeyOf(c.model)] = t
		}
	}
	var out []map[string]any
	for k, v := range rtVehicles {
		out = append(out, map[string]any{"key": k, "model": v.Name, "name": strings.TrimSpace(enName(v.Make + " " + v.Label)), "class": v.Class, "tier": tier[k], "owners": owners[k]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["model"].(string) < out[j]["model"].(string) })
	return out
}
