package main

// (2.2.2) The API for people's lives: their day, home and work, tourists and their hotel rooms, the moments they
// get home or set off for work, a day put on hold for a visit at home, and the bonds that make households
// (family, partners, roommates). Plus read access to what 2.1.47-2.2.1 added: moods, companions, employees,
// business visits, IntelEngine stories, nemeses, outfits and guns.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- who

// apiPerson: a person by entity id, record key, ViceNet ID (vn-0007), UUID or name.
func apiPerson(id string) (NPC, bool) {
	id = strings.TrimSpace(id)
	if id == "" || id == "player" {
		return NPC{}, false
	}
	for _, n := range personas() {
		if n.ID == id || n.Key == id || (n.VNID != "" && n.VNID == id) || (n.UUID != "" && n.UUID == id) {
			return n, true
		}
	}
	if n, err := personaFor(id); err == nil && n.Key != "" {
		return n, true
	}
	if s := currentWorld(); s != nil {
		if _, ok := s.ped(id); ok {
			getNPC(id)
			if n := npcSnapshot(id); n.Key != "" {
				return n, true
			}
		}
	}
	return NPC{}, false
}

func personRef(n NPC) map[string]any {
	return map[string]any{"key": n.Key, "vn_id": n.VNID, "uuid": n.UUID, "name": n.Name, "entity": n.ID}
}

// ---------------------------------------------------------------- schedule override (a day on hold)

// SchedOverride: where they are instead of their usual day, until a game time (then their day goes on).
type SchedOverride struct {
	Category     string     `json:"category"` // home | work | relax | errands | visit
	LocationName string     `json:"locationName"`
	Coords       [3]float64 `json:"locationCoords"`
	Until        time.Time  `json:"until"` // game time
	Reason       string     `json:"reason,omitempty"`
	By           string     `json:"by,omitempty"` // the mod that set it
	Set          time.Time  `json:"set"`          // real time
}

// overrideNow: their day on hold right now (nil = their usual day). Run out: nil.
func overrideNow(n NPC) *SchedOverride {
	o := n.SchedOverride
	if o == nil {
		return nil
	}
	if now, ok := gameNowT(); ok && !o.Until.IsZero() && !now.Before(o.Until) {
		return nil
	}
	return o
}

func (o *SchedOverride) item() ScheduleItem {
	return ScheduleItem{Category: o.Category, LocationName: o.LocationName, LocationCoords: o.Coords, Days: "daily"}
}

// placeFor: "home", "work", a place name or {x,y,z} -> name and coordinates for them.
func placeFor(n NPC, where string, x, y, z float64) (string, [3]float64, error) {
	if x != 0 || y != 0 {
		return firstNonEmpty(where, fmt.Sprintf("%.0f, %.0f", x, y)), [3]float64{x, y, z}, nil
	}
	switch strings.ToLower(strings.TrimSpace(where)) {
	case "", "home":
		if h := homeOf(n); h != nil {
			return "home (" + h.Text + ")", [3]float64{h.X, h.Y, h.Z}, nil
		}
		return "", [3]float64{}, errors.New("they have no home on record")
	case "work", "workplace":
		if w, ok := workplaceOf(n); ok {
			return w.LocationName, w.LocationCoords, nil
		}
		return "", [3]float64{}, errors.New("they have no workplace on record")
	}
	if pl, ok := resolvePlace(where, ""); ok {
		return pl.Name, [3]float64{pl.X, pl.Y, pl.Z}, nil
	}
	return "", [3]float64{}, errors.New("no place called " + where)
}

func workplaceOf(n NPC) (ScheduleItem, bool) {
	for _, it := range scheduleOf(n) {
		if it.Category == "work" && it.LocationName != "" {
			return it, true
		}
	}
	return ScheduleItem{}, false
}

func setOverride(n NPC, category, where string, x, y, z float64, minutes float64, until, reason, mod string) (*SchedOverride, error) {
	name, c, err := placeFor(n, where, x, y, z)
	if err != nil {
		return nil, err
	}
	now, ok := gameNowT()
	if !ok {
		return nil, errors.New("the game isn't connected")
	}
	end := now.Add(time.Duration(minutes * float64(time.Minute)))
	if strings.TrimSpace(until) != "" {
		t, ok := parseWhen("at "+strings.TrimPrefix(strings.TrimSpace(until), "at "), now)
		if !ok {
			t, ok = parseWhen(until, now)
		}
		if !ok {
			return nil, errors.New("until: a later game time (\"22:00\", \"in 2 hours\")")
		}
		end = t
	}
	if !end.After(now) {
		end = now.Add(time.Hour)
	}
	o := &SchedOverride{Category: firstNonEmpty(category, "home"), LocationName: name, Coords: c, Until: end, Reason: reason, By: mod, Set: time.Now()}
	withNPC(n.Key, func(x *NPC) { x.SchedOverride = o })
	saveNPCStore()
	emitEvent("npc_schedule_override", map[string]any{"vn_id": n.VNID, "key": n.Key, "category": o.Category, "place": name, "until": whenText(end), "reason": reason},
		n.Key, "", EmitOpts{Text: fmt.Sprintf("%s's day is on hold: %s at %s until %s (%s)", n.Name, o.Category, name, whenText(end), firstNonEmpty(reason, "a mod")), Importance: 2})
	routineCheck(n.Key) // the move (getting home, leaving work) is said now
	return o, nil
}

func resumeSchedule(n NPC, why string) bool {
	had := false
	withNPC(n.Key, func(x *NPC) {
		had = x.SchedOverride != nil
		x.SchedOverride = nil
	})
	if !had {
		return false
	}
	saveNPCStore()
	emitEvent("npc_schedule_resumed", map[string]any{"vn_id": n.VNID, "key": n.Key, "why": why}, n.Key, "",
		EmitOpts{Text: n.Name + "'s usual day goes on (" + why + ")", Importance: 2})
	routineCheck(n.Key)
	return true
}

// ---------------------------------------------------------------- routine: getting home, leaving for work

type routineState struct {
	cat, place string
	x, y       float64
	at         time.Time
	arriveAt   time.Time // when they're there (the trip, by schedule)
	arrived    bool
}

