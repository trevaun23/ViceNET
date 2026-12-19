package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"
)

// IntelEngine at your operations (2.1.60; reworked 2.1.64).
//
// Once a game day (IntelEngine setting: the chance, 40% by default) someone turns up at ONE of your workplaces:
// never two in a day, and never a second one while one is still going. The AI picks who, fitted to what goes on
// there (businessmen, the police, a gang after protection money, a rival crew, insurance, a delivery...). It comes
// 1 to 4 game hours after the day's roll.
//
// When it starts you get a notice and a pin on the place, and your people there know (and remember it after).
// Get within 200 m in the next 8 to 11 minutes (random) and they're there in whatever state it's reached: just
// pulling up, standing around waiting, already arguing with one of your people, in a fist fight with them, or (a
// racket or a rival crew) in a shootout. Their car is parked at the kerb nearby: a patrol car for the police,
// otherwise a car that fits who they are (never the same one every time). Once you're there it plays out: they
// talk to you, it's settled or fought out, and they leave (back to their car and off) or they're down. Then a
// notice says how it ended.
//
// Don't make it in time: the pin goes, and a notice says how it ended without you, and what it cost (taken from the
// manager's holdings) if it cost anything.

type bizEvent struct {
	Place   string
	X, Y, Z float64
	Kind    string
	Group   string
	Purpose string
	Stage   string
	Leader  string
	IDs     []string
	Car     string
	CarX    float64
	CarY    float64
	CarZ    float64
	Target  string // who they're dealing with: an employee's ped id, or "player"
	At      time.Time
}

// bizPlan: the day's visit: planned at the roll, called at its hour, then played out or missed.
type bizPlan struct {
	Place     string
	X, Y, Z   float64
	Day       string
	Hour, Min int
	Pick      bizPick
	Announced time.Time
	Expire    time.Time // not there by then: it ends without you
	Spawned   bool
	Done      bool
	Ev        *bizEvent
}

type bizPick struct {
	Kind    string `json:"kind"`
	Group   string `json:"group"`
	Count   int    `json:"count"`
	Purpose string `json:"purpose"`
	TalkTo  string `json:"talk_to"`
	Mood    string `json:"mood"`
	Opener  string `json:"opener"`
}

var (
	bizMu        sync.Mutex
	bizPlans     []*bizPlan
	bizDayRolled string // the game day the daily roll was made for
	bizCheck     time.Time
	bizLastAt    = map[string]time.Time{}
)

var bizKinds = []string{"business_visit", "police_inquiry", "protection_racket", "rival_crew", "insurance", "delivery", "inspector", "customer_trouble"}

func gameDayKey(s *Snapshot) string {
	return fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
}

// bizActive: the visit going on (called and not over), or nil.
func bizActiveLocked() *bizPlan {
	for _, p := range bizPlans {
		if !p.Done && !p.Announced.IsZero() {
			return p
		}
	}
	return nil
}

func bizPendingLocked() *bizPlan {
	for _, p := range bizPlans {
		if !p.Done {
			return p
		}
	}
	return nil
}

// bizBlips: the pin on the place while it's going on.
func bizBlips() [][4]string {
	bizMu.Lock()
	defer bizMu.Unlock()
	p := bizActiveLocked()
	if p == nil {
		return nil
	}
	return [][4]string{{fmt.Sprintf("%.1f", p.X), fmt.Sprintf("%.1f", p.Y), fmt.Sprintf("%.1f", p.Z), truncate(capFirst(p.Pick.Group)+" at "+p.Place+": "+p.Pick.Purpose, 90)}}
}

// bizAnnounced: a visit was called for that place in the last hour.
func bizAnnounced(place string) bool {
	bizMu.Lock()
	defer bizMu.Unlock()
	for _, p := range bizPlans {
		if strings.EqualFold(p.Place, place) && !p.Announced.IsZero() && time.Since(p.Announced) < time.Hour {
			return true
		}
	}
	return false
}

// bizNote: your companions, and your people at that place, know what's going on there while it is.
func bizNote(n NPC) []string {
	bizMu.Lock()
	p := bizActiveLocked()
	var cp bizPlan
	var ev bizEvent
	if p != nil {
		cp = *p
		if p.Ev != nil {
			ev = *p.Ev
		}
	}
	bizMu.Unlock()
	if p == nil {
		return nil
	}
	e, isStaff := employeeByKey(n.Key)
	atPlace := isStaff && strings.EqualFold(e.WorkName, cp.Place)
	if atPlace {
		return nil // in their bio (jobSection: bizNoteStaff)
	}
	if !isCompanionNPC(n) {
		return nil
	}
	state := "waiting there for " + playerName()
	if cp.Spawned {
		state = map[string]string{"arrived": "just pulled up", "waiting": "standing around waiting for " + playerName(), "talking": "arguing with the staff",
			"fight": "in a fist fight with the staff", "shootout": "in a shootout with the staff"}[ev.Stage]
	}
	if atPlace {
		return []string{fmt.Sprintf("RIGHT NOW at your work (%s): %s turned up %s ago (%s), and they're %s. %s has been told and is on the way (or not).", cp.Place, cp.Pick.Group, humanAgo(cp.Announced), cp.Pick.Purpose, state, playerName())}
	}
	return []string{fmt.Sprintf("At %s, one of %s's places of business, %s turned up %s ago: %s. They're %s.", cp.Place, playerName(), cp.Pick.Group, humanAgo(cp.Announced), cp.Pick.Purpose, state)}
}

