package main

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"sync"
)

// Phone numbers (1.23). Every NPC gets a 10-digit number, "(XXX) XXX-XXXX", made once and kept. The area code
// follows where they live in Leonida (their home's area), from the area-code table: mostly the area's primary
// code, sometimes one of its additional codes. Visitors from abroad get a 3-digit code that isn't on the list;
// visitors from elsewhere in the US get an out-of-state US code.
// People who hang out together, and someone with the friend they brought along, know each other's numbers.

type areaCodes struct {
	primary string
	extra   []string
}

// In matching order: the more specific places first.
var leonidaAreaOrder = []string{"Vice Beach", "Leonida Keys", "Port Gellhorn", "Watson Bay", "Lake Leonida", "Mount Kalaga", "Waning Sands",
	"North Beaches", "Vice-Dale County", "Leonard County", "Lummox County", "Kelly County", "Mariana County", "Grassrivers", "Ambrosia",
	"Belpoint", "Belville", "Capri", "Hamlet", "Vice City"}

var leonidaAreas = map[string]areaCodes{
	"Vice City": {"305", []string{"786", "645"}}, "Vice Beach": {"786", []string{"305", "645"}}, "Vice-Dale County": {"305", []string{"786", "645"}},
	"Hamlet": {"305", []string{"786"}}, "Leonida Keys": {"305", []string{"786", "645"}}, "Mariana County": {"305", []string{"786", "239"}},
	"Port Gellhorn": {"850", []string{"448", "813", "656", "727"}}, "Kelly County": {"239", []string{"941", "813", "656"}},
	"Capri": {"863", []string{"239"}}, "Belville": {"239", []string{"352"}}, "Belpoint": {"239", nil}, "Watson Bay": {"352", nil},
	"Ambrosia": {"863", []string{"407", "689"}}, "Lake Leonida": {"863", []string{"561", "728"}}, "Grassrivers": {"239", []string{"305", "863"}},
	"Leonard County": {"954", []string{"754", "561", "728", "772", "321"}}, "Waning Sands": {"954", []string{"754"}},
	"North Beaches": {"561", []string{"728"}}, "Mount Kalaga": {"386", []string{"352", "850"}}, "Lummox County": {"904", []string{"324", "386"}},
}

// districts that belong to an area in the table under another name
var areaAliases = map[string]string{"ocean beach": "Vice Beach", "washington beach": "Vice Beach", "vice beach": "Vice Beach", "keys": "Leonida Keys",
	"leonida keys": "Leonida Keys", "grassriver": "Grassrivers", "glades": "Grassrivers"}

var outOfStateUS = []string{"212", "917", "312", "773", "404", "678", "617", "713", "214", "702", "213", "310", "415", "202", "215", "313", "504", "615", "704", "206"}

var (
	phoneMuN  sync.Mutex
	usedNums  = map[string]string{} // digits -> NPC key
	numsBuilt bool
)

func onTheList(code string) bool {
	for _, a := range leonidaAreas {
		if a.primary == code {
			return true
		}
		for _, x := range a.extra {
			if x == code {
				return true
			}
		}
	}
	return false
}

// areaOf: the table's area for a text (an address, a district, a region).
func areaOf(text string) string {
	l := strings.ToLower(text)
	for k, v := range areaAliases {
		if strings.Contains(l, k) {
			return v
		}
	}
	for _, a := range leonidaAreaOrder {
		if strings.Contains(l, strings.ToLower(a)) {
			return a
		}
	}
	return ""
}

// homeText: where someone lives, as text with the area in it.
func homeText(n NPC) string {
	var parts []string
	addAddr := func(a *Address) {
		if a == nil {
			return
		}
		parts = append(parts, a.Text, a.District, a.Building)
		if a.X != 0 || a.Y != 0 {
			if pl, d := nearestPlace(a.X, a.Y); d < 3000 {
				parts = append(parts, pl.District, pl.Region)
			}
		}
	}
	if n.Bio != nil {
		addAddr(n.Bio.Address)
	}
	if n.Quick != nil {
		addAddr(n.Quick.Home)
	}
	if len(parts) == 0 && (n.LastPos[0] != 0 || n.LastPos[1] != 0) {
		if pl, d := nearestPlace(n.LastPos[0], n.LastPos[1]); d < 3000 {
			parts = append(parts, pl.District, pl.Region)
		}
	}
	return strings.Join(parts, " ")
}

