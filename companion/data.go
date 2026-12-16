package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// joaat is the game's 32-bit name hash.
func joaat(s string) uint32 {
	var h uint32
	for _, c := range []byte(strings.ToLower(s)) {
		h += uint32(c)
		h += h << 10
		h ^= h >> 6
	}
	h += h << 3
	h ^= h >> 11
	h += h << 15
	return h
}

var weatherByHash = map[uint32]string{}

type Place struct {
	X, Y, Z                      float64
	Region, District, Name, Area string
	Category                     string
	Flags                        string // unconfirmed, may-not-exist, closed, demolished, under-construction; "nickname" for quoted names
}

var places []Place

func loadGameData() {
	for _, w := range weatherTypes {
		weatherByHash[joaat(w[0])] = w[1]
	}
	// Place names: locations.txt, shipped next to ViceNet.exe (gtadb.org, CC BY 4.0)
	for _, p := range []string{
		filepath.Join(baseDir, "locations.txt"),
	} {
		if loadPlaces(p) {
			logf("place names: %d from %s", len(places), p)
			break
		}
	}
}

func loadPlaces(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		// id | x | y | z | region | district | category | flags | name | area
		f := strings.Split(line, "|")
		if len(f) < 9 {
			continue
		}
		x, e1 := strconv.ParseFloat(strings.TrimSpace(f[1]), 64)
		y, e2 := strconv.ParseFloat(strings.TrimSpace(f[2]), 64)
		z, _ := strconv.ParseFloat(strings.TrimSpace(f[3]), 64)
		if e1 != nil || e2 != nil {
			continue
		}
		p := Place{X: x, Y: y, Z: z, Region: strings.TrimSpace(f[4]), District: strings.TrimSpace(f[5]), Name: strings.Trim(strings.TrimSpace(f[8]), "\""), Category: strings.TrimSpace(f[6])}
		if len(f) > 9 {
			p.Area = strings.TrimSpace(f[9])
		}
		p.Flags = strings.TrimSpace(f[7])
		if strings.HasPrefix(strings.TrimSpace(f[8]), "\"") {
			p.Flags = strings.Trim(p.Flags+",nickname", ",")
		}
		places = append(places, p)
	}
	return len(places) > 0
}

func weatherName(h int64) string {
	if n, ok := weatherByHash[uint32(h)]; ok {
		return n
	}
	if h == 0 {
		return "unknown"
	}
	return fmt.Sprintf("unknown weather 0x%08X", uint32(h))
}

func describeLocation(x, y float64, interior int64) string {
	best, bd := Place{}, math.MaxFloat64
	for _, p := range places {
		d := math.Hypot(p.X-x, p.Y-y)
		if d < bd {
			best, bd = p, d
		}
	}
	var s string
	switch {
	case bd < 150:
		s = "at " + best.Name
	case bd < 600:
		s = "near " + best.Name
	case bd < 2500:
		s = "somewhere in the area of " + best.Name
	default:
		s = "somewhere in Leonida"
	}
	if bd < 2500 {
		extra := []string{}
		if best.District != "" && !strings.EqualFold(best.District, best.Name) {
			extra = append(extra, best.District)
		}
		if best.Region != "" {
			extra = append(extra, best.Region)
		}
		if len(extra) > 0 {
			s += " (" + strings.Join(extra, ", ") + ")"
		}
	}
	if len(places) == 0 {
		s = fmt.Sprintf("at map position %.0f, %.0f (no place data: locations.txt is missing from plugins\\ViceNet)", x, y)
	}
	if interior != 0 {
		s += ", indoors"
	} else {
		s += ", outdoors"
	}
	return s
}

// Vice City / Leonida climate (Miami averages, °F high/low by month) for an estimated temperature.
// GTA VI has no temperature native, so this is an estimate from month, hour and weather.
var climate = [12][2]float64{{76, 60}, {78, 62}, {80, 65}, {83, 68}, {87, 73}, {89, 76}, {91, 77}, {91, 77}, {89, 76}, {86, 73}, {82, 67}, {78, 63}}

func estimateTempF(month0, hour int, weather string) float64 {
	if month0 < 0 || month0 > 11 {
		month0 = 6
	}
	hi, lo := climate[month0][0], climate[month0][1]
	// Coldest around 6:00, warmest around 15:00.
	t := float64(hour)
	var k float64
	if t >= 6 && t <= 15 {
		k = (1 - math.Cos(math.Pi*(t-6)/9)) / 2
	} else {
		if t < 6 {
			t += 24
		}
		k = (1 + math.Cos(math.Pi*(t-15)/15)) / 2
	}
	temp := lo + (hi-lo)*k
	w := strings.ToLower(weather)
	switch {
	case strings.Contains(w, "storm") || strings.Contains(w, "thunder"):
		temp -= 8
	case strings.Contains(w, "rain") || strings.Contains(w, "drizzle"):
		temp -= 6
	case strings.Contains(w, "overcast") || strings.Contains(w, "cloud") || strings.Contains(w, "fog") || strings.Contains(w, "mist"):
		temp -= 3
	case strings.Contains(w, "cool"):
		temp -= 4
	case strings.Contains(w, "snow") || strings.Contains(w, "hail") || strings.Contains(w, "blizzard"):
		temp -= 25
	}
	return temp
}

var (
	maleFirst   = []string{"Marcus", "Luis", "Tyrell", "Danny", "Ray", "Carlos", "Jimmy", "Andre", "Hector", "Billy", "Derek", "Omar", "Travis", "Miguel", "Kevin", "Junior", "Cody", "Javier", "Darnell", "Frankie", "Wade", "Eddie", "Rico", "Shawn", "Dale", "Victor", "Brandon", "Manny", "Curtis", "Tony"}
	femaleFirst = []string{"Maria", "Keisha", "Brittany", "Rosa", "Tammy", "Jasmine", "Carmen", "Lisa", "Destiny", "Gloria", "Amber", "Yolanda", "Crystal", "Nina", "Becky", "Lucia", "Tasha", "Mandy", "Elena", "Dana", "Shelby", "Ivy", "Marisol", "Debbie", "Kayla", "Monique", "Trish", "Sofia", "Wanda", "Jen"}
	lastNames   = []string{"Alvarez", "Johnson", "Reyes", "Baker", "Washington", "Ortiz", "Miller", "Delgado", "Brooks", "Hernandez", "Price", "Castillo", "Moore", "Santos", "Carter", "Diaz", "Fletcher", "Morales", "Hayes", "Vargas", "Coleman", "Rivera", "Tucker", "Mendez", "Pruitt", "Gomez", "Sutton", "Pena", "Boone", "Cruz"}
	traits      = []string{"chatty", "suspicious", "laid-back", "short-tempered", "nosy", "sarcastic", "friendly", "wary", "flirty", "grumpy", "petty", "boastful", "nervous", "street-smart", "gossipy", "deadpan", "hustler", "conspiracy-minded", "filthy-mouthed", "influencer wannabe", "messy", "tourist at heart", "unhinged", "loud", "shy"}
	occupations = []string{"works retail", "drives for a rideshare app", "bartender", "unemployed", "construction worker", "nurse", "student", "small-time hustler", "real estate agent", "line cook", "security guard", "retiree", "personal trainer", "tattoo artist", "mechanic", "content creator", "office worker", "fisherman", "club promoter", "hotel housekeeper"}
)