func bizTick(s *Snapshot) {
	ip := pluginByID("intel")
	if ip == nil || !pluginEnabled("intel") || !ip.on("story_business") || s == nil || time.Since(bizCheck) < 15*time.Second {
		return
	}
	bizCheck = time.Now()
	day := gameDayKey(s)
	now := s.Clock.H*60 + s.Clock.M
	// the day's roll: one visit at ONE of your places, never two in a day, never while one is on
	bizMu.Lock()
	roll := bizDayRolled != day
	if roll {
		bizDayRolled = day
		for _, p := range bizPlans {
			if p.Day == day || !p.Done {
				roll = false // one already planned for today, or one still going
			}
		}
	}
	bizMu.Unlock()
	if roll { // kept across restarts too: never a second roll for the same game day
		loadStaff()
		staffMu.Lock()
		if staff.BizDay == day {
			roll = false
		} else {
			staff.BizDay = day
			saveStaffLocked()
		}
		staffMu.Unlock()
	}
	if roll {
		ws := workplaces()
		pct := ip.num("story_business_daily_pct")
		switch {
		case len(ws) == 0:
		case rand.Float64()*100 >= pct:
			docWrite("intel", fmt.Sprintf("business events: nobody turns up at your places today (rolled against %.0f%%)", pct))
		default:
			w := ws[rand.Intn(len(ws))]
			pday := day
			lo, hi := now+60, now+240
			if lo < 7*60 {
				lo, hi = 7*60, 10*60
			}
			if hi > 23*60 {
				hi = 23 * 60
			}
			if lo >= hi {
				t := time.Date(s.Clock.Yr, time.Month(s.Clock.Mon), s.Clock.Day+1, 0, 0, 0, 0, time.UTC)
				pday = t.Format("2006-01-02")
				lo, hi = 9*60, 12*60
			}
			at := lo + rand.Intn(hi-lo)
			go func(name string, x, y, z float64, at int, pday string) {
				pick, err := planBiz(name, "", fmt.Sprintf("%02d:%02d", at/60, at%60))
				if err != nil {
					docWrite("intel", "business event at "+name+" not planned: "+err.Error())
					return
				}
				bizMu.Lock()
				bizPlans = append(bizPlans, &bizPlan{Place: name, X: x, Y: y, Z: z, Day: pday, Hour: at / 60, Min: at % 60, Pick: pick})
				bizMu.Unlock()
				docWrite("intel", fmt.Sprintf("business event planned at %s for %s %02d:%02d: %s (%s)", name, pday, at/60, at%60, pick.Group, pick.Purpose))
			}(w.Name, w.X, w.Y, w.Z, at, pday)
		}
	}
	// the one going on
	bizMu.Lock()
	p := bizPendingLocked()
	what := ""
	if p != nil {
		due := p.Day < day || (p.Day == day && now >= p.Hour*60+p.Min)
		switch {
		case !due:
		case p.Announced.IsZero():
			p.Announced = time.Now()
			p.Expire = time.Now().Add(time.Duration(8*60+rand.Intn(181)) * time.Second) // 8 to 11 minutes
			what = "announce"
		case !p.Spawned && math.Hypot(s.Player.X-p.X, s.Player.Y-p.Y) < 200 && s.Player.Wanted == 0:
			p.Spawned = true
			what = "spawn"
		case !p.Spawned && time.Now().After(p.Expire):
			p.Done = true
			what = "missed"
		}
	}
	var cp bizPlan
	if p != nil {
		cp = *p
	}
	bizMu.Unlock()
	switch what {
	case "announce":
		noticeInfo("", "At "+cp.Place, fmt.Sprintf("%s turned up: %s Get over there; it's on your map.", capFirst(cp.Pick.Group), cp.Pick.Purpose))
		emitEvent("business_event_called", map[string]any{"kind": cp.Pick.Kind, "place": cp.Place, "group": cp.Pick.Group, "purpose": cp.Pick.Purpose}, "", "player",
			EmitOpts{Text: fmt.Sprintf("At %s (%s's place), %s turned up: %s. %s is being told to come.", cp.Place, playerName(), cp.Pick.Group, cp.Pick.Purpose, playerName()), Importance: 4, TTL: 15 * time.Minute})
		all, _ := staffAt(cp.Place)
		for _, e := range all {
			addMemory(e.Key, fmt.Sprintf("At work at %s, %s turned up: %s. %s was told.", cp.Place, cp.Pick.Group, cp.Pick.Purpose, playerName()))
		}
		docWrite("intel", fmt.Sprintf("business event called: %s: %s (ends without you in %s)", cp.Place, cp.Pick.Group, time.Until(cp.Expire).Round(time.Second)))
	case "spawn":
		go func(p *bizPlan) {
			ev, err := spawnBizStage(p.Place, p.X, p.Y, p.Z, p.Pick, "")
			if err != nil {
				docWrite("intel", "business event at "+p.Place+": couldn't bring them in ("+err.Error()+"); it ends without them")
				bizMu.Lock()
				p.Done = true
				bizMu.Unlock()
				go missedBiz(p, day, "")
				return
			}
			bizMu.Lock()
			p.Ev = ev
			bizMu.Unlock()
			bizRun(p, ev, day)
		}(p)
	case "missed":
		go missedBiz(p, day, "")
	}
}