var (
	routineMu sync.Mutex
	routines  = map[string]*routineState{}
)

// routineLoop: every 10 s, each person ViceNet keeps (a ViceNet ID) is checked against their day (or the day on
// hold): a new part of the day is them setting off (npc_left_home, npc_left_for_work, npc_schedule_changed) and,
// once there, arriving (npc_arrived_home, npc_arrived_at_work). There = in the game within 40 m of the place, or
// the trip's time by car (distance at 12 m/s, at least 20 s) for someone not in the world. The first look at
// someone only learns where they are (no event).
func routineLoop() {
	for {
		time.Sleep(10 * time.Second)
		func() {
			defer func() { recover() }()
			if !isConnected() {
				return
			}
			for _, n := range personas() {
				if n.VNID != "" && !n.Deceased {
					routineStep(n, false)
				}
			}
		}()
	}
}

func routineCheck(key string) {
	if n, ok := personaByKey(key); ok {
		routineStep(n, true)
	}
}

func routineStep(n NPC, force bool) {
	s := currentWorld()
	if s == nil || n.Following || n.Guard {
		return
	}
	var cur ScheduleItem
	if o := overrideNow(n); o != nil {
		cur = o.item()
	} else {
		if n.SchedOverride != nil { // ran out
			go resumeSchedule(n, "the time it was on hold for is up")
		}
		var ok bool
		if cur, ok = scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); !ok {
			return
		}
	}
	x, y := cur.LocationCoords[0], cur.LocationCoords[1]
	if cur.Category == "home" || (x == 0 && y == 0) {
		if h := homeOf(n); h != nil && cur.Category == "home" {
			x, y = h.X, h.Y
		}
	}
	place := firstNonEmpty(cur.LocationName, cur.Category)
	if cur.Category == "home" {
		if h := homeOf(n); h != nil {
			place = h.Text
		}
	}
	routineMu.Lock()
	st := routines[n.Key]
	if st == nil {
		routines[n.Key] = &routineState{cat: cur.Category, place: place, x: x, y: y, at: time.Now(), arrived: true}
		routineMu.Unlock()
		return
	}
	changed := st.cat != cur.Category || st.place != place
	var from routineState
	if changed {
		from = *st
		fx, fy := st.x, st.y
		if e, ok := s.ped(n.ID); ok {
			fx, fy = e.X, e.Y
		}
		trip := time.Duration(math.Max(20, math.Hypot(x-fx, y-fy)/12)) * time.Second
		*st = routineState{cat: cur.Category, place: place, x: x, y: y, at: time.Now(), arriveAt: time.Now().Add(trip)}
	}
	arrive := false
	by := "schedule"
	if !st.arrived {
		if p, ok := s.ped(n.ID); ok && (x != 0 || y != 0) {
			if math.Hypot(p.X-x, p.Y-y) < 40 {
				arrive, by = true, "seen"
			} else if time.Now().After(st.arriveAt.Add(10 * time.Minute)) {
				arrive = true // in the game but never got there: said anyway, so a mod waiting on it isn't left hanging
			}
		} else if time.Now().After(st.arriveAt) {
			arrive = true
		}
		if arrive {
			st.arrived = true
		}
	}
	cat := st.cat
	routineMu.Unlock()
	data := func() map[string]any {
		return map[string]any{"vn_id": n.VNID, "key": n.Key, "name": n.Name, "category": cur.Category, "place": place, "x": x, "y": y,
			"from": from.cat, "from_place": from.place, "on_hold": n.SchedOverride != nil}
	}
	if changed {
		emitEvent("npc_schedule_changed", data(), n.Key, "", EmitOpts{Text: fmt.Sprintf("%s: %s -> %s (%s)", n.Name, firstNonEmpty(from.cat, "?"), cur.Category, place), Importance: 1})
		if from.cat == "home" {
			emitEvent("npc_left_home", data(), n.Key, "", EmitOpts{Text: n.Name + " left home for " + place, Importance: 1})
		}
		if cur.Category == "work" {
			emitEvent("npc_left_for_work", data(), n.Key, "", EmitOpts{Text: n.Name + " set off for work at " + place, Importance: 2})
		}
	}
	if arrive {
		d := data()
		d["by"] = by
		switch cat {
		case "home":
			emitEvent("npc_arrived_home", d, n.Key, "", EmitOpts{Text: n.Name + " got home (" + place + ")", Importance: 2})
		case "work":
			emitEvent("npc_arrived_at_work", d, n.Key, "", EmitOpts{Text: n.Name + " got to work at " + place, Importance: 2})
		default:
			emitEvent("npc_arrived", d, n.Key, "", EmitOpts{Text: n.Name + " got to " + place, Importance: 1})
		}
	}
	_ = force
}

// ---------------------------------------------------------------- tourists and hotel rooms

var roomRe = regexp.MustCompile(`(?i)\b(room|rm\.?|suite|unit)\s*#?\s*([0-9]{1,4}[a-z]?)\b`)

func stayOf(n NPC) map[string]any {
	h := homeOf(n)
	kind := visitorKind(n)
	out := map[string]any{"person": personRef(n), "tourist": kind != "" || (h != nil && h.Visitor), "visitor_kind": kind}
	if h != nil {
		out["hometown"] = h.Hometown
		out["staying_at"] = h
		if m := roomRe.FindStringSubmatch(h.Text); m != nil {
			out["room"] = m[2]
		}
		out["hotel"] = firstNonEmpty(h.Building, "")
	}
	return out
}

func isHotel(p Place) bool {
	c := strings.ToLower(p.Category)
	return strings.Contains(c, "hotel") || strings.Contains(c, "motel") || strings.Contains(c, "lodging")
}

// ---------------------------------------------------------------- bonds and households

// Bond: what two people are to each other for good: family, partners, roommates... (both directions).
type Bond struct {
	A     string    `json:"a"` // record keys
	B     string    `json:"b"`
	Kind  string    `json:"kind"`  // spouse | partner | parent | child | sibling | family | roommate | household | friend | coworker | ex | other
	Label string    `json:"label"` // in words, A to B: "her younger brother"
	Note  string    `json:"note,omitempty"`
	By    string    `json:"by,omitempty"`
	Since time.Time `json:"since"`
}

