package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// GTA VI runtime data (1.15): tables read from the running game's memory (the "gta6-runtime-hashes" dump,
// gamedata\runtime\, see its README): street names by the game's street hash, vehicle models by their 64-bit
// key (name, make, class), 433 district reference points, and 3,500 located shops, bars, businesses, gyms,
// banks, garages, venues and areas. The text is the game's Brazilian Portuguese localisation: names are kept
// as the game has them (a glossary turns the common Portuguese words into English) and the prompts tell the
// model to say them in English.

type rtVehicle struct{ Name, Label, Make, Class string }

type rtSpot struct {
	Name, Kind string // kind: food, bar, clothing store, gym, bank...
	X, Y, Z    float64
}

var (
	rtOnce      sync.Once
	rtStreets   = map[uint32]string{}
	rtVehicles  = map[string]rtVehicle{} // 16-hex model key
	rtDistricts []rtSpot                 // Name = district
	rtSpots     []rtSpot
	rtWeapons   = map[uint32]string{}
	rtScenarios = map[uint32]string{}
	rtStatus    string
)

// the location files used for "what's around" and which kind each one is
var rtSpotFiles = map[string]string{
	"food": "food place", "restaurants_and_bars": "restaurant or bar", "clothing_stores": "clothing store",
	"convenience_stores": "convenience store", "liquor_stores": "liquor store", "gun_stores": "gun store",
	"pawn_shops": "pawn shop", "electronics_stores": "electronics store", "sports_stores": "sports store",
	"souvenir_shops": "souvenir shop", "jewelry_stores": "jewelry store", "tattoo_parlors": "tattoo parlor",
	"gyms": "gym", "banks": "bank", "loans": "loan shop", "gas_stations": "gas station", "pay_n_spray": "Pay 'n' Spray",
	"vehicle_workshops": "car workshop", "impound_lots": "impound lot", "shooting_ranges": "shooting range",
	"venues": "venue", "properties": "property", "pool_tables": "pool hall", "other_businesses": "business",
	"criminal_businesses": "shady business", "ev_chargers": "EV charger", "areas": "area", "boats": "boat rental",
}

func runtimeDataDir() string {
	for _, d := range []string{filepath.Join(baseDir, "gamedata", "runtime"), filepath.Join(baseDir, "..", "gamedata", "runtime"), filepath.Join(baseDir, "..", "..", "gamedata", "runtime")} {
		if st, err := os.Stat(filepath.Join(d, "streets.tsv")); err == nil && !st.IsDir() {
			return d
		}
	}
	return ""
}