// bizLossCap: the most a visit you missed can cost, as a share of what the manager holds.
func bizLossCap(kind string) float64 {
	switch kind {
	case "protection_racket":
		return 0.35
	case "rival_crew":
		return 0.25
	case "police_inquiry":
		return 0.15
	case "customer_trouble":
		return 0.10
	case "inspector", "insurance":
		return 0.08
	}
	return 0
}

// missedBiz: you didn't come (or they couldn't be brought in): how it ended without you, written by the AI to fit,
// and what it cost (if anything) out of the manager's holdings.
func missedBiz(p *bizPlan, day, stage string) {
	all, _ := staffAt(p.Place)
	who := "your people there"
	mgr, hasMgr := placeManager(p.Place)
	if hasMgr {
		who = mgr.Name + " (the manager)"
	}
	staffMu.Lock()
	holding := 0
	if l := staff.Ledgers[strings.ToLower(p.Place)]; l != nil {
		holding = l.Balance
	}
	staffMu.Unlock()
	capAmt := int(float64(holding) * bizLossCap(p.Pick.Kind))
	var names []string
	for _, e := range all {
		names = append(names, e.Name+" ("+e.Role+")")
	}
	prompt := fmt.Sprintf(`At %s, %s's place of business in Vice City (GTA VI), staffed by %s: %s turned up (%s). %s never showed up, so %s dealt with it. Say how it ended, believable for who they were and the people there, in one or two plain sentences, and what it cost in money: 0 if nothing was lost, at most $%d. Answer only JSON: {"outcome":"...","loss":0}`,
		p.Place, playerName(), strings.Join(names, ", "), p.Pick.Group, p.Pick.Purpose, playerName(), who, capAmt)
	outcome, loss := "", 0
	if out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), "IntelEngine"); err == nil {
		var r struct {
			Outcome string `json:"outcome"`
			Loss    int    `json:"loss"`
		}
		if json.Unmarshal([]byte(looseJSON(out)), &r) == nil {
			outcome, loss = strings.TrimSpace(r.Outcome), r.Loss
		}
	}
	if outcome == "" {
		outcome = fmt.Sprintf("%s talked to them, and after a while they left.", capFirst(who))
		if capAmt > 0 {
			loss = capAmt / 3
			outcome = fmt.Sprintf("%s couldn't make them go away empty-handed.", capFirst(who))
		}
	}
	if loss < 0 {
		loss = 0
	}
	if loss > capAmt {
		loss = capAmt
	}
	staffMu.Lock()
	l := ledgerLocked(p.Place)
	if loss > l.Balance {
		loss = l.Balance
	}
	if loss > 0 {
		l.Balance -= loss
		l.add(day, "loss", -loss, capFirst(p.Pick.Group)+": "+outcome)
	}
	for _, e := range all {
		if (hasMgr && mgr.Key == e.Key) || len(all) == 1 {
			staff.WorkLog = append(staff.WorkLog, WorkEntry{Day: day, Key: e.Key, Name: e.Name, Place: p.Place, Text: capFirst(p.Pick.Group) + " came by (" + p.Pick.Purpose + "): " + outcome, Loss: loss})
		}
	}
	saveStaffLocked()
	staffMu.Unlock()
	for _, e := range all {
		addMemory(e.Key, fmt.Sprintf("At work at %s, %s came by (%s). %s didn't come. %s", p.Place, p.Pick.Group, p.Pick.Purpose, playerName(), outcome))
	}
	cost := " Nothing was lost."
	if loss > 0 {
		cost = fmt.Sprintf(" It cost $%d of the takings.", loss)
	}
	noticeInfo("", "At "+p.Place, "You didn't make it. "+outcome+cost)
	docWrite("intel", fmt.Sprintf("business event at %s ended without you: %s (lost $%d)", p.Place, outcome, loss))
}

// bizStages: what it can have come to by the time you get there, for that kind of visit.
func bizStages(kind string, staffHere bool) []string {
	if !staffHere {
		return []string{"arrived", "waiting"}
	}
	switch kind {
	case "protection_racket", "rival_crew":
		return []string{"arrived", "talking", "talking", "fight", "shootout"}
	case "customer_trouble":
		return []string{"arrived", "talking", "fight"}
	case "police_inquiry":
		return []string{"arrived", "talking", "waiting"}
	}
	return []string{"arrived", "waiting", "talking"}
}