// Household: people who live together, at one home.
type Household struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"` // family | couple | roommates | household
	Members []string  `json:"members"`
	Home    *Address  `json:"home,omitempty"`
	By      string    `json:"by,omitempty"`
	Created time.Time `json:"created"`
}

type bondFile struct {
	Bonds      []*Bond      `json:"bonds"`
	Households []*Household `json:"households"`
	Next       int          `json:"next"`
}

var (
	bondMu    sync.Mutex
	bondData  bondFile
	bondChain string
)

var bondKinds = map[string]string{"spouse": "spouse", "wife": "spouse", "husband": "spouse", "partner": "partner", "girlfriend": "partner",
	"boyfriend": "partner", "parent": "parent", "mother": "parent", "father": "parent", "mom": "parent", "dad": "parent", "child": "child",
	"son": "child", "daughter": "child", "sibling": "sibling", "brother": "sibling", "sister": "sibling", "family": "family",
	"cousin": "family", "aunt": "family", "uncle": "family", "roommate": "roommate", "flatmate": "roommate", "household": "household",
	"friend": "friend", "coworker": "coworker", "colleague": "coworker", "ex": "ex", "other": "other"}

// the other side of a bond: a parent's child is their child's parent
var bondMirror = map[string]string{"parent": "child", "child": "parent"}

func bondPath() string { return filepath.Join(chainDir(), "bonds.json") }

func bondLoadLocked() {
	if bondChain == chainDir() {
		return
	}
	bondChain = chainDir()
	bondData = bondFile{}
	if b, err := os.ReadFile(bondPath()); err == nil {
		_ = json.Unmarshal(b, &bondData)
	}
}

func bondSaveLocked() {
	b, _ := json.MarshalIndent(bondData, "", "  ")
	_ = os.MkdirAll(filepath.Dir(bondPath()), 0o755)
	_ = os.WriteFile(bondPath(), b, 0o644)
}

func setBond(a, b NPC, kind, label, note, mod string) (*Bond, error) {
	k, ok := bondKinds[strings.ToLower(strings.TrimSpace(kind))]
	if !ok {
		return nil, errors.New("kind: spouse, partner, parent, child, sibling, family, roommate, household, friend, coworker, ex or other")
	}
	if a.Key == b.Key {
		return nil, errors.New("two different people")
	}
	bondMu.Lock()
	bondLoadLocked()
	var out *Bond
	for _, x := range bondData.Bonds {
		if x.A == a.Key && x.B == b.Key && x.Kind == k {
			x.Label, x.Note = firstNonEmpty(label, x.Label), firstNonEmpty(note, x.Note)
			out = x
		}
	}
	if out == nil {
		out = &Bond{A: a.Key, B: b.Key, Kind: k, Label: label, Note: note, By: mod, Since: time.Now()}
		bondData.Bonds = append(bondData.Bonds, out)
		// both directions: B's side of it
		mk := k
		if m, ok := bondMirror[k]; ok {
			mk = m
		}
		dup := false
		for _, x := range bondData.Bonds {
			dup = dup || (x.A == b.Key && x.B == a.Key && x.Kind == mk)
		}
		if !dup {
			bondData.Bonds = append(bondData.Bonds, &Bond{A: b.Key, B: a.Key, Kind: mk, Note: note, By: mod, Since: time.Now()})
		}
	}
	bondSaveLocked()
	bondMu.Unlock()
	bumpRelation(a.Key, b.Key, 3, 20, "bond: "+k) // people this close know each other well
	emitEvent("npc_bond_set", map[string]any{"a": a.Key, "b": b.Key, "kind": k, "label": label}, a.Key, b.Key,
		EmitOpts{Text: fmt.Sprintf("%s and %s: %s", a.Name, b.Name, firstNonEmpty(label, k)), Importance: 1})
	return out, nil
}

func removeBond(a, b, kind string) int {
	bondMu.Lock()
	defer bondMu.Unlock()
	bondLoadLocked()
	n := 0
	var keep []*Bond
	for _, x := range bondData.Bonds {
		if ((x.A == a && x.B == b) || (x.A == b && x.B == a)) && (kind == "" || x.Kind == kind || bondMirror[x.Kind] == kind) {
			n++
			continue
		}
		keep = append(keep, x)
	}
	bondData.Bonds = keep
	bondSaveLocked()
	return n
}

func bondsOf(key string) []*Bond {
	bondMu.Lock()
	defer bondMu.Unlock()
	bondLoadLocked()
	var out []*Bond
	for _, x := range bondData.Bonds {
		if key == "" || x.A == key {
			c := *x
			out = append(out, &c)
		}
	}
	return out
}

// bondBetween: what b is to a ("" = nothing on record).
func bondBetween(a, b string) string {
	ka, kb := relKey(a), relKey(b)
	if ka == "" || kb == "" {
		return ""
	}
	for _, x := range bondsOf(ka) {
		if x.B == kb {
			return x.Kind
		}
	}
	return ""
}

func householdOf(key string) *Household {
	bondMu.Lock()
	defer bondMu.Unlock()
	bondLoadLocked()
	for _, h := range bondData.Households {
		for _, m := range h.Members {
			if m == key {
				c := *h
				return &c
			}
		}
	}
	return nil
}

// moveIn: their home becomes the household's (the one they had is kept, as when the player sets a home).
func moveIn(key string, home *Address) {
	if home == nil {
		return
	}
	withNPC(key, func(n *NPC) {
		cur := homeOf(*n)
		if n.HomeOrig == nil && cur != nil {
			c := *cur
			n.HomeOrig = &c
		}
		a := *home
		if n.Bio != nil {
			n.Bio.Address = &a
		} else if n.Quick != nil {
			n.Quick.Home = &a
		} else {
			n.Quick = &QuickBio{Home: &a}
		}
	})
}