func areaCodeFor(n NPC) string {
	switch visitorKind(n) {
	case "international":
		for {
			c := fmt.Sprintf("%d%d%d", 2+rand.Intn(8), rand.Intn(10), rand.Intn(10))
			if !onTheList(c) {
				return c
			}
		}
	case "tourist", "snowbird":
		return outOfStateUS[rand.Intn(len(outOfStateUS))]
	}
	area := areaOf(homeText(n))
	if area == "" {
		area = "Vice City"
	}
	a := leonidaAreas[area]
	if len(a.extra) > 0 && rand.Float64() < 0.3 {
		return a.extra[rand.Intn(len(a.extra))]
	}
	return a.primary
}

func formatPhone(d string) string {
	if len(d) != 10 {
		return d
	}
	return "(" + d[:3] + ") " + d[3:6] + "-" + d[6:]
}

var nonDigit = regexp.MustCompile(`\D`)

func phoneDigits(s string) string { return nonDigit.ReplaceAllString(s, "") }

func buildUsedNums() {
	if numsBuilt {
		return
	}
	numsBuilt = true
	for _, n := range allNPCs() {
		if d := phoneDigits(n.Phone); len(d) == 10 {
			usedNums[d] = n.Key
		}
	}
}

// phoneOf: their number, made the first time it's needed (once their home is known if it can be).
func phoneOf(idOrKey string) string {
	n := npcSnapshot(idOrKey)
	if n.Key == "" {
		if p, ok := personaByKey(idOrKey); ok {
			n = p
		} else {
			return ""
		}
	}
	if n.Phone != "" {
		return n.Phone
	}
	phoneMuN.Lock()
	buildUsedNums()
	code := areaCodeFor(n)
	var d string
	for {
		d = code + fmt.Sprintf("%d%02d", 2+rand.Intn(8), rand.Intn(100)) + fmt.Sprintf("%04d", rand.Intn(10000))
		if _, taken := usedNums[d]; !taken {
			break
		}
	}
	usedNums[d] = n.Key
	phoneMuN.Unlock()
	num := formatPhone(d)
	withNPC(n.Key, func(x *NPC) {
		if x.Phone == "" {
			x.Phone = num
		}
	})
	return num
}

// npcByPhone: whose number this is (any formatting; 7 digits match the local part).
func npcByPhone(text string) (NPC, bool) {
	d := phoneDigits(text)
	if len(d) == 11 && d[0] == '1' {
		d = d[1:]
	}
	if len(d) != 10 && len(d) != 7 {
		return NPC{}, false
	}
	for _, n := range allNPCs() {
		pd := phoneDigits(n.Phone)
		if pd == "" {
			continue
		}
		if pd == d || (len(d) == 7 && strings.HasSuffix(pd, d)) {
			return n, true
		}
	}
	return NPC{}, false
}

// learnNumbers: a and b now have each other's numbers.
func learnNumbers(a, b string) {
	na, nb := npcSnapshot(a), npcSnapshot(b)
	if na.Key == "" || nb.Key == "" || na.Key == nb.Key {
		return
	}
	phoneOf(na.Key)
	phoneOf(nb.Key)
	add := func(k, other string) {
		withNPC(k, func(x *NPC) {
			for _, o := range x.Numbers {
				if o == other {
					return
				}
			}
			x.Numbers = append(x.Numbers, other)
		})
	}
	add(na.Key, nb.Key)
	add(nb.Key, na.Key)
}

// numbersText: the numbers someone knows, for their prompt.
func numbersText(n NPC) string {
	var l []string
	if n.Key != "" {
		l = append(l, "Your own number: "+phoneOf(n.Key))
	}
	for _, k := range n.Numbers {
		if o, ok := personaOrNPC(k); ok && o.Phone != "" {
			l = append(l, o.Name+": "+o.Phone)
		}
	}
	return strings.Join(l, "; ")
}

func personaOrNPC(k string) (NPC, bool) {
	if p, ok := personaByKey(k); ok {
		return p, true
	}
	n := npcSnapshot(k)
	return n, n.Key != ""
}
