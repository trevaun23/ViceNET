package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Home addresses (1.14). Every bio comes with a date of birth and where the person lives: a real building or
// street in the game's place data (with its map position, so "Add Destination" can route there), picked to fit
// who they are: wealth (model name, cash, occupation, items), the district they were met in, what kind of ped
// the game made them. Some people are homeless.
//
// The positions are the community map's (gtadb.org, CC BY 4.0) like every ViceNet place: close, not exact.
// House numbers and apartment numbers are made up; the street or building and its position are real.

type Address struct {
	Text     string  `json:"text"`               // "Apt 7C, Aurum Condominiums, Catalan Blvd, Tequesta"
	Kind     string  `json:"kind"`               // apartment | house | motel | trailer | cabin | homeless
	Building string  `json:"building,omitempty"` // the place it's pinned to
	Street   string  `json:"street,omitempty"`
	District string  `json:"district,omitempty"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	Z        float64 `json:"z"`
	Homeless bool    `json:"homeless,omitempty"`
	Wealth   string  `json:"wealth,omitempty"`   // low | mid | high: what ViceNet read from them
	Visitor  bool    `json:"visitor,omitempty"`  // 1.15: a tourist: this is where they're staying, home is elsewhere
	Hometown string  `json:"hometown,omitempty"` // 1.15: where a visitor really lives (from the bio)
}

// districtWealth: the feel of each district (unknown = mid).
var districtWealth = map[string]string{
	"Starfish Island": "high", "Tequesta Retreat": "high", "Peacock Estates": "high", "Capri": "high", "Oldby Island": "high",
	"Washington Beach": "high", "Key Lento": "low", "Bayside": "high", "Downtown": "high", "Decor District": "mid",
	"Ocean Beach": "mid", "Tequesta": "mid", "Peacock Bay": "mid", "Belville": "high", "Little Cuba": "low", "Crosstown": "low",
	"Rockridge": "low", "Salton": "low", "Southside": "low", "Port Gellhorn": "low", "Hamlet": "low", "Lummox County": "low",
	"Kelly County": "low", "Mariana County": "low", "Moreau": "low", "Little Hardin Island": "mid",
}

var (
	notAHomeRe = regexp.MustCompile(`(?i)('s (house|residence|mansion|trailer)|mansion|estate|watch ?tower|lighthouse|warehouse|guardhouse|tackle|\?|paper company|"|^big house$|^in house$)`)
	poorRe     = regexp.MustCompile(`homeless|panhandl|vagrant|drifter|unhoused`)
	richRe     = regexp.MustCompile(`lawyer|doctor|surgeon|ceo|executive|investor|real estate|banker|influencer|owner|developer|yacht|broker`)
	lowRe      = regexp.MustCompile(`cashier|clerk|janitor|dishwasher|busser|cleaner|day labor|picker|fry cook|unemployed|scrap`)
	numRe      = regexp.MustCompile(`^\d+ `)
	// 1.15: lodging. The place data files a few shops and restaurants under Hotels & Motels.
	lodgingRe    = regexp.MustCompile(`(?i)\b(hotel|resort|suites|inn|lodge|motel|guest ?house|hostel|motor court|bungalows|villas)\b`)
	budgetRe     = regexp.MustCompile(`(?i)\b(motel|inn|motor court|guest ?house|hostel|lodge)\b`)
	notLodgingRe = regexp.MustCompile(`(?i)(pharmacy|cuisine|boardwalk|caf[eé]|restaurant|\bbar\b|grill|sign|store|shop|club|dreams)`)
	visitorOccRe = regexp.MustCompile(`(?i)tourist|vacation|on holiday|visiting|snowbird|spring break`)
	streetRe     = regexp.MustCompile(`(?i)^(?:[NS][EW] )?[\w .'-]+? (?:St|Ave|Avenue|Street|Rd|Road|Dr|Drive|Blvd|Boulevard|Ct|Court|Way|Ln|Lane|Cir|Pl|Ter|Hwy|Pkwy)$`)
)

type addrOption struct {
	ID    string
	Addr  Address
	Score float64
	Why   string
}

func wealthOf(n NPC, cash int64) string {
	w := ""
	if pp := parseModelName(n.ModelName); pp.Wealth != "" {
		w = pp.Wealth
		if pp.Style == "vagrant" || pp.Style == "homeless" {
			w = "none"
		}
	}
	occ := strings.ToLower(n.Occupation)
	switch {
	case w != "":
	case poorRe.MatchString(occ):
		w = "none"
	case richRe.MatchString(occ):
		w = "high"
	case lowRe.MatchString(occ):
		w = "low"
	default:
		w = "mid"
	}
	if cash > 2000 && w == "low" {
		w = "mid"
	}
	return w
}

var denseDistricts = map[string]bool{"Ocean Beach": true, "Washington Beach": true, "Downtown": true, "Bayside": true, "Decor District": true}

// visitorKind: "" for locals; "tourist", "international" or "snowbird" for peds the game made visitors
// (model styles like tourist, touristhigh, touristinternational, touristsnowbird, watersportstourist).
func visitorKind(n NPC) string {
	st := strings.ToLower(parseModelName(n.ModelName).Style)
	switch {
	case strings.Contains(st, "snowbird"):
		return "snowbird"
	case strings.Contains(st, "international"):
		return "international"
	case strings.Contains(st, "tourist"), visitorOccRe.MatchString(n.Occupation):
		return "tourist"
	}
	return ""
}

// isLodging: a real hotel, motel or inn someone can stay in.
func isLodging(p Place) bool {
	if p.Category != "Hotels & Motels" || strings.Contains(p.Flags, "runtime") || notLodgingRe.MatchString(p.Name) {
		return false
	}
	// Ocean Beach's deco hotels go by bare names (Cordelia, Glamis): fine on the hotel strip
	return lodgingRe.MatchString(p.Name) || strings.Contains(p.Area, "Shore Dr")
}

// addressOptions: up to 7 real places this person could live, best fit first, plus "homeless".
func addressOptions(n NPC, metX, metY float64, cash int64) []addrOption {
	wealth := wealthOf(n, cash)
	if wealth == "none" && visitorKind(n) != "" {
		wealth = "low"
	}
	visitor := visitorKind(n)
	var out []addrOption
	seenStreet := map[string]bool{}
	for _, p := range places {
		if strings.Contains(p.Flags, "may-not-exist") || strings.Contains(p.Flags, "demolished") || strings.Contains(p.Flags, "under-construction") ||
			strings.Contains(p.Flags, "closed") || strings.Contains(p.Flags, "nickname") {
			continue // a home has to really be there
		}
		dist := math.Hypot(p.X-metX, p.Y-metY)
		if metX == 0 && metY == 0 {
			dist = 1500
		}
		dw := districtWealth[p.District]
		if dw == "" {
			dw = "mid"
		}
		fit := 0.0
		switch {
		case dw == wealth:
			fit = 3
		case wealth == "mid" || dw == "mid":
			fit = 1.5
		case wealth == "none":
			fit = 0
		}
		near := 3 / (1 + dist/1500) // people live within a few km of where they hang out
		base := Address{District: p.District, X: p.X, Y: p.Y, Z: p.Z, Wealth: wealth}
		street := ""
		for _, part := range strings.Split(p.Area, ",") {
			part = strings.TrimSpace(part)
			if i := strings.Index(part, " & "); i > 0 {
				part = part[:i]
			}
			if streetRe.MatchString(part) {
				street = part
				break
			}
		}
		base.Street = street
		r := seeded(n.Key+p.Name, "addr")
		switch {
		case p.Category == "Homes & Apartments" && !notAHomeRe.MatchString(p.Name):
			a := base
			a.Building = p.Name
			low := strings.ToLower(p.Name)
			switch {
			case strings.Contains(low, "trailer"):
				a.Kind = "trailer"
				a.Text = fmt.Sprintf("Lot %d, %s, %s", 1+r%40, p.Name, p.District)
				if wealth == "low" {
					fit += 1
				}
			case strings.Contains(low, "cabin"):
				a.Kind = "cabin"
				a.Text = fmt.Sprintf("%s, %s", p.Name, firstNonEmpty(p.Area, p.District))
			case numRe.MatchString(p.Name):
				a.Kind = "apartment"
				a.Text = fmt.Sprintf("Unit %d%c, %s, %s", 1+r%18, 'A'+rune((r>>5)%6), p.Name, p.District)
			default:
				a.Kind = "apartment"
				a.Text = fmt.Sprintf("Apt %d%c, %s, %s", 1+r%30, 'A'+rune((r>>5)%8), p.Name, firstNonEmpty(strings.TrimSuffix(strings.TrimSuffix(p.Area, ", Vice City"), ", Vice Beach"), p.District))
			}
			out = append(out, addrOption{Addr: a, Score: fit + near, Why: dw + "-end " + a.Kind})
		case isLodging(p):
			budget := budgetRe.MatchString(p.Name) && !strings.Contains(strings.ToLower(p.Name), "hotel")
			a := base
			a.Building = p.Name
			if visitor != "" {
				// where a visitor is staying: a hotel that fits their money
				a.Kind, a.Visitor = "hotel", true
				if budget {
					a.Kind = "motel"
				}
				a.Text = fmt.Sprintf("Room %d, %s, %s", 100+r%900, p.Name, p.District)
				f := 2.0
				switch {
				case wealth == "high" && !budget && dw == "high", wealth == "low" && budget, wealth == "mid" && (!budget || dw != "low"):
					f = 4
				case wealth == "high" && budget, wealth == "low" && !budget && dw == "high":
					f = 0
				}
				if strings.Contains(p.Area, "Vice Beach") || strings.Contains(p.District, "Beach") {
					f += 1 // tourists stay by the beach
				}
				out = append(out, addrOption{Addr: a, Score: f + near, Why: "visitor's " + a.Kind + " (staying here; home is out of town)"})
				break
			}
			if !budget || (wealth != "low" && wealth != "none") {
				break // locals don't live in hotels; the broke rent motel rooms by the week
			}
			a.Kind = "motel"
			a.Text = fmt.Sprintf("Room %d, %s, %s", 1+r%40, p.Name, p.District)
			out = append(out, addrOption{Addr: a, Score: 2.5 + near, Why: "long-stay motel room, paid by the week"})
		}
		// a house on a residential street (only streets where people really live, never a business's street)
		if street != "" && p.Category == "Homes & Apartments" && !notAHomeRe.MatchString(p.Name) && !seenStreet[street+"|"+p.District] {
			seenStreet[street+"|"+p.District] = true
			a := base
			a.Kind, a.Building = "house", p.Name
			a.Text = fmt.Sprintf("%d %s, %s", 100+r%2900, street, p.District)
			if denseDistricts[p.District] {
				// no detached houses on the beach strips and downtown: a unit in a small building on the street
				a.Kind = "apartment"
				a.Text = fmt.Sprintf("Unit %d, %d %s, %s", 1+r%12, 100+(r>>4)%2900, street, p.District)
			}
			out = append(out, addrOption{Addr: a, Score: fit + near - 0.3, Why: dw + "-end residential street, near " + p.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if visitor != "" {
		// Visitors are from out of town on purpose: most only get hotels. A snowbird may rent a condo for the
		// season, and about one tourist in five has moved here (seeded per person, so it stays the same).
		local := visitor == "snowbird" && seeded(n.Key, "visitor")%2 == 0 || visitor == "tourist" && seeded(n.Key, "visitor")%5 == 0
		var keep []addrOption
		for _, o := range out {
			if o.Addr.Visitor {
				keep = append(keep, o)
			} else if local && o.Addr.Kind == "apartment" {
				o.Why += " (rented for the season: they still have a home out of town)"
				keep = append(keep, o)
			}
		}
		if len(keep) > 0 {
			out = keep
		}
	}
	if len(out) > 7 {
		out = out[:7]
	}
	if visitor != "" {
		for i := range out {
			out[i].ID = fmt.Sprintf("A%d", i+1)
		}
		return out
	}
	// homeless: where they were met, by the nearest landmark
	hl := Address{Kind: "homeless", Homeless: true, X: metX, Y: metY, Wealth: wealth}
	if l := nearestPlaces(metX, metY, 1, func(p Place) bool {
		return p.Category == "Nature & Landmarks" || p.Category == "Transport" || p.Category == "Entertainment & Leisure"
	}); len(l) > 0 {
		hl.Building, hl.District, hl.X, hl.Y, hl.Z = l[0].Name, l[0].District, l[0].X, l[0].Y, l[0].Z
		hl.Text = "No fixed address: sleeps rough around " + l[0].Name + ", " + l[0].District
	} else {
		hl.Text = "No fixed address: sleeps rough around where they were met"
	}
	hs := 0.0
	if wealth == "none" {
		hs = 10
	}
	out = append(out, addrOption{Addr: hl, Score: hs, Why: "homeless"})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	for i := range out {
		out[i].ID = fmt.Sprintf("A%d", i+1)
	}
	return out
}

func addressOptionsText(opts []addrOption) string {
	var b strings.Builder
	if len(opts) > 0 && opts[0].Addr.Visitor {
		b.WriteString("They're a visitor (the game made them a tourist): they don't live in Vice City or Leonida. These are where they're staying. Give them a real hometown out of state or abroad and say in the background why they're here and for how long.\n")
	}
	for _, o := range opts {
		fmt.Fprintf(&b, "- %s: %s (%s)\n", o.ID, o.Addr.Text, o.Why)
	}
	return b.String()
}

// pickAddress: the option the bio chose, else the best fit.
func pickAddress(opts []addrOption, choice string) *Address {
	choice = strings.ToUpper(strings.TrimSpace(choice))
	for _, o := range opts {
		if o.ID == choice {
			a := o.Addr
			return &a
		}
	}
	if len(opts) == 0 {
		return nil
	}
	a := opts[0].Addr
	return &a
}

// dobFor: a date of birth that fits the age (the bio's if it's a valid date that fits).
func dobFor(n NPC, fromBio string) string {
	year := time.Now().Year()
	if t, err := time.Parse("2006-01-02", strings.TrimSpace(fromBio)); err == nil {
		if age := year - t.Year(); age >= 16 && age <= 100 && (n.Age == 0 || math.Abs(float64(age-n.Age)) <= 6) && clampAge(n, age) == age {
			return t.Format("2006-01-02")
		}
	}
	if n.DOB != "" {
		return n.DOB
	}
	age := clampAge(n, n.Age)
	if age <= 0 {
		age = 30
	}
	r := seeded(n.Key, "dob")
	return time.Date(year-age, time.Month(1+r%12), 1+int((r>>4)%28), 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

// setWaypoint: the in-game map waypoint (the player's GPS route) to a point.
func setWaypoint(x, y, z float64) error {
	req, ch := newReq()
	sendCmd("WAYPOINT", req, fmt.Sprintf("%.2f,%.2f,%.2f", x, y, z))
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(string(b), `"ok":true`) {
		return fmt.Errorf("the game didn't take the waypoint (this native isn't available)")
	}
	return nil
}