// bondNote: in their prompt: their people, by name and what they are to them, and who they live with.
func bondNote(id string) []string {
	k := relKey(id)
	if k == "" {
		return nil
	}
	var parts []string
	for _, b := range bondsOf(k) {
		o, ok := personaByKey(b.B)
		if !ok {
			continue
		}
		parts = append(parts, o.Name+" ("+firstNonEmpty(b.Label, "your "+b.Kind)+")")
	}
	var out []string
	if len(parts) > 0 {
		out = append(out, "Your people: "+strings.Join(parts, ", ")+". You know them well.")
	}
	if h := householdOf(k); h != nil && len(h.Members) > 1 {
		var others []string
		for _, m := range h.Members {
			if m != k {
				if o, ok := personaByKey(m); ok {
					others = append(others, o.Name)
				}
			}
		}
		if len(others) > 0 {
			where := ""
			if h.Home != nil {
				where = " at " + h.Home.Text
			}
			out = append(out, fmt.Sprintf("You live with %s%s (%s).", strings.Join(others, ", "), where, firstNonEmpty(h.Name, h.Kind)))
		}
	}
	return out
}

// ---------------------------------------------------------------- the endpoints

func apiLife(h func(string, func(http.ResponseWriter, *http.Request))) {
	modOf := func(r *http.Request, body string) string { return firstNonEmpty(body, r.Header.Get("X-ViceNet-Mod")) }
	person := func(w http.ResponseWriter, id string) (NPC, bool) {
		n, ok := apiPerson(id)
		if !ok {
			fail(w, 404, "no such person: "+id)
		}
		return n, ok
	}

	// ---- schedule, home, work
	h("GET /api/v1/actors/{id}/schedule", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		out := map[string]any{"person": personRef(n), "schedule": scheduleOf(n), "home": homeOf(n), "on_hold": overrideNow(n)}
		if wp, ok := workplaceOf(n); ok {
			out["workplace"] = map[string]any{"name": wp.LocationName, "x": wp.LocationCoords[0], "y": wp.LocationCoords[1], "z": wp.LocationCoords[2]}
		}
		if s := currentWorld(); s != nil {
			if o := overrideNow(n); o != nil {
				out["now"] = o.item()
			} else if it, ok := scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); ok {
				out["now"] = it
			}
		}
		ok2(w, out)
	})
	h("POST /api/v1/actors/{id}/schedule", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		var in struct {
			Schedule []struct {
				StartTime    any        `json:"startTime"`
				Category     string     `json:"category"`
				LocationName string     `json:"locationName"`
				Location     string     `json:"location"`
				Coords       [3]float64 `json:"locationCoords"`
				Days         string     `json:"days"`
			} `json:"schedule"`
		}
		if readJSON(r, &in) != nil || len(in.Schedule) == 0 {
			fail(w, 400, `{"schedule": [{"startTime": 8.5 or "08:30", "category": "work|home|relax|errands", "location": "a place name, home or work", "days": "daily|weekdays|weekends"}]}`)
			return
		}
		var items []ScheduleItem
		for i, it := range in.Schedule {
			st, err := hourOf(it.StartTime)
			if err != nil {
				fail(w, 400, fmt.Sprintf("schedule[%d].startTime: %v", i, err))
				return
			}
			cat := strings.ToLower(strings.TrimSpace(it.Category))
			if cat != "work" && cat != "home" && cat != "relax" && cat != "errands" {
				fail(w, 400, fmt.Sprintf("schedule[%d].category: work, home, relax or errands", i))
				return
			}
			days := firstNonEmpty(strings.ToLower(it.Days), "daily")
			if days != "daily" && days != "weekdays" && days != "weekends" {
				fail(w, 400, fmt.Sprintf("schedule[%d].days: daily, weekdays or weekends", i))
				return
			}
			si := ScheduleItem{StartTime: st, Category: cat, Days: days}
			if cat != "home" {
				name, c, err := placeFor(n, firstNonEmpty(it.Location, it.LocationName), it.Coords[0], it.Coords[1], it.Coords[2])
				if err != nil {
					fail(w, 400, fmt.Sprintf("schedule[%d].location: %v", i, err))
					return
				}
				si.LocationName, si.LocationCoords = name, c
			}
			items = append(items, si)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].StartTime < items[j].StartTime })
		withNPC(n.Key, func(x *NPC) {
			if !x.WorkSet {
				x.WorkOrig, x.WorkSet = append([]ScheduleItem{}, scheduleOf(*x)...), true
			}
			setSchedule(x, items)
		})
		saveNPCStore()
		addMemory(n.Key, "Your daily routine changed: "+scheduleSummary(items)+".")
		routineCheck(n.Key)
		ok2(w, map[string]any{"person": personRef(n), "schedule": items})
	})
	h("POST /api/v1/actors/{id}/home", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		var in struct {
			Text, Kind, Place, District string
			X, Y, Z                     float64
			Here, Reset                 bool
		}
		_ = readJSON(r, &in)
		switch {
		case in.Reset:
			msg, err := resetHome(n.Key)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			ok2(w, map[string]any{"result": msg, "home": homeOf(npcSnapshot(n.Key))})
			return
		case in.Here:
			msg, err := setHomeHere(n.Key, in.Text)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			ok2(w, map[string]any{"result": msg, "home": homeOf(npcSnapshot(n.Key))})
			return
		}
		a := &Address{Text: in.Text, Kind: firstNonEmpty(in.Kind, "set by a mod"), X: in.X, Y: in.Y, Z: in.Z, District: in.District}
		if in.Place != "" {
			pl, ok := resolvePlace(in.Place, "")
			if !ok {
				fail(w, 400, "no place called "+in.Place)
				return
			}
			a.X, a.Y, a.Z, a.Building = pl.X, pl.Y, pl.Z, pl.Name
			a.Text = firstNonEmpty(in.Text, pl.Name)
		}
		if a.X == 0 && a.Y == 0 {
			fail(w, 400, `{"text": "Apt 4B, ...", "x":..,"y":..,"z":..} or {"place": "a place name"} or {"here": true} or {"reset": true}`)
			return
		}
		if a.District == "" {
			a.District = districtAt(a.X, a.Y)
		}
		if a.Text == "" {
			a.Text = placeShort(a.X, a.Y)
		}
		moveIn(n.Key, a)
		saveNPCStore()
		addMemory(n.Key, "You live at "+a.Text+" now.")
		routineCheck(n.Key)
		ok2(w, map[string]any{"person": personRef(n), "home": a})
	})
	h("POST /api/v1/actors/{id}/workplace", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		var in struct {
			Place, Name, Days string
			X, Y, Z           float64
			Start, End        any
			Here, Reset       bool
		}
		_ = readJSON(r, &in)
		if in.Reset {
			msg, err := resetWork(n.Key)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			ok2(w, map[string]any{"result": msg, "schedule": scheduleOf(npcSnapshot(n.Key))})
			return
		}
		if in.Here {
			msg, err := setWorkHere(n.Key, in.Name)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			ok2(w, map[string]any{"result": msg, "schedule": scheduleOf(npcSnapshot(n.Key))})
			return
		}
		name, c, err := placeFor(n, firstNonEmpty(in.Place, in.Name), in.X, in.Y, in.Z)
		if err != nil || strings.EqualFold(in.Place, "home") {
			fail(w, 400, `{"place": "a place name"} or {"name": "...", "x":..,"y":..,"z":..}, optional "start": 9, "end": 17, "days": "weekdays"; or {"here": true} / {"reset": true}`)
			return
		}
		if in.Name != "" && in.Place != "" {
			name = in.Name
		}
		start, end := 9.0, 17.0
		if in.Start != nil {
			if start, err = hourOf(in.Start); err != nil {
				fail(w, 400, "start: "+err.Error())
				return
			}
		}
		if in.End != nil {
			if end, err = hourOf(in.End); err != nil {
				fail(w, 400, "end: "+err.Error())
				return
			}
		}
		days := firstNonEmpty(in.Days, "weekdays")
		withNPC(n.Key, func(x *NPC) {
			if !x.WorkSet {
				x.WorkOrig, x.WorkSet = append([]ScheduleItem{}, scheduleOf(*x)...), true
			}
			var out []ScheduleItem
			for _, it := range scheduleOf(*x) {
				if it.Category != "work" && !(it.Days == days && (math.Abs(it.StartTime-start) < 0.01 || math.Abs(it.StartTime-end) < 0.01)) {
					out = append(out, it)
				}
			}
			out = append(out, ScheduleItem{StartTime: start, Category: "work", LocationName: name, LocationCoords: c, Days: days},
				ScheduleItem{StartTime: end, Category: "home", Days: days})
			sort.Slice(out, func(i, j int) bool { return out[i].StartTime < out[j].StartTime })
			setSchedule(x, out)
		})
		saveNPCStore()
		addMemory(n.Key, fmt.Sprintf("You work at %s now, %s to %s (%s).", name, hhmm(start), hhmm(end), days))
		routineCheck(n.Key)
		ok2(w, map[string]any{"person": personRef(n), "workplace": map[string]any{"name": name, "x": c[0], "y": c[1], "z": c[2]}, "schedule": scheduleOf(npcSnapshot(n.Key))})
	})

	// ---- a day on hold (a visit at home)
	h("POST /api/v1/actors/{id}/schedule/override", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		var in struct {
			Category, Location, Until, Reason, Mod string
			X, Y, Z, Minutes                       float64
		}
		_ = readJSON(r, &in)
		if in.Minutes <= 0 && in.Until == "" {
			in.Minutes = 60
		}
		o, err := setOverride(n, in.Category, in.Location, in.X, in.Y, in.Z, in.Minutes, in.Until, in.Reason, modOf(r, in.Mod))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok2(w, map[string]any{"person": personRef(n), "on_hold": o})
	})
	h("POST /api/v1/actors/{id}/home-visit", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		var in struct {
			Until, Reason, Mod, Who string
			Minutes                 float64
		}
		_ = readJSON(r, &in)
		if in.Minutes <= 0 && in.Until == "" {
			in.Minutes = 90
		}
		reason := firstNonEmpty(in.Reason, "a visit at home")
		if in.Who != "" {
			reason = firstNonEmpty(in.Reason, in.Who+" is coming over")
		}
		o, err := setOverride(n, "home", "home", 0, 0, 0, in.Minutes, in.Until, reason, modOf(r, in.Mod))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		addMemory(n.Key, "You're staying home for a while: "+reason+".")
		ok2(w, map[string]any{"person": personRef(n), "on_hold": o})
	})
	h("POST /api/v1/actors/{id}/schedule/resume", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		ok2(w, map[string]any{"resumed": resumeSchedule(n, "resumed by a mod")})
	})

	// ---- tourists, hotels
	h("GET /api/v1/actors/{id}/stay", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		ok2(w, stayOf(n))
	})
	h("POST /api/v1/actors/{id}/stay", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		var in struct{ Hotel, Room, Hometown string }
		if readJSON(r, &in) != nil || (in.Hotel == "" && in.Room == "" && in.Hometown == "") {
			fail(w, 400, `{"hotel": "a hotel or motel by name", "room": "214", "hometown": "Columbus, Ohio"} (any of them)`)
			return
		}
		cur := homeOf(n)
		a := &Address{Visitor: true, Kind: "hotel"}
		if cur != nil {
			c := *cur
			a = &c
			a.Visitor = true
		}
		if in.Hotel != "" {
			pl, ok := resolvePlace(in.Hotel, "")
			if !ok {
				fail(w, 400, "no place called "+in.Hotel)
				return
			}
			a.Building, a.X, a.Y, a.Z, a.District, a.Text = pl.Name, pl.X, pl.Y, pl.Z, pl.District, pl.Name
			a.Kind = "hotel"
		}
		if in.Room != "" {
			a.Text = strings.TrimSpace(roomRe.ReplaceAllString(a.Text, ""))
			a.Text = strings.Trim(a.Text, ", ")
			a.Text = "Room " + strings.TrimPrefix(strings.TrimPrefix(in.Room, "Room "), "room ") + ", " + firstNonEmpty(a.Text, a.Building)
		}
		if in.Hometown != "" {
			a.Hometown = in.Hometown
		}
		moveIn(n.Key, a)
		saveNPCStore()
		addMemory(n.Key, "You're staying at "+a.Text+" while you're in Vice City.")
		ok2(w, stayOf(npcSnapshot(n.Key)))
	})
	h("GET /api/v1/tourists", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, n := range personas() {
			if st := stayOf(n); st["tourist"] == true {
				out = append(out, st)
			}
		}
		ok2(w, out)
	})
	h("GET /api/v1/hotels", func(w http.ResponseWriter, r *http.Request) {
		guests := map[string][]map[string]any{}
		for _, n := range personas() {
			if hm := homeOf(n); hm != nil && hm.Building != "" {
				st := stayOf(n)
				guests[strings.ToLower(hm.Building)] = append(guests[strings.ToLower(hm.Building)], map[string]any{"person": personRef(n), "room": st["room"], "tourist": st["tourist"]})
			}
		}
		var out []map[string]any
		seen := map[string]bool{}
		for _, p := range places {
			if !isHotel(p) || seen[p.Name] {
				continue
			}
			seen[p.Name] = true
			g := guests[strings.ToLower(p.Name)]
			if r.URL.Query().Get("occupied") == "1" && len(g) == 0 {
				continue
			}
			out = append(out, map[string]any{"name": p.Name, "district": p.District, "category": p.Category, "x": p.X, "y": p.Y, "z": p.Z, "guests": g})
		}
		ok2(w, out)
	})

	// ---- bonds, households
	h("GET /api/v1/bonds", func(w http.ResponseWriter, r *http.Request) {
		key := ""
		if a := r.URL.Query().Get("actor"); a != "" {
			n, ok := person(w, a)
			if !ok {
				return
			}
			key = n.Key
		}
		ok2(w, bondsOf(key))
	})
	h("POST /api/v1/bonds", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ A, B, Kind, Label, Note, Mod string }
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		a, ok := person(w, in.A)
		if !ok {
			return
		}
		b, ok := person(w, in.B)
		if !ok {
			return
		}
		bd, err := setBond(a, b, in.Kind, in.Label, in.Note, modOf(r, in.Mod))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok2(w, bd)
	})
	h("DELETE /api/v1/bonds", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a, ok := person(w, q.Get("a"))
		if !ok {
			return
		}
		b, ok := person(w, q.Get("b"))
		if !ok {
			return
		}
		ok2(w, map[string]any{"removed": removeBond(a.Key, b.Key, bondKinds[strings.ToLower(q.Get("kind"))])})
	})
	h("GET /api/v1/households", func(w http.ResponseWriter, r *http.Request) {
		bondMu.Lock()
		bondLoadLocked()
		out := append([]*Household{}, bondData.Households...)
		bondMu.Unlock()
		ok2(w, out)
	})
	h("GET /api/v1/households/{hid}", func(w http.ResponseWriter, r *http.Request) {
		bondMu.Lock()
		bondLoadLocked()
		var hh *Household
		for _, x := range bondData.Households {
			if x.ID == r.PathValue("hid") {
				c := *x
				hh = &c
			}
		}
		bondMu.Unlock()
		if hh == nil {
			fail(w, 404, "no such household")
			return
		}
		var members []map[string]any
		for _, m := range hh.Members {
			if n, ok := personaByKey(m); ok {
				members = append(members, map[string]any{"person": personRef(n), "bonds": bondsOf(m)})
			}
		}
		ok2(w, map[string]any{"household": hh, "members": members})
	})
	h("POST /api/v1/households", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Kind    string   `json:"kind"`
			HomeOf  string   `json:"home_of"`
			Mod     string   `json:"mod"`
			Members []string `json:"members"`
			Home    *Address `json:"home"`
			Bonds   *bool    `json:"bonds"`
		}
		if readJSON(r, &in) != nil || (len(in.Members) == 0 && in.ID == "") {
			fail(w, 400, `{"name": "the Reyes family", "kind": "family|couple|roommates|household", "members": [ids], "home_of": one member (their home becomes everyone's) or "home": {address}}`)
			return
		}
		var ms []NPC
		for _, m := range in.Members {
			n, ok := person(w, m)
			if !ok {
				return
			}
			ms = append(ms, n)
		}
		kind := firstNonEmpty(strings.ToLower(in.Kind), "household")
		home := in.Home
		if in.HomeOf != "" {
			hn, ok := person(w, in.HomeOf)
			if !ok {
				return
			}
			home = homeOf(hn)
			if home == nil {
				fail(w, 400, hn.Name+" has no home on record")
				return
			}
		}
		if home == nil && len(ms) > 0 {
			home = homeOf(ms[0])
		}
		bondMu.Lock()
		bondLoadLocked()
		var hh *Household
		for _, x := range bondData.Households {
			if in.ID != "" && x.ID == in.ID {
				hh = x
			}
		}
		if hh == nil {
			bondData.Next++
			hh = &Household{ID: fmt.Sprintf("hh-%d", bondData.Next), Created: time.Now(), By: modOf(r, in.Mod)}
			bondData.Households = append(bondData.Households, hh)
		}
		hh.Name, hh.Kind = firstNonEmpty(in.Name, hh.Name), kind
		if home != nil {
			c := *home
			hh.Home = &c
		}
		for _, n := range ms {
			// one household each: they leave the one they were in
			for _, o := range bondData.Households {
				if o == hh {
					continue
				}
				var keep []string
				for _, k := range o.Members {
					if k != n.Key {
						keep = append(keep, k)
					}
				}
				o.Members = keep
			}
			if indexOf(hh.Members, n.Key) < 0 {
				hh.Members = append(hh.Members, n.Key)
			}
		}
		res := *hh
		bondSaveLocked()
		bondMu.Unlock()
		for _, k := range res.Members {
			moveIn(k, res.Home)
		}
		saveNPCStore()
		// everyone in it is bonded to everyone else (roommates; family; a couple are partners), unless "bonds": false
		if in.Bonds == nil || *in.Bonds {
			bk := map[string]string{"family": "family", "couple": "partner", "roommates": "roommate"}[kind]
			if bk == "" {
				bk = "household"
			}
			for i := range ms {
				for j := range ms {
					if i < j && bondBetween(ms[i].Key, ms[j].Key) == "" {
						_, _ = setBond(ms[i], ms[j], bk, "", "", modOf(r, in.Mod))
					}
				}
			}
		}
		for _, n := range ms {
			routineCheck(n.Key)
		}
		emitEvent("npc_household_set", map[string]any{"id": res.ID, "name": res.Name, "kind": res.Kind, "members": res.Members}, "", "",
			EmitOpts{Text: fmt.Sprintf("%s (%s): %d living together", firstNonEmpty(res.Name, res.ID), res.Kind, len(res.Members)), Importance: 1})
		ok2(w, res)
	})
	h("POST /api/v1/households/{hid}/leave", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Actor string }
		_ = readJSON(r, &in)
		n, ok := person(w, in.Actor)
		if !ok {
			return
		}
		bondMu.Lock()
		bondLoadLocked()
		left := false
		for _, x := range bondData.Households {
			if x.ID == r.PathValue("hid") {
				var keep []string
				for _, k := range x.Members {
					if k == n.Key {
						left = true
					} else {
						keep = append(keep, k)
					}
				}
				x.Members = keep
			}
		}
		bondSaveLocked()
		bondMu.Unlock()
		if left {
			_, _ = resetHome(n.Key) // back to the home they had
		}
		ok2(w, map[string]any{"left": left})
	})
	h("DELETE /api/v1/households/{hid}", func(w http.ResponseWriter, r *http.Request) {
		bondMu.Lock()
		bondLoadLocked()
		var keep []*Household
		found := false
		for _, x := range bondData.Households {
			if x.ID == r.PathValue("hid") {
				found = true
				continue
			}
			keep = append(keep, x)
		}
		bondData.Households = keep
		bondSaveLocked()
		bondMu.Unlock()
		ok2(w, map[string]any{"removed": found})
	})

	// ---- what 2.1.47-2.2.1 added, for mods
	h("GET /api/v1/actors/{id}/mood", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		n, _ := apiPerson(id)
		eid := firstNonEmpty(n.ID, id)
		m, why := gameMoodOf(eid)
		ok2(w, map[string]any{"game_mood": m, "why": why, "lasting": quietMoods[m], "mood": firstNonEmpty(m, n.Mood), "talk_mood": n.Mood})
	})
	h("GET /api/v1/moods", func(w http.ResponseWriter, r *http.Request) {
		gmoodMu.Lock()
		out := map[string]map[string]any{}
		for id, st := range gmoods {
			if st.mood != "" {
				out[id] = map[string]any{"name": npcName(id), "mood": st.mood, "why": st.why, "lasting": quietMoods[st.mood], "since": st.since}
			}
		}
		gmoodMu.Unlock()
		ok2(w, out)
	})
	h("GET /api/v1/companions", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, n := range personas() {
			if n.Following || n.Guard {
				m := personRef(n)
				m["guard"] = n.Guard
				m["since"] = n.CompSince
				m["together"] = togetherText(n)
				m["mood"] = n.Mood
				out = append(out, m)
			}
		}
		ok2(w, out)
	})
	h("POST /api/v1/actors/{id}/follow", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On    *bool `json:"on"`
			Guard bool  `json:"guard"`
		}
		_ = readJSON(r, &in)
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		if n.ID == "" {
			fail(w, 409, n.Name+" isn't in the game right now")
			return
		}
		on := in.On == nil || *in.On
		if on {
			sendCmd("ACT", companionCmd(), n.ID, noID, "")
		} else {
			sendCmd("ACT", "release", n.ID, noID, "")
		}
		setFollowing(n.ID, on, in.Guard)
		ok2(w, map[string]any{"person": personRef(n), "following": on})
	})
	h("POST /api/v1/companions/give-gun", func(w http.ResponseWriter, r *http.Request) {
		var ids []string
		for _, n := range personas() {
			if (n.Following || n.Guard) && n.ID != "" {
				ids = append(ids, n.ID)
			}
		}
		ok2(w, map[string]any{"result": giveAllGun(ids)})
	})
	h("GET /api/v1/actors/{id}/ordeal", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		o, has := lastOrdeal(n.Key)
		if !has {
			ok2(w, map[string]any{"ordeal": nil})
			return
		}
		ok2(w, map[string]any{"ordeal": fmt.Sprintf("%+v", o)})
	})
	h("GET /api/v1/employees", func(w http.ResponseWriter, r *http.Request) {
		staffMu.Lock()
		out := []Employee{}
		for _, e := range staff.Employees {
			out = append(out, *e)
		}
		staffMu.Unlock()
		ok2(w, out)
	})
	h("GET /api/v1/business-visits", func(w http.ResponseWriter, r *http.Request) {
		ok2(w, map[string]any{"history": bizRecent(30)})
	})
	h("POST /api/v1/business-visits", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Place, Kind string }
		if readJSON(r, &in) != nil || in.Place == "" {
			fail(w, 400, `{"place": "one of your workplaces", "kind": "optional: `+strings.Join(bizKinds, ", ")+`"}`)
			return
		}
		all, _ := staffAt(in.Place)
		if len(all) == 0 {
			fail(w, 404, "nobody works for you at "+in.Place)
			return
		}
		msg, err := startBizEvent(in.Place, all[0].WorkX, all[0].WorkY, all[0].WorkZ, in.Kind)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok2(w, map[string]any{"result": msg})
	})
	h("GET /api/v1/intel/stories", func(w http.ResponseWriter, r *http.Request) {
		storyMu.Lock()
		out := append([]*StoryRec{}, storyLog...)
		storyMu.Unlock()
		ok2(w, out)
	})
	h("GET /api/v1/nemeses", func(w http.ResponseWriter, r *http.Request) {
		nemMu.Lock()
		nemLoadLocked()
		out := []Nemesis{}
		for _, nm := range nemData.Nemeses {
			out = append(out, *nm)
		}
		nemMu.Unlock()
		ok2(w, out)
	})
	h("GET /api/v1/actors/{id}/outfit", func(w http.ResponseWriter, r *http.Request) {
		n, ok := person(w, r.PathValue("id"))
		if !ok {
			return
		}
		if n.ID == "" {
			fail(w, 409, n.Name+" isn't in the game right now")
			return
		}
		items, err := listWorn(n.ID)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok2(w, map[string]any{"items": items, "pieces": wornPieces(items), "kept": n.KeptClothes, "original": n.OrigClothes})
	})
	outfitOp := func(path string, do func(NPC, map[string]string) error) {
		h("POST /api/v1/actors/{id}/outfit/"+path, func(w http.ResponseWriter, r *http.Request) {
			n, ok := person(w, r.PathValue("id"))
			if !ok {
				return
			}
			if n.ID == "" {
				fail(w, 409, n.Name+" isn't in the game right now")
				return
			}
			in := map[string]string{}
			_ = readJSON(r, &in)
			if err := do(n, in); err != nil {
				fail(w, 409, err.Error())
				return
			}
			ok2(w, nil)
		})
	}
	outfitOp("fix-face", func(n NPC, _ map[string]string) error { return outfitErr(fixFaceFull(n.ID)) }) // (2.2.41) identity and clothes
	outfitOp("original", func(n NPC, _ map[string]string) error { return putOriginalBack(n.ID) })
	outfitOp("fix-outfit", func(n NPC, _ map[string]string) error { return outfitErr(fixOutfit(n.ID)) })
	// (2.2.41) {"which": "original" | "personal" | "uniform" | "temporary"}
	outfitOp("restore", func(n NPC, in map[string]string) error {
		return outfitErr(restoreOutfit(n.ID, firstNonEmpty(in["which"], "original")))
	})
	outfitOp("copy", func(n NPC, in map[string]string) error {
		if in["from"] == "" {
			return errors.New(`{"from": "player" or a person}`)
		}
		from := in["from"]
		if from != "player" {
			f, ok := apiPerson(from)
			if !ok || f.ID == "" {
				return errors.New("no such person in the game: " + from)
			}
			from = f.ID
		}
		return outfitErr(copyOutfitR(n.ID, from, in["adapted"] == "true")) // (2.2.41) exact unless adapted
	})
	h("GET /api/v1/player/stealth", func(w http.ResponseWriter, r *http.Request) {
		ok2(w, map[string]any{"crouching": crouching(), "speech_radius_m": speechRadius()})
	})
}

