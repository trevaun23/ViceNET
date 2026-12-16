package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// 1.17: who talks how much, and who can even hear what.
//   posture:      what a person is really doing (leaning is not sitting), from the game's scenario name
//   familiarity:  how well two people know each other (0 stranger .. 1 close / out together)
//   chattiness:   how much someone talks here: social places a lot, indoors more, banks and offices little;
//                 staff at work far more than customers; guards and wardens little
//   isolated:     in a car with the windows up, or inside another building than where something happens: they
//                 don't hear chatter from out there (only real game events get through)

// postureOf: "leaning against something (the game's scenario: lean wall smoke)", "" when nothing special.
func postureOf(p Ped) string {
	sc := scenarioName(p.Scnt)
	l := strings.ToLower(sc)
	what := ""
	switch {
	case l == "" && p.Scen:
		what = "busy with something on the spot (standing; not sitting)"
	case l == "":
	case strings.Contains(l, "lean"):
		what = "leaning against something (standing, not sitting)"
	case strings.Contains(l, "lie") || strings.Contains(l, "lying") || strings.Contains(l, "sunbathe") || strings.Contains(l, "sleep"):
		what = "lying down"
	case strings.Contains(l, "sit") || strings.Contains(l, "seat") || strings.Contains(l, "bench") || strings.Contains(l, "chair") || strings.Contains(l, "stool") || strings.Contains(l, "couch"):
		what = "sitting"
	case strings.Contains(l, "kneel") || strings.Contains(l, "squat") || strings.Contains(l, "crouch"):
		what = "crouching"
	case strings.Contains(l, "smok"):
		what = "standing, smoking"
	case strings.Contains(l, "drink"):
		what = "standing, having a drink"
	case strings.Contains(l, "phone") || strings.Contains(l, "mobile") || strings.Contains(l, "text"):
		what = "standing, on the phone"
	case strings.Contains(l, "dance") || strings.Contains(l, "party"):
		what = "dancing"
	default:
		what = "standing, " + l
	}
	if what != "" && sc != "" {
		what += " (the game's activity: " + sc + ")"
	}
	return what
}

// selfNow: the speaker's own state for their prompt.
func selfNow(p Ped) string {
	var parts []string
	if po := postureOf(p); po != "" {
		parts = append(parts, po)
	}
	if st := pedState(p); st != "" && st != "going about their day" {
		parts = append(parts, st)
	}
	if cn := combatNote(p.ID); cn != "" { // (2.0.66) the fight they're in, or just had
		parts = append(parts, cn)
	}
	if p.Veh {
		if p.Open != nil && !*p.Open {
			parts = append(parts, "inside a vehicle with the windows up: you barely hear what's said outside")
		}
	} else if p.Int != nil && *p.Int > 0 {
		parts = append(parts, "indoors")
	}
	if len(parts) == 0 {
		return "standing"
	}
	return strings.Join(parts, "; ")
}

// familiarity: 0 (stranger) .. 1 (close, or out together right now). Enemies count as known (0.7).
func familiarity(a, b string) float64 {
	if a == "" || b == "" || a == b {
		return 0
	}
	if b == "player" || a == "player" {
		other := a
		if a == "player" {
			other = b
		}
		if p, ok := currentWorldPed(other); ok && (p.Follower || p.Guard) {
			return 1
		}
	} else if isTogether(a, b) {
		return 1
	}
	switch relationLevel(getRelation(a, b)) {
	case "close friend", "confidant", "partner":
		return 1
	case "friend":
		return 0.8
	case "enemy":
		return 0.7
	case "acquaintance":
		return 0.5
	case "met once":
		return 0.25
	}
	return 0
}

func currentWorldPed(id string) (Ped, bool) {
	s := currentWorld()
	if s == nil {
		return Ped{}, false
	}
	return s.ped(id)
}