// bizCarModel: a car that fits who they are (a different one each time).
func bizCarModel(kind string) string {
	tiers := map[string][]string{
		"business_visit": {"high", "mid"}, "insurance": {"mid", "high"}, "inspector": {"mid", "rental"}, "delivery": {"truck"},
		"protection_racket": {"lowrider", "muscle", "mid"}, "rival_crew": {"muscle", "lowrider", "high"}, "customer_trouble": {"beater", "mid"},
	}[kind]
	if len(tiers) == 0 {
		tiers = []string{"mid"}
	}
	var opts []string
	for _, t := range tiers {
		for _, c := range carTiers[t] {
			mk := modelKeyOf(c.model)
			if mk != "" && (len(rtVehicles) == 0 || rtHas(mk)) && carSeatsFour(mk) {
				opts = append(opts, mk)
			}
		}
	}
	if kind == "delivery" {
		for _, m := range []string{"burrito", "minivan"} {
			if mk := modelKeyOf(m); mk != "" && (len(rtVehicles) == 0 || rtHas(mk)) {
				opts = append(opts, mk)
			}
		}
	}
	if len(opts) == 0 {
		return crewCarModel(NPC{})
	}
	return opts[rand.Intn(len(opts))]
}

// kerbSpot: a parking spot at the kerb near (x,y): a road node 25-70 m off, moved from the middle of the road to its
// edge (the side nearer the place), facing along the road.
func kerbSpot(x, y, z float64) (float64, float64, float64, float64) {
	for _, d := range []float64{30, 45, 25, 60, 70} {
		a := rand.Float64() * 2 * math.Pi
		rx, ry, rz, rh, ok := roadNode(x+d*math.Cos(a), y+d*math.Sin(a), z)
		if !ok {
			continue
		}
		// GTA headings: forward is (-sin h, cos h); the road's sides are along (cos h, sin h)
		hr := rh * math.Pi / 180
		px, py := math.Cos(hr), math.Sin(hr)
		best, bx, by := math.MaxFloat64, rx, ry
		for _, side := range []float64{4.2, -4.2} {
			cx, cy := rx+px*side, ry+py*side
			if dd := math.Hypot(cx-x, cy-y); dd < best {
				best, bx, by = dd, cx, cy
			}
		}
		return bx, by, rz, rh
	}
	return x + 18, y + 18, z, 0
}