func ok2(w http.ResponseWriter, v any) { ok(w, v) }

// hourOf: 8.5, "8.5", "08:30", "8:30 pm" -> hours.
func hourOf(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		if x < 0 || x >= 24 {
			return 0, errors.New("0 to 23.99")
		}
		return x, nil
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		pm, am := strings.HasSuffix(s, "pm"), strings.HasSuffix(s, "am")
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "pm"), "am"))
		var hh, mm float64
		if i := strings.Index(s, ":"); i >= 0 {
			a, e1 := strconv.Atoi(s[:i])
			b, e2 := strconv.Atoi(s[i+1:])
			if e1 != nil || e2 != nil || b < 0 || b > 59 {
				return 0, errors.New(`"HH:MM"`)
			}
			hh, mm = float64(a), float64(b)
		} else {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return 0, errors.New(`a number of hours or "HH:MM"`)
			}
			hh = f
		}
		if pm && hh < 12 {
			hh += 12
		}
		if am && hh == 12 {
			hh = 0
		}
		h := hh + mm/60
		if h < 0 || h >= 24 {
			return 0, errors.New("0 to 23.99")
		}
		return h, nil
	}
	return 0, errors.New(`a number of hours or "HH:MM"`)
}

func scheduleSummary(items []ScheduleItem) string {
	var p []string
	for _, it := range items {
		s := hhmm(it.StartTime) + " " + it.Category
		if it.LocationName != "" {
			s += " (" + it.LocationName + ")"
		}
		if it.Days != "" && it.Days != "daily" {
			s += " " + it.Days
		}
		p = append(p, s)
	}
	return strings.Join(p, ", ")
}

