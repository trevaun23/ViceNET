package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"
)

// 1.18: what anyone can see about a person (Public), and what they usually do (Schedule).
//
// Public is written with their quick bio or bio: the face their mood shows, what they're into, their tone, how old
// they look, a short speech style and what a stranger sees (from the game's ped model). Everyone near them gets it
// in their own prompt, so people react to who's actually there; people who know them get more (name, job).
//
// Schedule is their usual day: [{startTime, category (work|relax|errands|home), locationName, locationCoords}]
// built from real places, near where they were met. Home is always their residential address; work fits their
// job and ped type. It's an idea of what they do, not a rule: the Intel Director uses it to send people on their
// way, and it tells them when they're out of their element.

type PublicProfile struct {
	FaceMood    string `json:"face_mood"`
	Likes       string `json:"likes"`
	Tone        string `json:"tone"`
	Age         string `json:"age"`
	SpeechStyle string `json:"speech_style"`
	Description string `json:"description"`
}

type ScheduleItem struct {
	StartTime      float64    `json:"startTime"`
	Category       string     `json:"category"` // work | relax | errands | home
	LocationName   string     `json:"locationName"`
	LocationCoords [3]float64 `json:"locationCoords"`
	Days           string     `json:"days,omitempty"` // weekdays | weekends | daily
}

// ---------------------------------------------------------------- options for the model

type schedOpts struct {
	Home  []addrOption
	Place map[string]Place // W1.., R1.., E1..
	Text  string
}

func catIn(p Place, cats ...string) bool {
	for _, c := range cats {
		if strings.Contains(p.Category, c) {
			return true
		}
	}
	return false
}

// scheduleOptions: real places they could work, relax and run errands, near where they are; plus home options.
func scheduleOptions(n NPC, x, y float64, cash int64, withHome bool) schedOpts {
	o := schedOpts{Place: map[string]Place{}}
	var b strings.Builder
	if withHome {
		o.Home = addressOptions(n, x, y, cash)
		if len(o.Home) > 4 {
			o.Home = o.Home[:4]
		}
		if len(o.Home) > 0 {
			b.WriteString("Home (where they live; pick one with home_option):\n")
			b.WriteString(addressOptionsText(o.Home))
		}
	}
	near := func(prefix string, max int, r float64, keep func(Place) bool) {
		k := 0
		for _, p := range nearestPlaces(x, y, 60, keep) {
			if k >= max || math.Hypot(p.X-x, p.Y-y) > r || p.Name == "" || strings.Contains(p.Flags, "may-not-exist") {
				continue
			}
			k++
			id := fmt.Sprintf("%s%d", prefix, k)
			o.Place[id] = p
			fmt.Fprintf(&b, "- %s: %s (%s, %.1f km)\n", id, p.Name, strings.ToLower(p.Category), math.Hypot(p.X-x, p.Y-y)/1000)
		}
	}
	// (2.0.17) work places that fit their job; where they were found working comes first
	kind := jobKind(n)
	b.WriteString("Work (their job: " + firstNonEmpty(n.Occupation, "unknown") + "; pick a place that fits it):\n")
	wk := 0
	if vp, ok := jobVenue(n, x, y); ok { // (2.0.25) a job at a named place: that place
		wk++
		o.Place["W1"] = vp
		fmt.Fprintf(&b, "- W1: %s (their job is at this place: this IS their workplace, pick it)\n", vp.Name)
	} else if _, working := foundWorking(n); working {
		p := workHere(n, kind, x, y)
		wk++
		o.Place["W1"] = p
		fmt.Fprintf(&b, "- W1: %s (where you found them working: this IS their workplace, pick it)\n", p.Name)
	}
	fit := func(p Place) bool {
		if n.Police {
			return catIn(p, "Emergency")
		}
		return catIn(p, "Business", "Shops", "Food", "Services", "Gas", "Hotel", "Industrial", "Emergency", "Entertainment", "Transport", "Nature") && jobFits(kind, p)
	}
	for _, p := range nearestPlaces(x, y, 80, fit) {
		if wk >= 6 || math.Hypot(p.X-x, p.Y-y) > 8000 || p.Name == "" || strings.Contains(p.Flags, "may-not-exist") {
			continue
		}
		wk++
		id := fmt.Sprintf("W%d", wk)
		o.Place[id] = p
		fmt.Fprintf(&b, "- %s: %s (%s, %.1f km)\n", id, p.Name, strings.ToLower(p.Category), math.Hypot(p.X-x, p.Y-y)/1000)
	}
	if wk == 0 && kind == "construction" {
		p := Place{X: x, Y: y, Name: "construction job sites around " + describeLocation(x, y, 0), Category: "Industrial & Utilities"}
		o.Place["W1"] = p
		fmt.Fprintf(&b, "- W1: %s\n", p.Name)
	}
	b.WriteString("Relax (bars, food, beach, park, gym, a friend's area):\n")
	near("R", 5, 4000, func(p Place) bool { return catIn(p, "Food", "Entertainment", "Nature") })
	b.WriteString("Errands (shopping, gas, services, the bank):\n")
	near("E", 5, 4000, func(p Place) bool { return catIn(p, "Shops", "Gas", "Services") })
	o.Text = b.String()
	return o
}