func readTSV(path string, fn func(cols []string)) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	for first := true; sc.Scan(); first = false {
		if first {
			continue
		}
		cols := strings.Split(strings.TrimRight(sc.Text(), "\r"), "\t")
		for i := range cols {
			cols[i] = strings.NewReplacer(`\t`, " ", `\n`, " ", `\\`, `\`).Replace(cols[i])
		}
		fn(cols)
		n++
	}
	return n
}

func loadRuntimeData() {
	rtOnce.Do(func() {
		dir := runtimeDataDir()
		if dir == "" {
			rtStatus = "not installed (gamedata\\runtime)"
			return
		}
		ns := readTSV(filepath.Join(dir, "streets.tsv"), func(c []string) {
			if len(c) >= 2 {
				if h, err := strconv.ParseUint(c[0], 16, 32); err == nil && c[1] != "" {
					rtStreets[uint32(h)] = enName(c[1])
				}
			}
		})
		nv := readTSV(filepath.Join(dir, "vehicles.tsv"), func(c []string) {
			if len(c) >= 9 {
				rtVehicles[normKey(c[0])] = rtVehicle{Name: c[1], Label: c[4], Make: c[6], Class: enName(c[8])}
			}
		})
		readTSV(filepath.Join(dir, "districts.tsv"), func(c []string) {
			if len(c) >= 3 {
				x, _ := strconv.ParseFloat(c[1], 64)
				y, _ := strconv.ParseFloat(c[2], 64)
				rtDistricts = append(rtDistricts, rtSpot{Name: enName(c[0]), X: x, Y: y})
			}
		})
		for file, kind := range rtSpotFiles {
			readTSV(filepath.Join(dir, "locations", file+".tsv"), func(c []string) {
				if len(c) < 4 || strings.TrimSpace(c[0]) == "" {
					return
				}
				x, e1 := strconv.ParseFloat(c[1], 64)
				y, e2 := strconv.ParseFloat(c[2], 64)
				z, _ := strconv.ParseFloat(c[3], 64)
				if e1 != nil || e2 != nil || (x == 0 && y == 0) {
					return
				}
				k := kind
				if len(c) > 8 && c[8] != "" { // the game's own shop type beats the file's category
					switch st := strings.ToLower(c[8]); st {
					case "convenience", "clothing", "liquor", "electronics", "sports", "souvenir", "jewelry", "gun":
						k = st + " store"
					case "food":
						k = "food place"
					case "tattoo":
						k = "tattoo parlor"
					case "pawn":
						k = "pawn shop"
					}
				}
				rtSpots = append(rtSpots, rtSpot{Name: enName(c[0]), Kind: k, X: x, Y: y, Z: z})
			})
		}
		readTSV(filepath.Join(dir, "scenarios.tsv"), func(c []string) {
			if len(c) >= 2 {
				if h, err := strconv.ParseUint(c[0], 16, 32); err == nil {
					rtScenarios[uint32(h)] = c[1]
				}
			}
		})
		for _, f := range []string{"weapons", "weapons_and_variants", "weapons_and_variants_2", "melee_weapons"} {
			readTSV(filepath.Join(dir, "items", f+".tsv"), func(c []string) {
				if len(c) >= 3 && c[2] != "" {
					if h, err := strconv.ParseUint(c[1], 16, 32); err == nil {
						rtWeapons[uint32(h)] = enName(c[2])
					}
				}
			})
		}
		// the located shops and businesses join ViceNet's place data (for "near X", addresses, GoTo...)
		seen := map[string]bool{}
		for _, p := range places {
			seen[strings.ToLower(p.Name)] = true
		}
		added := 0
		for _, s := range rtSpots {
			if s.Kind == "area" || s.Kind == "EV charger" || seen[strings.ToLower(s.Name)] {
				continue
			}
			seen[strings.ToLower(s.Name)] = true
			cat := "Businesses & Other"
			switch s.Kind {
			case "food place", "restaurant or bar", "pool hall":
				cat = "Food & Drink"
			case "clothing store", "convenience store", "liquor store", "gun store", "pawn shop", "electronics store", "sports store", "souvenir shop", "jewelry store":
				cat = "Shops"
			case "gas station":
				cat = "Gas Stations"
			case "gym", "venue":
				cat = "Entertainment & Leisure"
			case "bank", "loan shop", "car workshop", "Pay 'n' Spray", "impound lot", "tattoo parlor":
				cat = "Services"
			}
			p := Place{X: s.X, Y: s.Y, Z: s.Z, Name: s.Name, Category: cat, District: districtAt(s.X, s.Y), Flags: "runtime"}
			places = append(places, p)
			added++
		}
		rtStatus = fmt.Sprintf("%d streets, %d vehicles, %d districts points, %d shops & places (%d new)", ns, nv, len(rtDistricts), len(rtSpots), added)
		logf("runtime game data: %s", rtStatus)
	})
}

// districtAt: the game's district for a position (nearest of its reference points), "" if none within 1.5 km.
func districtAt(x, y float64) string {
	best, bd := "", 1500.0*1500.0
	for _, d := range rtDistricts {
		if dd := (d.X-x)*(d.X-x) + (d.Y-y)*(d.Y-y); dd < bd {
			best, bd = d.Name, dd
		}
	}
	return best
}

func runtimeStreet(h uint32) string { loadRuntimeData(); return rtStreets[h] }

// vehicleInfo: "a Lapwing Streamer 216-C (aircraft)" for a 64-bit model key ("" if unknown).
func vehicleInfo(mk string) string {
	loadRuntimeData()
	v, ok := rtVehicles[normKey(mk)]
	if !ok || strings.Trim(mk, "0") == "" {
		return ""
	}
	name := strings.TrimSpace(v.Make + " " + v.Label)
	if name == "" {
		name = v.Name
	}
	if v.Class != "" {
		name += " (" + strings.ToLower(v.Class) + ")"
	}
	return name
}

func weaponName(h uint32) string { loadRuntimeData(); return rtWeapons[h] }

// spotsNear: named shops and places within r metres, closest first, one per name.
func spotsNear(x, y, r float64, max int, kinds map[string]bool) []rtSpot {
	loadRuntimeData()
	type sd struct {
		s rtSpot
		d float64
	}
	var l []sd
	for _, s := range rtSpots {
		if kinds != nil && !kinds[s.Kind] {
			continue
		}
		if d := math.Hypot(s.X-x, s.Y-y); d <= r {
			l = append(l, sd{s, d})
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].d < l[j].d })
	var out []rtSpot
	seen := map[string]bool{}
	for _, x := range l {
		if seen[x.s.Name] {
			continue
		}
		seen[x.s.Name] = true
		out = append(out, x.s)
		if len(out) >= max {
			break
		}
	}
	return out
}

// spotsText: "a gym (Academia Ajax, 120 m north); ..." for prompts.
func spotsText(x, y, h float64, r float64, max int) string {
	var parts []string
	for _, s := range spotsNear(x, y, r, max, nil) {
		if s.Kind == "area" || s.Kind == "EV charger" {
			continue
		}
		d := math.Hypot(s.X-x, s.Y-y)
		parts = append(parts, fmt.Sprintf("%s: %s (%.0f m %s)", s.Kind, s.Name, d, compassDir(x, y, s.X, s.Y)))
	}
	return strings.Join(parts, "; ")
}

func compassDir(x, y, tx, ty float64) string {
	a := math.Atan2(tx-x, ty-y) * 180 / math.Pi // 0 = north (+y), clockwise
	if a < 0 {
		a += 360
	}
	return []string{"north", "northeast", "east", "southeast", "south", "southwest", "west", "northwest"}[int((a+22.5)/45)%8]
}

// enName: the common Portuguese words of the game's pt-BR text in English (proper names stay as they are).
var ptGlossary = [][2]string{
	{"Posto de Gasolina", "Gas Station"}, {"Aeroporto Internacional de Vice City", "Vice City International Airport"},
	{"Aeroporto", "Airport"}, {"Loja de Penhores", "Pawn Shop"}, {"Casa de Penhores", "Pawn Shop"}, {"Loja de bebidas", "Liquor Store"},
	{"Pátio de apreensões da Polícia Rodoviária de", "Highway Patrol Impound,"}, {"Pátio de apreensões da Polícia de", "Police Impound,"},
	{"Pátio de apreensões", "Impound Lot"}, {"Boca de fumo", "Drug spot"}, {"Oficina de Motos", "Motorcycle Shop"}, {"Oficina", "Garage"},
	{"Joalheria", "Jewelry"}, {"Academia", "Gym"}, {"Banco", "Bank"}, {"Bebidas", "Liquor"}, {"Apartamentos", "Apartments"},
	{"Apartamento", "Apartment"}, {"Depósito", "Warehouse"}, {"Condomínio", "Condos"}, {"Distrito", "District"},
	{"Presídio Estadual de Leonida", "Leonida State Prison"}, {"Lado Sul", "Southside"}, {"Centro", "Downtown"},
	{"(oeste)", "(West)"}, {"(leste)", "(East)"}, {"(norte)", "(North)"}, {"(sul)", "(South)"},
	{"Praia", "Beach"}, {"Ilha", "Island"}, {"Parque", "Park"}, {"Estação", "Station"}, {"Mercado", "Market"},
	{"Restaurante", "Restaurant"}, {"Lanchonete", "Diner"}, {"Barbearia", "Barbershop"}, {"Farmácia", "Pharmacy"},
	{"Hospital", "Hospital"}, {"Delegacia", "Police Station"}, {"Acampamento", "Camp"}, {"Ferro-velho", "Scrapyard"},
	{"Laboratório", "Lab"}, {"Garagem", "Garage"}, {"Cabanas de pesca", "Fishing cabins"}, {"Boliche", "Bowling"},
	{"Carregador de veículo elétrico", "EV charger"}, {"Aeronave", "Aircraft"}, {"Veículo de serviço", "Service vehicle"}, {"Veículo aquático", "Boat"},
	{" e ", " & "}, {" de ", " of "}, {" do ", " of the "}, {" da ", " of the "}, {" no ", " in "}, {" na ", " in "}, {" em ", " in "},
}

var ptDirRe = regexp.MustCompile(`\b([NS])O\b`)

func enName(s string) string {
	s = strings.TrimSpace(s)
	for _, g := range ptGlossary {
		s = strings.ReplaceAll(s, g[0], g[1])
	}
	// street directions: NO/SO (pt) = NW/SW
	s = ptDirRe.ReplaceAllString(s, "${1}W")
	return strings.TrimSuffix(strings.TrimSuffix(s, " - B"), " - A")
}

// ---------------------------------------------------------------- model keys (MurmurHash3 x64 128, low half)

// modelKeyOf: the game's 64-bit model key of a model name (MurmurHash3_x64_128 low half of the lower-case
// name, seed 0): what GET_ENTITY_MODEL returns. Checked: player_story000_00 = 6B13B6B43F959856.
func modelKeyOf(name string) string {
	h1, _ := murmur3x64(strings.ToLower(name))
	return fmt.Sprintf("%016X", h1)
}

func murmur3x64(s string) (uint64, uint64) {
	data := []byte(s)
	const c1, c2 = 0x87c37b91114253d5, 0x4cf5ad432745937f
	var h1, h2 uint64
	n := len(data)
	nb := n / 16
	for i := 0; i < nb; i++ {
		k1 := binary.LittleEndian.Uint64(data[i*16:])
		k2 := binary.LittleEndian.Uint64(data[i*16+8:])
		k1 *= c1
		k1 = bits.RotateLeft64(k1, 31)
		k1 *= c2
		h1 ^= k1
		h1 = bits.RotateLeft64(h1, 27)
		h1 += h2
		h1 = h1*5 + 0x52dce729
		k2 *= c2
		k2 = bits.RotateLeft64(k2, 33)
		k2 *= c1
		h2 ^= k2
		h2 = bits.RotateLeft64(h2, 31)
		h2 += h1
		h2 = h2*5 + 0x38495ab5
	}
	tail := data[nb*16:]
	var k1, k2 uint64
	t := len(tail)
	for i := t - 1; i >= 8; i-- {
		k2 ^= uint64(tail[i]) << (uint(i-8) * 8)
	}
	if t > 8 {
		k2 *= c2
		k2 = bits.RotateLeft64(k2, 33)
		k2 *= c1
		h2 ^= k2
	}
	for i := min(t, 8) - 1; i >= 0; i-- {
		k1 ^= uint64(tail[i]) << (uint(i) * 8)
	}
	if t > 0 {
		k1 *= c1
		k1 = bits.RotateLeft64(k1, 31)
		k1 *= c2
		h1 ^= k1
	}
	h1 ^= uint64(n)
	h2 ^= uint64(n)
	h1 += h2
	h2 += h1
	h1, h2 = fmix64(h1), fmix64(h2)
	h1 += h2
	h2 += h1
	return h1, h2
}

func fmix64(k uint64) uint64 {
	k ^= k >> 33
	k *= 0xff51afd7ed558ccd
	k ^= k >> 33
	k *= 0xc4ceb9fe1a85ec53
	k ^= k >> 33
	return k
}

// scenarioName: what an NPC is doing by the game's scenario name ("sit ground backonwall beg"), "" if unknown.
func scenarioName(h int64) string {
	loadRuntimeData()
	if h == 0 {
		return ""
	}
	return strings.ReplaceAll(rtScenarios[uint32(h)], "_", " ")
}