func init() {
	m := time.Minute
	f := func(n, t, d string) SchemaField { return sf(n, t, d) }
	life := []SchemaField{f("vn_id", "string", ""), f("key", "string", ""), f("name", "string", ""), f("category", "string", "work, home, relax, errands"),
		f("place", "string", "where"), f("x", "number", ""), f("y", "number", ""), f("from", "string", "the part of the day before"),
		f("from_place", "string", ""), f("on_hold", "bool", "their day is on hold (an override)")}
	schema("npc_schedule_changed", "Their day moved on", "A person ViceNet keeps moved to the next part of their day (or a day on hold started or ended).", false, 30*m, "{{ text }}", life...)
	schema("npc_left_home", "Left home", "A person ViceNet keeps left home (by their day).", false, 30*m, "{{ text }}", life...)
	schema("npc_left_for_work", "Left for work", "A person ViceNet keeps set off for work.", false, 30*m, "{{ text }}", life...)
	schema("npc_arrived_home", "Got home", "A person ViceNet keeps got home (by: seen in the game, or schedule).", false, 30*m, "{{ text }}", append(life, f("by", "string", "seen or schedule"))...)
	schema("npc_arrived_at_work", "Got to work", "A person ViceNet keeps got to work (by: seen in the game, or schedule).", false, 30*m, "{{ text }}", append(life, f("by", "string", "seen or schedule"))...)
	schema("npc_arrived", "Got there", "A person ViceNet keeps got to where their day has them (relax, errands, a day on hold).", false, 30*m, "{{ text }}", append(life, f("by", "string", "seen or schedule"))...)
	schema("npc_schedule_override", "Day on hold", "A mod put someone's day on hold (a visit at home...) until a game time.", false, 60*m, "{{ text }}", f("vn_id", "string", ""), f("key", "string", ""), f("category", "string", ""), f("place", "string", ""), f("until", "string", ""), f("reason", "string", ""))
	schema("npc_schedule_resumed", "Day goes on", "Someone's day on hold ended; their usual day goes on.", false, 60*m, "{{ text }}", f("vn_id", "string", ""), f("key", "string", ""), f("why", "string", ""))
	schema("npc_bond_set", "Bond", "Two people were bonded (family, partners, roommates...).", false, 60*m, "{{ text }}", f("a", "string", ""), f("b", "string", ""), f("kind", "string", ""), f("label", "string", ""))
	schema("npc_household_set", "Household", "A household was set up or changed.", false, 60*m, "{{ text }}", f("id", "string", ""), f("name", "string", ""), f("kind", "string", ""), f("members", "array", ""))
}