// spawnBizStage: the group brought in at the place, at the stage it's reached ("" = a random one that fits).
func spawnBizStage(place string, x, y, z float64, pick bizPick, stage string) (*bizEvent, error) {
	// your people there get a moment to be brought into the world first (they are, within 200 m)
	_, here := staffAt(place)
	for w := 0; w < 8 && len(here) == 0; w++ {
		time.Sleep(time.Second)
		_, here = staffAt(place)
	}
	if stage == "" {
		st := bizStages(pick.Kind, len(here) > 0)
		stage = st[rand.Intn(len(st))]
	}
	models := bizModels(pick.Kind)
	if len(models) == 0 {
		return nil, fmt.Errorf("no people models known yet for that")
	}
	cx, cy, cz, ch := kerbSpot(x, y, z)
	ev := &bizEvent{Place: place, X: x, Y: y, Z: z, Kind: pick.Kind, Group: pick.Group, Purpose: pick.Purpose, Stage: stage, CarX: cx, CarY: cy, CarZ: cz, At: time.Now()}
	// their car: a patrol car for the police (the game's police build on a road car), else one that fits them
	if pick.Kind == "police_inquiry" {
		b := policeBuilds[rand.Intn(len(policeBuilds))]
		if mk := modelKeyOf(b.model); mk != "" && (len(rtVehicles) == 0 || rtHas(mk)) {
			if veh, err := spawnVehAt(mk, cx, cy, cz+0.3, ch); err == nil {
				ev.Car = veh
				var parts []string
				for _, pp := range b.parts {
					parts = append(parts, fmt.Sprintf("%08x", pp))
				}
				sendCmd("VFIT", veh, "-", "-", fmt.Sprintf("%08x", b.preset), strings.Join(parts, ","))
			}
		}
	}
	if ev.Car == "" {
		if mk := bizCarModel(pick.Kind); mk != "" {
			if veh, err := spawnVehAt(mk, cx, cy, cz+0.3, ch); err == nil {
				ev.Car = veh
			} else {
				docWrite("intel", "business event: no car ("+err.Error()+")")
			}
		}
	}
	// where they stand: by their car (just pulled up), around the place (waiting), or on one of your people
	target := "player"
	if len(here) > 0 && (stage == "talking" || stage == "fight" || stage == "shootout" || pick.TalkTo == "employee") {
		target = here[rand.Intn(len(here))]
	}
	ev.Target = target
	ax, ay, az := cx+2.5, cy+1.5, cz
	switch stage {
	case "waiting":
		a := rand.Float64() * 2 * math.Pi
		ax, ay, az = x+7*math.Cos(a), y+7*math.Sin(a), z
	case "talking", "fight", "shootout":
		if s := currentWorld(); s != nil && target != "player" {
			if t, ok := s.ped(target); ok {
				a := rand.Float64() * 2 * math.Pi
				ax, ay, az = t.X+3.5*math.Cos(a), t.Y+3.5*math.Sin(a), t.Z
			}
		}
	}
	for i := 0; i < pick.Count; i++ {
		id, err := spawnPedAt(models[rand.Intn(len(models))], ax+float64(i)*0.9, ay+float64(i%2)*0.8, az+0.5, ch)
		if err != nil {
			continue
		}
		ev.IDs = append(ev.IDs, id)
		keepAlive(id)
		getNPC(id)
		how := "You came to talk, not to start a fight (unless someone else does)."
		switch stage {
		case "fight":
			how = "It's turned into a fist fight with the staff."
		case "shootout":
			how = "It's turned into a shootout with the staff."
		case "talking":
			how = "You're in the middle of it with one of the staff: it's getting heated."
		}
		addMemory(id, fmt.Sprintf("You're one of %s. You came to %s, %s's place, because: %s. %s", pick.Group, place, playerName(), pick.Purpose, how))
	}
	if len(ev.IDs) == 0 {
		return nil, fmt.Errorf("nobody could be spawned")
	}
	ev.Leader = ev.IDs[0]
	tname := playerName()
	if target != "player" {
		tname = npcName(target)
	}
	switch stage {
	case "fight", "shootout":
		for _, id := range ev.IDs {
			if stage == "shootout" {
				sendCmd("ACT", "give_gun", id, noID, "")
			}
		}
		go func() {
			time.Sleep(1500 * time.Millisecond)
			s := currentWorld()
			for i, id := range ev.IDs {
				t := target
				if len(here) > 0 {
					t = here[i%len(here)]
				}
				sendCmd("ACT", "attack", id, t, "")
			}
			for i, eid := range here { // your people fight back
				if stage == "shootout" {
					sendCmd("ACT", "arm_if_unarmed", eid, noID, "")
				}
				sendCmd("ACT", "attack", eid, ev.IDs[i%len(ev.IDs)], "")
			}
			_ = s
		}()
	case "talking":
		trig := fmt.Sprintf("(You speak for %s. You're at %s, in %s's face about why you came: %s. Your mood: %s. Say it to them, heated, in your own words.)", pick.Group, place, tname, pick.Purpose, pick.Mood)
		leader, tgt := ev.Leader, target
		for _, id := range ev.IDs {
			sendCmd("ACT", "face", id, tgt, "")
		}
		requestSpeak(P1Directed, "biz-argue", trig, 0, func(t *SpeechTurn) { npcRespondT(leader, tgt, trig, 1, t) })
		go func() {
			time.Sleep(7 * time.Second)
			reply := fmt.Sprintf("(At work at %s, %s are in your face: %s. %s isn't here yet. Answer them, as yourself.)", place, pick.Group, pick.Purpose, playerName())
			requestSpeak(P1Directed, "biz-argue", reply, 0, func(t *SpeechTurn) { npcRespondT(tgt, leader, reply, 1, t) })
		}()
	}
	// the line for you, made now: said the moment you're close
	ptrig := fmt.Sprintf("(You're the one doing the talking for %s, at %s. %s (whose place it is) just walked up. Why you came: %s. Your mood: %s. Say it to him, specifically, in your own words: something like \"%s\".)", pick.Group, place, playerName(), pick.Purpose, pick.Mood, pick.Opener)
	if stage == "fight" || stage == "shootout" {
		ptrig = fmt.Sprintf("(You speak for %s, at %s. It came to a fight with the staff; %s (whose place it is) just showed up. Shout at him what this is about: %s.)", pick.Group, place, playerName(), pick.Purpose)
	}
	go prepArrival(ev.Leader, ptrig, stage == "shootout")
	emitEvent("business_event", map[string]any{"kind": pick.Kind, "place": place, "group": pick.Group, "purpose": pick.Purpose, "stage": stage}, ev.Leader, target,
		EmitOpts{Text: fmt.Sprintf("At %s (%s's place), %s turned up: %s", place, playerName(), pick.Group, pick.Purpose), Importance: 4, TTL: 30 * time.Minute})
	storyStart("business", pick.Group, "", tname, pick.Purpose, "stage: "+stage, false)
	docWrite("intel", fmt.Sprintf("business event at %s: %s (%s), %d people, stage %s, with %s", place, pick.Group, pick.Kind, len(ev.IDs), stage, tname))
	go bizWalkUp(ev, ptrig)
	return ev, nil
}

// bizWalkUp: as you get close, the leader comes to you and says why they're here (a fight first runs its course).
func bizWalkUp(ev *bizEvent, trig string) {
	time.Sleep(2 * time.Second)
	for i := 0; i < 600; i++ {
		time.Sleep(time.Second)
		s := currentWorld()
		if s == nil {
			continue
		}
		lp, ok := s.ped(ev.Leader)
		if !ok || lp.Dead {
			return
		}
		if lp.Combat {
			continue // the fight first
		}
		d := math.Hypot(lp.X-s.Player.X, lp.Y-s.Player.Y)
		if d <= 12 {
			for _, id := range ev.IDs {
				sendCmd("ACT", "face", id, noID, "")
			}
			for w := 0; w < 25 && !prepReady(ev.Leader) && prepBusyNow(ev.Leader); w++ {
				time.Sleep(400 * time.Millisecond)
			}
			if !speakPrepped(ev.Leader, "player") {
				requestSpeak(P1Directed, "biz-arrive", trig, 0, func(t *SpeechTurn) { npcRespondT(ev.Leader, "player", trig, 0, t) })
			}
			return
		}
		// you're coming: the ones just pulling up or waiting walk up to you; an argument carries on until you're close
		if d <= 45 && (ev.Stage == "arrived" || ev.Stage == "waiting" || d <= 25) && i%3 == 0 {
			for k, id := range ev.IDs {
				sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", s.Player.X+float64(k)*0.8, s.Player.Y+1, s.Player.Z))
			}
		}
	}
}