// familiarityText: for the speaker's prompt.
func familiarityText(speaker, target string) string {
	if target == "" || target == "self" {
		return ""
	}
	r := getRelation(speaker, target)
	lv := relationLevel(r)
	f := familiarity(speaker, target)
	var b strings.Builder
	// (2.0.31) the relationship the phone shows (friend, close friend) decides it too: a friend whom the familiarity
	// score still rated "acquaintance" was cool and standoffish with the player
	warm := " You like them and it shows (in your own way, true to your personality): you're open and easy with them, " +
		"you take what they say in good faith, you go along with what they ask unless it truly goes against who you are, " +
		"and you don't hold them at arm's length or turn things down just to be difficult."
	switch {
	case lv == "close friend" || lv == "confidant" || f >= 1:
		b.WriteString("Close: you're tight with them. Talk freely." + warm)
	case lv == "friend" || f >= 0.8:
		b.WriteString("A friend. You share most of what's on your mind." + warm)
	case lv == "enemy":
		b.WriteString("Bad blood between you. Short, hostile, or nothing.")
	case f >= 0.5:
		b.WriteString("An acquaintance: friendly enough, you don't tell them your business.")
	case f > 0:
		b.WriteString("You've met once. Still mostly a stranger: keep it short and guarded.")
	default:
		b.WriteString("A stranger. You owe them nothing: short, guarded, nothing personal (your thought can say what you hold back).")
	}
	if r.Interactions > 0 {
		fmt.Fprintf(&b, " (%d times you've dealt with each other)", r.Interactions)
	}
	return b.String()
}

// placeKind: social, quiet, work-quiet (bank/office), or "" for an ordinary place, from the building nearby.
type pkKey struct {
	x, y int
	in   int64
}

var (
	pkMu    sync.Mutex
	pkCache = map[pkKey][2]string{}
	chMu    sync.Mutex
	chCache = map[string]chEntry{}
)

type chEntry struct {
	at       time.Time
	f        float64
	work, gd bool
}

// placeKind is cached per 8 m cell (the place data doesn't move).
func placeKind(x, y float64, interior int64) (kind, name string) {
	k := pkKey{int(math.Floor(x / 8)), int(math.Floor(y / 8)), interior}
	pkMu.Lock()
	if v, ok := pkCache[k]; ok {
		pkMu.Unlock()
		return v[0], v[1]
	}
	pkMu.Unlock()
	kind, name = placeKindRaw(x, y, interior)
	pkMu.Lock()
	if len(pkCache) > 20000 {
		pkCache = map[pkKey][2]string{}
	}
	pkCache[k] = [2]string{kind, name}
	pkMu.Unlock()
	return
}

// roleOf: (chattiness, at work, guard), cached a few seconds per person.
func roleOf(p Ped) chEntry {
	chMu.Lock()
	if e, ok := chCache[p.ID]; ok && time.Since(e.at) < 3*time.Second {
		chMu.Unlock()
		return e
	}
	chMu.Unlock()
	e := chEntry{at: time.Now(), gd: isGuardRaw(p)}
	e.work = !e.gd && atWorkRaw(p)
	e.f = chattinessRaw(p, e.work, e.gd)
	chMu.Lock()
	if len(chCache) > 2000 {
		chCache = map[string]chEntry{}
	}
	chCache[p.ID] = e
	chMu.Unlock()
	return e
}

func isGuard(p Ped) bool { return roleOf(p).gd }
func atWork(p Ped) bool  { return roleOf(p).work }
func chattiness(p Ped) float64 {
	if !C().PlaceChatter {
		return 1
	}
	return roleOf(p).f
}