type rawSched struct {
	StartTime float64 `json:"startTime"`
	Category  string  `json:"category"`
	Option    string  `json:"option"`
	Days      string  `json:"days"`
}

// resolveSchedule turns the model's choices into items with real names and coordinates. Home entries are always
// the residential address; anything that doesn't resolve is dropped. Too few: a plain day is built.
func resolveSchedule(raw []rawSched, home *Address, o schedOpts, visitor bool) []ScheduleItem {
	var out []ScheduleItem
	for _, r := range raw {
		cat := strings.ToLower(strings.TrimSpace(r.Category))
		switch cat {
		case "work", "relax", "errands", "home":
		case "errand":
			cat = "errands"
		default:
			continue
		}
		it := ScheduleItem{StartTime: math.Mod(math.Max(0, r.StartTime), 24), Category: cat, Days: strings.ToLower(strings.TrimSpace(r.Days))}
		if cat == "home" {
			if home == nil {
				continue
			}
			it.LocationName, it.LocationCoords = home.Text, [3]float64{home.X, home.Y, home.Z}
		} else if p, ok := o.Place[strings.ToUpper(strings.TrimSpace(r.Option))]; ok {
			it.LocationName, it.LocationCoords = p.Name, [3]float64{p.X, p.Y, p.Z}
		} else {
			continue
		}
		if visitor && cat == "work" {
			it.Category = "relax" // on vacation
		}
		out = append(out, it)
	}
	if len(out) < 3 {
		out = defaultSchedule(home, o, visitor)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartTime < out[j].StartTime })
	return out
}

func defaultSchedule(home *Address, o schedOpts, visitor bool) []ScheduleItem {
	var out []ScheduleItem
	add := func(h float64, cat, id string) {
		if cat == "home" {
			if home != nil {
				out = append(out, ScheduleItem{StartTime: h, Category: "home", LocationName: home.Text, LocationCoords: [3]float64{home.X, home.Y, home.Z}, Days: "daily"})
			}
			return
		}
		if p, ok := o.Place[id]; ok {
			out = append(out, ScheduleItem{StartTime: h, Category: cat, LocationName: p.Name, LocationCoords: [3]float64{p.X, p.Y, p.Z}, Days: "daily"})
		}
	}
	add(0, "home", "")
	if visitor {
		add(10, "relax", "R1")
		add(14, "errands", "E1")
		add(19, "relax", "R2")
	} else {
		add(9, "work", "W1")
		add(17.5, "errands", "E1")
		add(19, "relax", "R1")
	}
	add(23, "home", "")
	return out
}

// ---------------------------------------------------------------- reading them

func homeOf(n NPC) *Address {
	if n.Bio != nil && n.Bio.Address != nil {
		return n.Bio.Address
	}
	if n.Quick != nil && n.Quick.Home != nil {
		return n.Quick.Home
	}
	return nil
}

func scheduleOf(n NPC) []ScheduleItem {
	if n.Bio != nil && len(n.Bio.Schedule) > 0 {
		return n.Bio.Schedule
	}
	if n.Quick != nil {
		return n.Quick.Schedule
	}
	return nil
}

func publicOf(n NPC) *PublicProfile {
	if n.Bio != nil && n.Bio.Public != nil {
		return n.Bio.Public
	}
	if n.Quick != nil && n.Quick.Public != nil {
		return n.Quick.Public
	}
	return nil
}