// bizRun: it plays out with you there, then ends: they're all down, or it's been talked out and they leave, or you
// left. A notice says how it ended; your people there remember it.
func bizRun(p *bizPlan, ev *bizEvent, day string) {
	start := time.Now()
	var farSince time.Time
	came := false
	end := func(outcome string, leave bool) {
		if leave {
			bizLeave(ev)
		}
		bizMu.Lock()
		p.Done = true
		bizMu.Unlock()
		all, _ := staffAt(p.Place)
		for _, e := range all {
			addMemory(e.Key, fmt.Sprintf("At work at %s, %s came (%s). %s", p.Place, p.Pick.Group, p.Pick.Purpose, outcome))
		}
		staffMu.Lock()
		for _, e := range all {
			if m, ok := staff.Employees[e.Key]; ok && m.Manager || len(all) == 1 {
				staff.WorkLog = append(staff.WorkLog, WorkEntry{Day: day, Key: e.Key, Name: e.Name, Place: p.Place, Text: capFirst(p.Pick.Group) + " came by (" + p.Pick.Purpose + "): " + outcome})
			}
		}
		saveStaffLocked()
		staffMu.Unlock()
		noticeInfo("", "At "+p.Place, outcome)
		docWrite("intel", "business event at "+p.Place+" over: "+outcome)
	}
	for {
		time.Sleep(2 * time.Second)
		s := currentWorld()
		if s == nil {
			continue
		}
		alive, fighting := 0, false
		var lastTalk time.Time
		for _, id := range ev.IDs {
			q, ok := s.ped(id)
			if ok && !q.Dead && !q.Down {
				alive++
				fighting = fighting || q.Combat
			}
			n := npcSnapshot(id)
			if n.LastTalk.After(lastTalk) {
				lastTalk = n.LastTalk
			}
			spokeToMu.Lock()
			if t := spokeToAt[n.Key]; t.After(lastTalk) {
				lastTalk = t
			}
			spokeToMu.Unlock()
		}
		d := math.Hypot(s.Player.X-ev.X, s.Player.Y-ev.Y)
		if d < 40 {
			came = true
		}
		switch {
		case alive == 0:
			end(fmt.Sprintf("%s won't be back: all %d of them are down.", capFirst(ev.Group), len(ev.IDs)), false)
			return
		case d > 300:
			if farSince.IsZero() {
				farSince = time.Now()
			} else if time.Since(farSince) > time.Minute {
				if came {
					end(fmt.Sprintf("You left; %s went off after a while.", ev.Group), true)
				} else {
					bizLeave(ev)
					bizMu.Lock()
					p.Done = true
					bizMu.Unlock()
					missedBiz(p, day, ev.Stage)
				}
				return
			}
		default:
			farSince = time.Time{}
		}
		if fighting {
			continue
		}
		// talked out: you were there and nobody's said anything to or from them for a minute (after at least 3
		// minutes), or it's gone on 10 minutes
		if came && ((time.Since(start) > 3*time.Minute && !lastTalk.IsZero() && time.Since(lastTalk) > time.Minute) || time.Since(start) > 10*time.Minute) {
			out := fmt.Sprintf("%s said their piece and left.", capFirst(ev.Group))
			if alive < len(ev.IDs) {
				out = fmt.Sprintf("%s left, %d of them fewer than they came with.", capFirst(ev.Group), len(ev.IDs)-alive)
			}
			end(out, true)
			return
		}
	}
}

// bizLeave: they go back to their car and drive off (the leader drives; the rest walk off), and are let go.
func bizLeave(ev *bizEvent) {
	for i, id := range ev.IDs {
		if i == 0 && ev.Car != "" {
			sendCmd("ACT", "take_car", id, ev.Car, "")
			go func(id string) {
				time.Sleep(20 * time.Second)
				a := rand.Float64() * 2 * math.Pi
				sendCmd("ACT", "drive_car", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f,10", ev.X+600*math.Cos(a), ev.Y+600*math.Sin(a), ev.Z))
				time.Sleep(60 * time.Second)
				sendCmd("ACT", "release", id, noID, "")
			}(id)
			continue
		}
		sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", ev.CarX+float64(i)*1.5, ev.CarY, ev.CarZ))
		go func(id string) {
			time.Sleep(30 * time.Second)
			sendCmd("ACT", "wander", id, noID, "")
			sendCmd("ACT", "release", id, noID, "")
		}(id)
	}
}

// staffAt: the active employees at a workplace (and the ones in the world now).
func staffAt(place string) (all []Employee, here []string) {
	s := currentWorld()
	for _, e := range activeEmployees() {
		if !strings.EqualFold(e.WorkName, place) {
			continue
		}
		all = append(all, e)
		if s != nil {
			if p, ok := s.ped(npcSnapshot(e.Key).ID); ok && !p.Dead && math.Hypot(p.X-e.WorkX, p.Y-e.WorkY) < 40 {
				here = append(here, p.ID)
			}
		}
	}
	return
}

// startBizEvent: the AI picks who turns up (kind "" = its choice), then they're brought in now.
func startBizEvent(place string, x, y, z float64, kind string) (string, error) {
	tod := ""
	if s := currentWorld(); s != nil {
		tod = fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M)
	}
	pick, err := planBiz(place, kind, tod)
	if err != nil {
		return "", err
	}
	ev, err := spawnBizStage(place, x, y, z, pick, "")
	if err != nil {
		return "", err
	}
	return pick.Group + ": " + pick.Purpose + " (" + ev.Stage + ")", nil
}