func placeKindRaw(x, y float64, interior int64) (kind, name string) {
	l := nearestPlaces(x, y, 1, func(p Place) bool {
		return strings.Contains(p.Category, "Business") || strings.Contains(p.Category, "Food") || strings.Contains(p.Category, "Shop") ||
			strings.Contains(p.Category, "Entertainment") || strings.Contains(p.Category, "Service") || strings.Contains(p.Category, "Emergency") ||
			strings.Contains(p.Category, "Hotel")
	})
	if len(l) == 0 || math.Hypot(l[0].X-x, l[0].Y-y) > 35 {
		if interior != 0 {
			return "indoors", ""
		}
		return "", ""
	}
	p := l[0]
	s := strings.ToLower(p.Name + " " + p.Category)
	has := func(w ...string) bool {
		for _, x := range w {
			if strings.Contains(s, x) {
				return true
			}
		}
		return false
	}
	switch {
	case strings.Contains(p.Category, "Emergency"):
		return "quiet", p.Name
	case strings.Contains(p.Category, "Food") || strings.Contains(p.Category, "Entertainment"):
		if !has("museum", "library", "church") {
			return "social", p.Name
		}
		return "quiet", p.Name
	case has("bank", "atm", "credit union", "court", "library", "church", "chapel", "cathedral", "funeral", "hospital", "clinic", "police", "sheriff", "office", "insurance", "law ", "attorney", "dentist", "pharmacy", "museum", "post office", "dmv"):
		return "quiet", p.Name
	case has("bar", "club", "lounge", "pub", "tavern", "nightclub", "strip", "casino", "party", "beach", "pool", "restaurant", "diner", "cafe", "café", "coffee", "grill", "taco", "burger", "pizza", "food", "salon", "barber", "nail", "spa", "gym", "arcade", "bowling", "skate", "park", "pier", "boardwalk", "liquor", "tattoo", "laundromat", "mall", "market"):
		return "social", p.Name
	}
	if interior != 0 {
		return "indoors", p.Name
	}
	return "", p.Name
}

func pedModelName(p Ped) string {
	n := npcSnapshot(p.ID)
	if n.ModelName != "" {
		return strings.ToLower(n.ModelName)
	}
	return strings.ToLower(modelNameFor(p.MK))
}

// isGuardRaw: security guards, prison guards and wardens, bouncers on duty.
func isGuardRaw(p Ped) bool {
	m := pedModelName(p)
	o := strings.ToLower(npcSnapshot(p.ID).Occupation)
	for _, w := range []string{"security", "guard", "warden", "prisguard", "bouncer", "doorman"} {
		if strings.Contains(m, w) || strings.Contains(o, w) {
			return true
		}
	}
	return false
}

// atWork: a service/uniformed model (s_), or a worker scenario, at a business: staff, not a customer.
func atWorkRaw(p Ped) bool {
	if p.Veh {
		return false
	}
	m := pedModelName(p)
	sc := strings.ToLower(scenarioName(p.Scnt))
	staffModel := strings.HasPrefix(m, "s_") || strings.Contains(m, "shop") || strings.Contains(m, "waiter") || strings.Contains(m, "barman") || strings.Contains(m, "bartender") || strings.Contains(m, "chef") || strings.Contains(m, "clerk") || strings.Contains(m, "vendor") || strings.Contains(m, "valet")
	staffScen := strings.Contains(sc, "clipboard") || strings.Contains(sc, "vendor") || strings.Contains(sc, "bartend") || strings.Contains(sc, "clerk") || strings.Contains(sc, "janitor") || strings.Contains(sc, "maid") || strings.Contains(sc, "parking") || strings.Contains(sc, "work") || strings.Contains(sc, "shop") || strings.Contains(sc, "cashier") || strings.Contains(sc, "waiter") || strings.Contains(sc, "cook")
	if n := npcSnapshot(p.ID); n.Police {
		return false
	}
	if !(staffModel || staffScen) {
		return false
	}
	k, _ := placeKind(p.X, p.Y, intOf(p))
	return k != "" || staffScen
}

func intOf(p Ped) int64 {
	if p.Int != nil && *p.Int > 0 {
		return *p.Int
	}
	return 0
}