func dayApplies(days string, dow int) bool {
	weekend := dow == 0 || dow == 6
	switch days {
	case "weekdays":
		return !weekend
	case "weekends":
		return weekend
	}
	return true
}

// scheduleNow: what they'd usually be doing at this hour on this day.
func scheduleNow(n NPC, hour float64, dow int) (ScheduleItem, bool) {
	var cur ScheduleItem
	found := false
	for _, it := range scheduleOf(n) {
		if !dayApplies(it.Days, dow) {
			continue
		}
		if it.StartTime <= hour && (!found || it.StartTime >= cur.StartTime) {
			cur, found = it, true
		}
	}
	if !found { // before the first entry: the last one of the day before
		for _, it := range scheduleOf(n) {
			if dayApplies(it.Days, (dow+6)%7) && (!found || it.StartTime >= cur.StartTime) {
				cur, found = it, true
			}
		}
	}
	return cur, found
}

func hhmm(h float64) string {
	hh, mm := int(h), int(math.Round((h-math.Floor(h))*60))
	ap := "AM"
	if hh >= 12 {
		ap = "PM"
	}
	h12 := hh % 12
	if h12 == 0 {
		h12 = 12
	}
	return fmt.Sprintf("%d:%02d %s", h12, mm, ap)
}

// scheduleText: their usual day and where they'd be now, for their own prompt.
func scheduleText(n NPC, s *Snapshot) string {
	sc := scheduleOf(n)
	if len(sc) == 0 {
		return ""
	}
	var b strings.Builder
	for _, it := range sc {
		d := ""
		if it.Days != "" && it.Days != "daily" {
			d = " (" + it.Days + ")"
		}
		fmt.Fprintf(&b, "- from %s: %s at %s%s\n", hhmm(it.StartTime), it.Category, it.LocationName, d)
	}
	if s != nil {
		h := float64(s.Clock.H) + float64(s.Clock.M)/60
		if it, ok := scheduleNow(n, h, s.Clock.Dow); ok {
			fmt.Fprintf(&b, "Usually at this hour you'd be: %s at %s.", it.Category, it.LocationName)
			// (1.29) and before that: where they came from
			if pv, ok := schedulePrev(n, it, s.Clock.Dow); ok && pv.LocationName != it.LocationName {
				fmt.Fprintf(&b, " Before that (from %s) you were %s at %s: that's where your day came from.", hhmm(pv.StartTime), pv.Category, pv.LocationName)
			}
			if p, ok := s.ped(n.ID); ok {
				if d := math.Hypot(p.X-it.LocationCoords[0], p.Y-it.LocationCoords[1]); d > 200 {
					fmt.Fprintf(&b, " You're %.1f km from there right now (it's just a habit: you can be anywhere).", d/1000)
				}
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// unfamiliarText: someone away from home, work and their usual spots is out of their element.
func unfamiliarText(n NPC, p Ped) string {
	type anchor struct {
		x, y float64
		what string
	}
	var as []anchor
	if h := homeOf(n); h != nil && (h.X != 0 || h.Y != 0) {
		as = append(as, anchor{h.X, h.Y, "home (" + firstNonEmpty(h.District, h.Text) + ")"})
	}
	for _, it := range scheduleOf(n) {
		if it.Category != "home" {
			as = append(as, anchor{it.LocationCoords[0], it.LocationCoords[1], it.Category + " (" + it.LocationName + ")"})
		}
	}
	if len(as) == 0 {
		return ""
	}
	best, bd := anchor{}, 1e12
	for _, a := range as {
		if d := math.Hypot(p.X-a.x, p.Y-a.y); d < bd {
			best, bd = a, d
		}
	}
	visitor := visitorKind(n) != ""
	lim := 1500.0
	if visitor {
		lim = 2500
	}
	if bd < lim {
		return ""
	}
	where := describeLocation(p.X, p.Y, intOf(p))
	if visitor {
		return fmt.Sprintf("You're a visitor and this part of town (%s) is new to you: you don't know the street names, where anything is or how people are here; it shows in how you talk (asking, guessing, a bit lost, comparing it to back home).", where)
	}
	return fmt.Sprintf("You're out of your area: this is %s, %.1f km from your usual spots (closest: %s). You don't know this neighbourhood or the people in it; it shows in how you talk: less sure of yourself, more guarded or curious, you don't know the local names and places, you might ask or mention where you're from.", where, bd/1000, best.what)
}

// ---------------------------------------------------------------- public profile

// publicLine: one line about a person anyone around could tell, for other people's prompts.
func publicLine(p Ped) string {
	n := npcSnapshot(p.ID)
	pp := publicOf(n)
	var parts []string
	age := ""
	if pp != nil && pp.Age != "" {
		age = pp.Age
	} else if n.Age > 0 {
		age = fmt.Sprintf("about %d", (n.Age/5)*5)
	}
	if age != "" {
		parts = append(parts, "looks "+age)
	}
	face := ""
	if n.Mood != "" && n.Mood != "neutral" {
		face = n.Mood
	} else if pp != nil {
		face = pp.FaceMood
	}
	if face != "" {
		parts = append(parts, "face: "+face)
	}
	if pp != nil {
		if pp.Description != "" {
			parts = append(parts, pp.Description)
		}
		if pp.Tone != "" {
			parts = append(parts, "comes across "+pp.Tone)
		}
		if pp.SpeechStyle != "" {
			parts = append(parts, "talks: "+pp.SpeechStyle)
		}
		if pp.Likes != "" {
			parts = append(parts, "seems into "+pp.Likes)
		}
	} else if n.PedType != "" {
		parts = append(parts, n.PedType)
	}
	return strings.Join(parts, "; ")
}

// knownAbout: what someone who knows them also knows (their name, job), by familiarity.
func knownAbout(viewer, id string) string {
	f := familiarity(viewer, id)
	if f < 0.5 {
		return ""
	}
	n := npcSnapshot(id)
	s := fmt.Sprintf("you know them: %s", n.Name)
	if n.Occupation != "" {
		s += ", " + n.Occupation
	}
	if f >= 0.8 && n.Bio != nil && n.Bio.Summary != "" {
		s += ". " + truncate(n.Bio.Summary, 160)
	}
	return s
}

// targetPublicText: everything relevant the speaker can tell about who they're talking to.
func targetPublicText(speaker, target string) string {
	if target == "" || target == "player" || target == "self" || target == "phone" {
		return ""
	}
	p, ok := currentWorldPed(target)
	if !ok {
		return ""
	}
	t := publicLine(p)
	if k := knownAbout(speaker, target); k != "" {
		t = k + ". " + t
	}
	return t
}

// ---------------------------------------------------------------- parsing (quick bio and bio replies)

type schedReply struct {
	HomeOption string         `json:"home_option"`
	Schedule   []rawSched     `json:"schedule"`
	Public     *PublicProfile `json:"public"`
}

func parseSchedReply(js string) schedReply {
	var r schedReply
	_ = json.Unmarshal([]byte(js), &r)
	if r.Public != nil {
		r.Public.FaceMood = truncate(strings.TrimSpace(r.Public.FaceMood), 60)
		r.Public.Likes = truncate(strings.TrimSpace(r.Public.Likes), 120)
		r.Public.Tone = truncate(strings.TrimSpace(r.Public.Tone), 60)
		r.Public.Age = truncate(strings.TrimSpace(r.Public.Age), 30)
		r.Public.SpeechStyle = truncate(strings.TrimSpace(r.Public.SpeechStyle), 120)
		r.Public.Description = truncate(strings.TrimSpace(r.Public.Description), 200)
	}
	return r
}

// ---------------------------------------------------------------- the Director: people go about their day

// inRoutine: someone near the player whose usual day says they should be somewhere else right now heads there.
func inRoutine(s *Snapshot) bool {
	h := float64(s.Clock.H) + float64(s.Clock.M)/60
	for _, p := range storyPeds(s, nearbyR()) {
		if p.Veh || p.Scen && rand.Intn(2) == 0 {
			continue
		}
		n := npcSnapshot(p.ID)
		it, ok := scheduleNow(n, h, s.Clock.Dow)
		if !ok {
			continue
		}
		d := math.Hypot(p.X-it.LocationCoords[0], p.Y-it.LocationCoords[1])
		if d < 120 || d > 6000 {
			continue
		}
		arg := fmt.Sprintf("%.1f,%.1f,%.1f", it.LocationCoords[0], it.LocationCoords[1], it.LocationCoords[2])
		_ = arg
		travel(n, it.LocationCoords[0], it.LocationCoords[1], it.LocationCoords[2], false) // (1.20) their own car when it's far
		inDirNote(n.Name + " heads off: " + it.Category + " at " + it.LocationName)
		id := p.ID
		trig := fmt.Sprintf("(It's about time for %s at %s, like most days. You're heading there now. Mutter something about it, or tell whoever you're with.)", it.Category, it.LocationName)
		to := reactTarget(s, p, "")
		requestSpeak(P4Continuation, "", trig, 0, func(t *SpeechTurn) { npcRespondT(id, to, trig, 1, t) })
		return true
	}
	return false
}

// todayText: "Tuesday, March 4, 2026 (a weekday)".
func todayText(s *Snapshot) string {
	if s == nil || s.Clock.Yr < 1900 || s.Clock.Dow < 0 || s.Clock.Dow > 6 {
		return ""
	}
	kind := "a weekday"
	if s.Clock.Dow == 0 || s.Clock.Dow == 6 {
		kind = "the weekend"
	}
	return fmt.Sprintf("%s, %s %d, %d (%s)", dayNames[s.Clock.Dow], monthNames[month0(s.Clock.Mon)], s.Clock.Day, s.Clock.Yr, kind)
}

// ---------------------------------------------------------------- backfill (1.19)

var (
	schedMu      = make(chan struct{}, 1)
	schedPending = map[string]bool{}
)

// ensureSchedule: someone with a quick bio or bio but no usual day (made before 1.18) or no public block gets
// them now (one Meta call).
func ensureSchedule(id string) {
	n := npcSnapshot(id)
	if n.Key == "" || (n.Quick == nil && n.Bio == nil) || !roleUsable("meta") {
		return
	}
	if len(scheduleOf(n)) > 0 && publicOf(n) != nil {
		if scheduleFitsJob(n) {
			return
		}
		pedMu.Lock()
		tried := schedRefit[n.Key]
		schedRefit[n.Key] = true // once a session
		pedMu.Unlock()
		if tried {
			return
		}
		// (2.0.17) written before job and usual day had to agree: write it again
		withNPC(n.Key, func(x *NPC) {
			if x.Bio != nil {
				x.Bio.Schedule = nil
			}
			if x.Quick != nil {
				x.Quick.Schedule = nil
			}
		})
		logf("usual day for %s didn't fit their job (%s): writing it again", n.Name, n.Occupation)
	}
	pedMu.Lock()
	if schedPending[n.Key] {
		pedMu.Unlock()
		return
	}
	schedPending[n.Key] = true
	pedMu.Unlock()
	go func() {
		defer func() { pedMu.Lock(); delete(schedPending, n.Key); pedMu.Unlock() }()
		schedMu <- struct{}{}
		defer func() { <-schedMu }()
		if err := writeSchedule(n.Key); err != nil {
			logf("schedule for %s: %v", n.Name, err)
		}
	}()
}

var pedMu = make(chanMutex, 1)
var schedRefit = map[string]bool{} // (2.0.17) usual days rewritten to fit the job this session

type chanMutex chan struct{}

func (m chanMutex) Lock()   { m <- struct{}{} }
func (m chanMutex) Unlock() { <-m }

func writeSchedule(key string) error {
	n := npcSnapshot(key)
	x, y := n.LastPos[0], n.LastPos[1]
	var cash int64
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(n.ID); ok {
			x, y, cash = p.X, p.Y, p.Cash
		}
	}
	home := homeOf(n)
	if home != nil && (home.X != 0 || home.Y != 0) && x == 0 && y == 0 {
		x, y = home.X, home.Y
	}
	if x == 0 && y == 0 {
		return fmt.Errorf("no position known")
	}
	so := scheduleOptions(n, x, y, cash, home == nil)
	about := bioText(n)
	prompt := renderPrompt("schedule", map[string]any{"Setting": renderPrompt("setting", nil), "Name": n.Name, "About": about,
		"PedType": n.PedType, "Home": func() string {
			if home != nil {
				return home.Text
			}
			return ""
		}(), "ScheduleOptions": so.Text, "NeedPublic": publicOf(n) == nil})
	out, err := chatMin(charRole(), []Msg{{Role: "user", Content: prompt}}, n.Name+" (schedule)", 1500)
	if err != nil {
		return err
	}
	m := jsonObjRe.FindString(out)
	if m == "" {
		return fmt.Errorf("not JSON")
	}
	sr := parseSchedReply(m)
	if home == nil && len(so.Home) > 0 {
		home = pickAddress(so.Home, sr.HomeOption)
	}
	sc := resolveSchedule(sr.Schedule, home, so, visitorKind(n) != "")
	// (2.0.17) a work place that doesn't fit the job becomes the first one that does
	if kind := jobKind(n); kind != "" {
		if w1, ok := so.Place["W1"]; ok {
			for i := range sc {
				if sc[i].Category != "work" {
					continue
				}
				_, venue := jobVenue(n, w1.X, w1.Y)
				if p, ok := placeNamed(sc[i].LocationName); (ok && !jobFits(kind, p)) || (venue && sc[i].LocationName != w1.Name) {
					sc[i].LocationName, sc[i].LocationCoords = w1.Name, [3]float64{w1.X, w1.Y, w1.Z}
				}
			}
		}
	}
	// (2.0.13) standing at their own workplace while the day is written: they're working, with no one
	var workSpot [2]float64
	for _, it := range sc {
		if strings.EqualFold(it.Category, "work") && (it.LocationCoords[0] != 0 || it.LocationCoords[1] != 0) &&
			math.Hypot(x-it.LocationCoords[0], y-it.LocationCoords[1]) < 80 {
			workSpot = [2]float64{x, y}
			forgetTogether(n.ID)
			break
		}
	}
	withNPC(key, func(x *NPC) {
		if workSpot != [2]float64{} {
			x.WorkSpot = workSpot
		}
		if x.Bio != nil {
			if len(x.Bio.Schedule) == 0 {
				x.Bio.Schedule = sc
			}
			if x.Bio.Public == nil {
				x.Bio.Public = sr.Public
			}
		} else if x.Quick != nil {
			if len(x.Quick.Schedule) == 0 {
				x.Quick.Schedule = sc
			}
			if x.Quick.Home == nil {
				x.Quick.Home = home
			}
			if x.Quick.Public == nil {
				x.Quick.Public = sr.Public
			}
		}
	})
	publish("bio", n.Name, fmt.Sprintf("Usual day written: %d entries", len(sc)), nil)
	return nil
}

// runScheduleBackfill: persistent NPCs first (one every few seconds), then whoever is near.
func runScheduleBackfill() {
	time.Sleep(20 * time.Second)
	for _, n := range personas() {
		if len(scheduleOf(n)) == 0 || publicOf(n) == nil {
			ensureSchedule(n.Key)
			time.Sleep(4 * time.Second)
		}
	}
	t := time.NewTicker(5 * time.Second)
	for range t.C {
		s := currentWorld()
		if s == nil || !gameActive() {
			continue
		}
		for _, p := range s.Peds {
			if p.Human && !p.Dead && p.PC == 0 && s.distToPlayer(p) <= nearbyR() {
				ensureSchedule(p.ID)
			}
		}
	}
}

// schedulePrev (1.29): the item before cur on that day (else the day's last one before it).
func schedulePrev(n NPC, cur ScheduleItem, dow int) (ScheduleItem, bool) {
	var pv ScheduleItem
	found := false
	for _, it := range scheduleOf(n) {
		if dayApplies(it.Days, dow) && it.StartTime < cur.StartTime && (!found || it.StartTime > pv.StartTime) {
			pv, found = it, true
		}
	}
	return pv, found
}

// comingFrom (1.29): where someone setting off now comes from: where their usual day has them at this hour
// (with the game's clock), as "work at X" / "home (Y)".
func comingFrom(n NPC) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	h := float64(s.Clock.H) + float64(s.Clock.M)/60
	it, ok := scheduleNow(n, h, s.Clock.Dow)
	if !ok || it.LocationName == "" {
		return ""
	}
	switch it.Category {
	case "home":
		return "home (" + it.LocationName + ")"
	case "work":
		return "work at " + it.LocationName
	}
	return it.LocationName + " (" + it.Category + ")"
}