// planBiz: who turns up and why (the AI, fitted to the place).
func planBiz(place, kind, tod string) (bizPick, error) {
	all, _ := staffAt(place)
	if len(all) == 0 {
		return bizPick{}, fmt.Errorf("nobody works at %s", place)
	}
	var staffLines []string
	for _, e := range all {
		staffLines = append(staffLines, fmt.Sprintf("%s: %s (%s)", e.Name, e.Role, e.Desc))
	}
	prompt := fmt.Sprintf(`%s runs an operation at %s (Vice City, GTA VI). The people working there:
%s
Time: %s. Pick ONE believable thing that happens then: a small group turns up there. Fit it to what the place is (from the roles and descriptions): a legit business gets businessmen, investors, inspectors, insurance, a big delivery, customers; a shady one gets the police asking questions, a gang wanting protection money, a rival crew sizing it up, a supplier. They come to TALK first, not to attack.
Kinds: %s%s.
Answer only JSON: {"kind":"...","group":"who they are, short (e.g. 'three men from a rival crew')","count":2-4,"purpose":"why they came, specific, one sentence","talk_to":"player or employee","mood":"friendly | businesslike | tense | threatening","opener":"the first thing their leader says when they walk up, in their own voice, one or two sentences"}`,
		playerName(), place, strings.Join(staffLines, "\n"), tod, strings.Join(bizKinds, ", "),
		map[bool]string{true: " (use: " + kind + ")", false: ""}[kind != ""])
	// (2.1.62) the default model: the decisions one is a classifier on some setups ("choice: none") and errored
	out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), "IntelEngine")
	if err != nil {
		docWrite("intel", "business event at "+place+": the AI didn't answer ("+err.Error()+"); a stock one is used")
		out = ""
	}
	var pick bizPick
	if json.Unmarshal([]byte(looseJSON(out)), &pick) != nil || pick.Group == "" || pick.Purpose == "" {
		docWrite("intel", "business event at "+place+": the AI's plan didn't come back usable; a stock one is used")
		pick = stockBiz(place, kind)
	}
	if kind != "" {
		pick.Kind = kind
	}
	if indexOf(bizKinds, pick.Kind) < 0 {
		pick.Kind = "business_visit"
	}
	if pick.Count < 2 {
		pick.Count = 2
	}
	if pick.Count > 4 {
		pick.Count = 4
	}
	return pick, nil
}

// bizModels: who the game can make for that kind of group, from the people ViceNet has met this save (cops for the
// police; gang members for a racket or a rival crew; people in work or business clothes otherwise), then anyone
// grown-up the game has made around you now. (2.1.62) It read only the persistent characters and then skipped
// every one of them, so it never had a single model: "Start a story" always failed.
func bizModels(kind string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(mk string) {
		if mk != "" && !seen[mk] && len(out) < 12 {
			seen[mk] = true
			out = append(out, mk)
		}
	}
	all := allNPCs()
	gangy := kind == "protection_racket" || kind == "rival_crew"
	want := []string{"business", "suit", "office", "exec", "manager", "worker", "delivery"}
	for _, x := range all {
		if x.ModelKey == "" || x.Deceased || x.VNID != "" && func() bool { _, ok := employeeByKey(x.Key); return ok }() {
			continue
		}
		hay := strings.ToLower(x.ModelName + " " + x.PedType + " " + x.Group)
		switch {
		case kind == "police_inquiry":
			if x.Police {
				add(x.ModelKey)
			}
		case gangy:
			if !x.Police && (strings.Contains(hay, "gang") || strings.Contains(hay, "thug") || strings.Contains(hay, "street")) {
				add(x.ModelKey)
			}
		default:
			if x.Police {
				continue
			}
			for _, w := range want {
				if strings.Contains(hay, w) {
					add(x.ModelKey)
					break
				}
			}
		}
	}
	if kind == "police_inquiry" && len(out) > 0 {
		return out
	}
	if len(out) < 3 { // anyone grown-up the game has made: around you now, then anyone met
		if s := currentWorld(); s != nil {
			for _, p := range s.Peds {
				if p.Human && !p.Dead && p.MK != "" && p.Grp != 0xA49E591C && !p.Follower && p.ID != "player" {
					if n := npcSnapshot(p.ID); n.Key != "" && n.VNID != "" {
						continue // never a copy of someone with a name
					}
					add(p.MK)
				}
			}
		}
		for _, x := range all {
			if x.ModelKey != "" && !x.Police && x.VNID == "" && !x.Deceased {
				add(x.ModelKey)
			}
		}
	}
	return out
}