// chattinessRaw: how much this person talks here (1 = normal).
func chattinessRaw(p Ped, work, guard bool) float64 {
	f := 1.0
	kind, _ := placeKind(p.X, p.Y, intOf(p))
	switch kind {
	case "social":
		f = 3
	case "indoors":
		f = 1.7
	case "quiet":
		f = 0.35
	}
	if kind == "" && intOf(p) > 0 {
		f = 1.7
	}
	switch {
	case guard:
		f *= 0.3
	case work:
		f *= 2.2
	}
	if p.Follower || p.Guard {
		f *= 1.5
	}
	n := npcSnapshot(p.ID)
	if n.Police {
		f *= 0.7
	}
	// (2.0.13) what they're doing (dancing in the club: much chattier) and how social they are
	f *= postureChatter(p)
	f *= 1 + 0.15*float64(socialness(n))
	f *= drunkChatter(n.Key) // (2.0.13) Drunkness plugin
	return f
}

// placeMood: a line for the speaker's prompt about how people behave here.
func placeMood(p Ped) string {
	kind, name := placeKind(p.X, p.Y, intOf(p))
	where := ""
	if name != "" {
		where = " (" + name + ")"
	}
	var parts []string
	switch kind {
	case "social":
		parts = append(parts, "A social place"+where+": people here talk a lot, loud, to friends and strangers alike; banter, gossip, flirting, jokes.")
	case "quiet":
		parts = append(parts, "A quiet, formal place"+where+": people keep their voices down and keep it short and to the point.")
	case "indoors":
		parts = append(parts, "Indoors"+where+": people are closer together and chat more than out on the street.")
	}
	switch {
	case isGuard(p):
		parts = append(parts, "You're a guard on duty: few words, watchful, short orders and answers.")
	case atWork(p):
		parts = append(parts, "You're at work here: you talk to customers first (greet, serve, upsell, complain about the shift), you know the place and the regulars.")
	}
	return strings.Join(parts, " ")
}

// isolated: someone who can't hear what happens at (x,y,z) in interior `in`: in a car with the windows up, or in
// another building than that spot (or inside while it's outside, and the other way round).
func isolated(p Ped, x, y, z float64, in int64) bool {
	if p.Veh && !(p.Open != nil && *p.Open) && !p.Inpv {
		return true
	}
	pi := intOf(p)
	if p.Int == nil || *p.Int < 0 {
		return false // unknown: don't assume a wall
	}
	return pi != in
}

// isolatedFromPed: p can't hear q (car windows up, different interior). Both in the same car hear each other.
func isolatedFromPed(p, q Ped) bool {
	if p.Veh && q.Veh && pedDist(p, q) < 3 {
		return false
	}
	if q.Veh && !(q.Open != nil && *q.Open) && !q.Inpv {
		return true // the speaker is shut in a car
	}
	return isolated(p, q.X, q.Y, q.Z, intOf(q))
}

// placeChatterAround: how chatty the people around the player are on average (1 = normal).
func placeChatterAround(s *Snapshot) float64 {
	sum, n := 0.0, 0
	for _, p := range s.Peds {
		if p.Dead || !p.Human || s.distToPlayer(p) > nearbyR() {
			continue
		}
		sum += chattiness(p)
		n++
	}
	if n == 0 {
		return 1
	}
	f := sum / float64(n)
	return math.Max(0.4, math.Min(3, f))
}

// nearestCar: the closest vehicle to p within r: occupied=true wants someone driving it (a carjacking), false an
// empty one (not the player's, not moving).
func nearestCar(s *Snapshot, p Ped, occupied bool, r float64) (VehInfo, bool) {
	best, bd := VehInfo{}, r
	for _, v := range s.Vehs {
		if v.ID == "" || v.Mine {
			continue
		}
		if occupied {
			if v.Driver == "" || v.Driver == p.ID || v.Speed > 6 {
				continue
			}
			if d, ok := s.ped(v.Driver); ok && (d.Prot || d.PC != 0 || d.Follower || d.Guard) {
				continue
			}
		} else if v.Driver != "" || v.Pax > 0 || v.Speed > 1 {
			continue
		}
		if d := math.Hypot(v.X-p.X, v.Y-p.Y); d < bd {
			best, bd = v, d
		}
	}
	return best, best.ID != ""
}