// stockBiz: a plan without the AI (it didn't answer): fitted to the kind asked for, else a business visit.
func stockBiz(place, kind string) bizPick {
	stock := map[string]bizPick{
		"business_visit":    {Group: "two people in business clothes", Purpose: "they heard about " + place + " and want to talk about working together", TalkTo: "player", Mood: "businesslike", Opener: "You the one who runs this place? We'd like a minute."},
		"police_inquiry":    {Group: "two plainclothes detectives", Purpose: "they got a tip about what goes on at " + place + " and want to ask some questions", TalkTo: "employee", Mood: "tense", Opener: "Vice City PD. Who's in charge here?"},
		"protection_racket": {Group: "three men from a local crew", Purpose: "they want a weekly payment to keep " + place + " safe", TalkTo: "player", Mood: "threatening", Opener: "Nice spot. Be a shame if something happened to it."},
		"rival_crew":        {Group: "a rival crew", Purpose: "they're sizing up " + place + " and want to know who's backing it", TalkTo: "employee", Mood: "tense", Opener: "Who you working for? Somebody better start talking."},
		"insurance":         {Group: "an insurance assessor and an assistant", Purpose: "they're checking " + place + " for the policy", TalkTo: "employee", Mood: "businesslike", Opener: "Morning. We're here about the policy on this property."},
		"delivery":          {Group: "a delivery crew", Purpose: "they've got a big delivery for " + place + " and need someone to sign", TalkTo: "employee", Mood: "friendly", Opener: "Got a load for you. Who's signing?"},
		"inspector":         {Group: "a city inspector", Purpose: "a routine inspection of " + place, TalkTo: "employee", Mood: "businesslike", Opener: "City inspection. I'll need to look around."},
		"customer_trouble":  {Group: "two unhappy customers", Purpose: "they say they got ripped off at " + place + " and want it made right", TalkTo: "employee", Mood: "tense", Opener: "Hey! We need to talk about what happened last time."},
	}
	if kind == "" || stock[kind].Group == "" {
		kind = bizKinds[rand.Intn(len(bizKinds))]
	}
	p := stock[kind]
	p.Kind, p.Count = kind, 2+rand.Intn(2)
	return p
}

func capFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// inBusinessNow: "Start a story": at the nearest of your workplaces, wherever you are, unless one is already going
// on. Within 200 m they're there now (at a random stage); further away it's called like the daily one (a notice and
// a pin, 8 to 11 minutes to get there).
func inBusinessNow(s *Snapshot) bool {
	ws := workplaces()
	if len(ws) == 0 {
		docWrite("intel", "business story: nobody works for you anywhere yet (hire someone first)")
		noticeInfo("", "Business", "Nobody works for you anywhere yet: hire someone first.")
		return false
	}
	bizMu.Lock()
	act := bizActiveLocked()
	var actPlace string
	if act != nil {
		actPlace = act.Place
	}
	bizMu.Unlock()
	if act != nil {
		noticeInfo("", "Business", "One is already going on at "+actPlace+": it has to end first.")
		docWrite("intel", "business story: one is already going on at "+actPlace)
		return false
	}
	best, bd := 0, math.MaxFloat64
	for i, w := range ws {
		if d := math.Hypot(s.Player.X-w.X, s.Player.Y-w.Y); d < bd {
			best, bd = i, d
		}
	}
	w := ws[best]
	pick, err := planBiz(w.Name, "", fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M))
	if err != nil {
		docWrite("intel", "business story at "+w.Name+": "+err.Error())
		return false
	}
	p := &bizPlan{Place: w.Name, X: w.X, Y: w.Y, Z: w.Z, Day: gameDayKey(s), Hour: s.Clock.H, Min: s.Clock.M, Pick: pick}
	bizMu.Lock()
	bizPlans = append(bizPlans, p)
	bizMu.Unlock()
	bizCheck = time.Time{}
	staffNudge()
	return true
}

// bizNoteStaff: for your people at the place where it's going on (goes into their bio, every prompt).
func bizNoteStaff(key, workplace string) string {
	bizMu.Lock()
	p := bizActiveLocked()
	if p == nil || !strings.EqualFold(p.Place, workplace) {
		bizMu.Unlock()
		return ""
	}
	cp := *p
	stage := ""
	if p.Ev != nil {
		stage = p.Ev.Stage
	}
	bizMu.Unlock()
	state := "waiting there for " + playerName()
	if cp.Spawned {
		state = map[string]string{"arrived": "just pulled up", "waiting": "standing around waiting for " + playerName(), "talking": "arguing with you and the others",
			"fight": "in a fist fight with you and the others", "shootout": "in a shootout with you and the others"}[stage]
	}
	return fmt.Sprintf("RIGHT NOW at work (%s): %s turned up %s ago (%s), and they're %s. %s has been told.", cp.Place, cp.Pick.Group, humanAgo(cp.Announced), cp.Pick.Purpose, state, playerName())
}
