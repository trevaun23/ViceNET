package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Agency (Plugin Hub; after AgencyEngine for SkyrimNet): companions bring things up on their own instead of only
// reacting. Each "lens" asks one question on its own clock; the answer is usually nobody (silence by default).
// When someone has something, that companion gets a private stage direction (only in their own prompt, not an
// event others see) and a cue to raise it with the player. Proposals stay open until the conversation shows
// they happened or were refused.

type agLens struct{ ID, Name, Question string }

var agBuiltinLenses = []agLens{
	// (2.0.68) "aspiration" (their own agenda) made companions push errands: now a story from their life
	{"aspiration", "Stories", "Does one of them have a story from their own life worth telling now, prompted by where you are or what just happened: something funny, wild, embarrassing or touching that happened to them or someone they know?"},
	{"observation", "Observation", "Does one of them notice something around you worth pointing out or remarking on: the place, a person, a car, something odd or funny going on, a memory the place brings back?"},
	{"relationship", "Relationship", "Is something in how one of them feels about someone present (the player or another companion) worth saying now: gratitude, a grudge, attraction, worry?"},
	// (2.0.68) only building on a plan the player brought up: no food runs, errands or new destinations of their own
	{"activity", "Activity", "Did the player mention a plan in the recent conversation, and does one of them have something to add to THAT plan (an idea for it, something they know about the place, how to go about it)? If the player hasn't mentioned a plan: none."},
	{"curiosity", "Curiosity", "Does one of them have a genuine question about the player: their past, what they're up to, why they did something?"},
}

type agTopic struct {
	NPC, Name, Lens, Direction string
	Proposal                   bool
	At                         time.Time
	Resolved                   string
}

var (
	agMu      sync.Mutex
	agNext    = map[string]time.Time{}
	agCool    = map[string]time.Time{}
	agLastCue time.Time
	agCarry   = map[string]agTopic{} // npc id -> what's on their mind (expires)
	agOpen    []*agTopic
	agStats   = map[string][2]int{} // lens -> carried, quiet
	agLastRes time.Time
	// (2.0.9) one ask in flight at a time (several used to finish within seconds of each other and all speak),
	// and "something to do together" kept rare
	agAsking  bool
	agLastAct time.Time // last time the activity lens actually put a suggestion in someone's mouth
	// (1.31) buried topics: everything already raised, by anyone. Never raised again by any companion.
	agBuried     []string
	agNPCLast    = map[string]time.Time{} // (2.0.16) when each companion last got a topic
	agBuriedLoad bool
)

func agFile() string { return filepath.Join(chainDir(), "plugin_agency.json") }

// agBury records a topic as done for good (caller holds agMu).
func agBury(npcName, direction string) {
	agLoadBuried()
	agBuried = append(agBuried, npcName+": "+truncate(direction, 220))
	if len(agBuried) > 60 {
		agBuried = agBuried[len(agBuried)-60:]
	}
	b, _ := json.MarshalIndent(map[string]any{"Buried": agBuried}, "", " ")
	_ = os.WriteFile(agFile(), b, 0o644)
}

func agLoadBuried() {
	if agBuriedLoad {
		return
	}
	agBuriedLoad = true
	if b, err := os.ReadFile(agFile()); err == nil {
		var st struct{ Buried []string }
		if json.Unmarshal(b, &st) == nil {
			agBuried = st.Buried
		}
	}
}

func agBuriedText() string {
	agMu.Lock()
	defer agMu.Unlock()
	agLoadBuried()
	if len(agBuried) == 0 {
		return "(none yet)"
	}
	start := 0
	if len(agBuried) > 30 {
		start = len(agBuried) - 30
	}
	return "- " + strings.Join(agBuried[start:], "\n- ")
}

func agLenses(p *Plugin) []agLens {
	var out []agLens
	for _, l := range agBuiltinLenses {
		if p.on("lens_" + l.ID) {
			out = append(out, l)
		}
	}
	for i, line := range strings.Split(p.str("custom_lenses"), "\n") {
		if i >= 3 {
			break
		}
		if name, q, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(q) != "" {
			out = append(out, agLens{"custom" + fmt.Sprint(i+1), strings.TrimSpace(name), strings.TrimSpace(q)})
		}
	}
	return out
}

func init() {
	registerPlugin(&Plugin{
		ID: "agency", Name: "Agency", Inspired: "AgencyEngine (SkyrimNet)",
		Description: "Companions start topics and proposals on their own: an agenda, how they feel about someone, something to do, a question about you. Silence is the default; each lens has its own clock and cooldown.",
		Settings: []PluginSetting{
			{Key: "lens_aspiration", Label: "Lens: Stories", Help: "(2.0.68) A story from their own life the moment brings up (was: their own agenda, which made companions push errands).", Type: "bool", Default: true},
			{Key: "lens_observation", Label: "Lens: Observation", Help: "(2.0.68) Something around you worth pointing out.", Type: "bool", Default: true},
			{Key: "lens_relationship", Label: "Lens: Relationship", Help: "How they feel about someone present.", Type: "bool", Default: true},
			{Key: "lens_activity", Label: "Lens: Activity", Help: "(2.0.68) Only adds to a plan you mentioned; never a food run, errand or new destination of their own.", Type: "bool", Default: true},
			{Key: "lens_curiosity", Label: "Lens: Curiosity", Help: "A real question about you.", Type: "bool", Default: true},
			{Key: "custom_lenses", Label: "Your own lenses", Help: "Up to 3, one per line: Name: the question asked about the companions.", Type: "textarea", Default: ""},
			{Key: "interval_min", Label: "Each lens asks every (real minutes)", Type: "number", Default: 8.0, Min: 1, Max: 60, Step: 1},
			{Key: "cooldown_min", Label: "After a topic lands, that lens waits (real minutes)", Type: "number", Default: 15.0, Min: 0, Max: 120, Step: 1},
			{Key: "cue_gap_s", Label: "At least (real seconds) between cues, party-wide", Type: "number", Default: 180.0, Min: 10, Max: 1800, Step: 10},
			{Key: "npc_gap_min", Label: "One person brings something up at most every (real minutes)", Help: "(2.0.16) The same companion doesn't start topic after topic.", Type: "number", Default: 8.0, Min: 1, Max: 120, Step: 1},
			{Key: "lull_s", Label: "Only in a lull: nobody's talked to them for (real seconds)", Help: "(2.0.16) While you're talking with someone, the conversation runs itself; Agency waits for a quiet moment.", Type: "number", Default: 75.0, Min: 0, Max: 600, Step: 5},
			{Key: "forcing", Label: "Forcing chance (0-1)", Help: "Chance that a quiet ask still makes someone speak. 0 = only when there's a real reason. Never applies to the Activity lens.", Type: "number", Default: 0.1, Min: 0, Max: 1, Step: 0.05},
			{Key: "activity_gap_min", Label: "Activity lens: at least (minutes) between suggestions", Help: "(2.0.9) \"Let's go do something\" is kept rare: a suggestion, then nothing of the kind for this long.", Type: "number", Default: 20.0, Min: 5, Max: 180, Step: 5},
			{Key: "activity_chance", Label: "Activity lens: chance it asks when it's due (0-1)", Help: "(2.0.9) Even when it's due it usually stays quiet, so plans come up now and then, not on a clock.", Type: "number", Default: 0.3, Min: 0, Max: 1, Step: 0.05},
			{Key: "include_friends", Label: "Also persistent friends nearby (not only followers)", Type: "bool", Default: true},
		},
		Tick: agTick, Context: agContext, Status: agStatus,
		Command: func(p *Plugin, cmd string, args map[string]string) (any, error) {
			if cmd == "ask_now" {
				agMu.Lock()
				for k := range agNext {
					agNext[k] = time.Now()
				}
				agLastCue = time.Time{}
				agMu.Unlock()
				return "asking every lens now", nil
			}
			return nil, fmt.Errorf("unknown command %q", cmd)
		},
	})
}

func agCompanions(p *Plugin) []Ped {
	return pluginNPCsNear(nearbyR(), func(x Ped) bool {
		if x.Follower || x.Guard {
			return true
		}
		if p.on("include_friends") {
			n := npcSnapshot(x.ID)
			lv := relationLevel(getRelation(n.Key, "player"))
			return n.VNID != "" && (lv == "friend" || lv == "close friend" || lv == "confidant" || lv == "partner")
		}
		return false
	})
}

func agTick(p *Plugin) {
	now := time.Now()
	agMu.Lock()
	for id, t := range agCarry {
		if now.Sub(t.At) > 4*time.Minute {
			delete(agCarry, id)
		}
	}
	gapOK := now.Sub(agLastCue) >= time.Duration(p.num("cue_gap_s"))*time.Second && !agAsking
	agMu.Unlock()
	agResolve(p)
	if !gapOK || speechBusy() || p0Active.Load() > 0 || storyTalking() {
		return
	}
	// (2.0.16) only in a lull, and each person at most every npc_gap_min
	if time.Since(lastPlayerLineAt()) < time.Duration(p.num("lull_s"))*time.Second {
		return
	}
	var comps []Ped
	for _, c := range agCompanions(p) {
		n := npcSnapshot(c.ID)
		agMu.Lock()
		last := agNPCLast[c.ID]
		agMu.Unlock()
		if time.Since(last) < time.Duration(p.num("npc_gap_min")*float64(time.Minute)) || time.Since(n.LastTalk) < 20*time.Second {
			continue
		}
		if justPlacedNear(c.ID) && !(n.Following || n.Guard) { // (2.0.38) put near you: you go to them
			continue
		}
		comps = append(comps, c)
	}
	if len(comps) == 0 {
		return
	}
	iv := time.Duration(p.num("interval_min") * float64(time.Minute))
	for _, l := range agLenses(p) {
		agMu.Lock()
		due := agNext[l.ID].IsZero() || now.After(agNext[l.ID])
		cool := now.Before(agCool[l.ID])
		if due {
			agNext[l.ID] = now.Add(iv)
		}
		agMu.Unlock()
		if !due || cool {
			continue
		}
		// (2.0.8) already on the way somewhere (a ride in progress, or about to be once the destination's
		// settled): don't pitch a brand new activity mid-trip. The other lenses (aspiration, relationship,
		// curiosity) are just something to bring up, not a competing plan, so they're still fine here.
		if l.ID == "activity" && !agActivityOK(p) {
			continue
		}
		agMu.Lock()
		agAsking = true
		agMu.Unlock()
		go func(l agLens) {
			defer func() { agMu.Lock(); agAsking = false; agMu.Unlock() }()
			agAsk(p, l, comps)
		}(l)
		return // one ask at a time
	}
}

func agAsk(p *Plugin, l agLens, comps []Ped) {
	s := currentWorld()
	var people []string
	byName := map[string]string{}
	for _, c := range comps {
		n := npcSnapshot(c.ID)
		l := fmt.Sprintf("- %s: %s", n.Name, truncate(strings.ReplaceAll(bioText(n), "\n", " "), 400))
		if k := playerKnownText(n); k != "" {
			l += "\n  " + strings.ReplaceAll(k, "\n", "\n  ") // (2.0.16) what they already know / already asked
		}
		people = append(people, l)
		byName[strings.ToLower(n.Name)] = c.ID
	}
	ride, inRide := playerRideNow()
	committed := ""
	if inRide {
		what := "driving " + playerName() + " somewhere right now"
		if ride.DestName != "" {
			what = "driving " + playerName() + " to " + ride.DestName + " right now"
		}
		committed = "\nAlready in progress: " + what + ". Whatever comes up should fit that (conversation, catching up, something on their mind), not compete with it - don't propose a different activity or destination; that can wait until this trip's over."
	}
	prompt := fmt.Sprintf(`%s

You decide whether one of %s's companions brings something up on their own right now.
Lens (%s): %s

## Companions
%s

## Where and when
%s%s

## Recent conversation
%s

## Recent events
%s

## Buried topics (already raised; by ANYONE, never again)
%s

Reply with JSON only: {"speaker": "exact name, or none", "direction": "a private stage direction for them, second person: what's on your mind and why now", "proposal": true if they will propose doing something}
Companions are talkative: usually one of them has something, from their bio, the relationship, the place or the moment. Answer none only when nothing at all fits.
Things they already did lately are done (a drink they got, a stop they made): don't send them to do it again.
Being together is the point. Never their own errand, food, drinks or going somewhere else (least of all right after you got somewhere): only what builds on a plan the player brought up.
Never a question whose answer they already have (listed under each companion: what the player told them) or one they already asked: that's the most annoying thing a companion can do. A plan or suggestion right after another one is also too much: if they just made plans, answer none.
Never pick a buried topic or a reworded version of one, for any companion (another person raising the same thing is still a repeat). Pick something new or answer none.
A proposal is a question or a suggestion the player can turn down. Never assume the player agreed to anything, said yes earlier, or owes anyone: nothing is planned until they say so. Nobody feels guilty or awkward about the player waiting while they do something: friends wait for each other, no tension about it.`,
		renderPrompt("setting", nil), playerName(), l.Name, l.Question, strings.Join(people, "\n"), worldContext(s), committed,
		dialogueText(heardAround(s.Player.X, s.Player.Y, s.Player.Z, 10, 10*time.Minute)), eventLines(recentEvents("", 5)), agBuriedText())
	out, err := chat("default", []Msg{{Role: "user", Content: prompt}}, "Agency: "+l.Name)
	var r struct {
		Speaker, Direction string
		Proposal           bool
	}
	if err == nil {
		_ = json.Unmarshal([]byte(jsonObjRe.FindString(out)), &r)
	}
	id := byName[strings.ToLower(strings.TrimSpace(r.Speaker))]
	if id == "" && l.ID != "activity" && rand.Float64() < p.num("forcing") && len(comps) > 0 {
		id = comps[rand.Intn(len(comps))].ID
		r.Direction = "Something about " + strings.ToLower(l.Name) + " has been on your mind; bring it up."
	}
	agMu.Lock()
	st := agStats[l.ID]
	if id == "" || strings.TrimSpace(r.Direction) == "" {
		st[1]++
		agStats[l.ID] = st
		agMu.Unlock()
		return
	}
	st[0]++
	agStats[l.ID] = st
	if l.ID == "activity" {
		agLastAct = time.Now()
	}
	t := agTopic{NPC: id, Name: npcName(id), Lens: l.Name, Direction: strings.TrimSpace(r.Direction), Proposal: r.Proposal, At: time.Now()}
	agCarry[id] = t
	agBury(t.Name, t.Direction)
	if r.Proposal {
		agOpen = append(agOpen, &t)
	}
	agCool[l.ID] = time.Now().Add(time.Duration(p.num("cooldown_min") * float64(time.Minute)))
	agLastCue = time.Now()
	agNPCLast[id] = time.Now()
	agMu.Unlock()
	publish("gm", "Agency", fmt.Sprintf("%s (%s): %s", t.Name, l.Name, t.Direction), nil)
	trig := "(Something's on your mind and you bring it up now, in your own words, to " + playerName() + ". Don't announce it; just start talking. If it's a suggestion, ask: they haven't agreed to anything yet.)"
	requestSpeak(P1Directed, "agency", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, "player", trig, 1, ts) })
}

// agActivityOK (2.0.9): "something to do together" only now and then, and never over the top of something
// already going on: not within activity_gap_min of the last one, only activity_chance of the times it's due,
// not while an earlier suggestion is still open, not mid-ride or with a visit on its way, not with a plan
// already made for the next couple of hours, not while the player's wanted or fighting.
func agActivityOK(p *Plugin) bool {
	agMu.Lock()
	recent := time.Since(agLastAct) < time.Duration(p.num("activity_gap_min")*float64(time.Minute))
	open := false
	for _, t := range agOpen {
		if t.Resolved == "" {
			open = true
		}
	}
	agMu.Unlock()
	if recent || open || rand.Float64() >= p.num("activity_chance") {
		return false
	}
	if _, inRide := playerRideNow(); inRide {
		return false
	}
	if s := currentWorld(); s != nil && (s.Player.Wanted > 0 || s.Player.Combat) {
		return false
	}
	visitMu.Lock()
	for _, v := range visits {
		if v.State != "arrived" && v.State != "failed" && time.Since(v.Started) < 10*time.Minute {
			visitMu.Unlock()
			return false
		}
	}
	visitMu.Unlock()
	if now, ok := gameNowT(); ok {
		phoneMu.Lock()
		for _, m := range phoneData.Meetings {
			if m.State == "scheduled" && m.At.After(now) && m.At.Sub(now) < 2*time.Hour {
				phoneMu.Unlock()
				return false
			}
		}
		phoneMu.Unlock()
	}
	return true
}

// agResolve: open proposals are checked against the conversation every few minutes (happened / refused / open).
func agResolve(p *Plugin) {
	agMu.Lock()
	if len(agOpen) == 0 || time.Since(agLastRes) < 4*time.Minute {
		agMu.Unlock()
		return
	}
	agLastRes = time.Now()
	open := append([]*agTopic(nil), agOpen...)
	agMu.Unlock()
	go func() {
		var list []string
		for i, t := range open {
			list = append(list, fmt.Sprintf("%d. %s proposed: %s", i+1, t.Name, t.Direction))
		}
		out, err := chatMin("meta", []Msg{{Role: "user", Content: "Recent conversation:\n" + strings.Join(recentDialogueState(30), "\n") +
			"\n\nOpen proposals:\n" + strings.Join(list, "\n") + "\n\nFor each, did it happen, was it refused, or is it still open? Reply JSON only: {\"1\": \"happened|refused|open\", ...}"}}, "Agency resolve", 400)
		if err != nil {
			return
		}
		var m map[string]string
		_ = json.Unmarshal([]byte(jsonObjRe.FindString(out)), &m)
		agMu.Lock()
		defer agMu.Unlock()
		var keep []*agTopic
		for i, t := range open {
			v := m[fmt.Sprint(i+1)]
			if v == "happened" || v == "refused" || time.Since(t.At) > time.Hour {
				t.Resolved = v
				continue
			}
			keep = append(keep, t)
		}
		agOpen = keep
	}()
}

func agContext(p *Plugin, id string) []string {
	agMu.Lock()
	defer agMu.Unlock()
	var out []string
	if t, ok := agCarry[id]; ok {
		out = append(out, "(private, only you know) "+t.Direction)
	}
	for _, t := range agOpen {
		if t.NPC == id {
			out = append(out, "You suggested this earlier and "+playerName()+" has NOT agreed to it: "+truncate(t.Direction, 200)+". Don't act as if they did, and don't bring it up again unless they do.")
		}
	}
	return out
}

func agStatus(p *Plugin) map[string]any {
	agMu.Lock()
	defer agMu.Unlock()
	lenses := []map[string]any{}
	for _, l := range agLenses(p) {
		st := agStats[l.ID]
		next := "now"
		if t := agNext[l.ID]; time.Until(t) > 0 {
			next = time.Until(t).Round(time.Second).String()
		}
		lenses = append(lenses, map[string]any{"lens": l.Name, "carried": st[0], "quiet": st[1], "next_ask": next,
			"cooldown": func() string {
				if d := time.Until(agCool[l.ID]); d > 0 {
					return d.Round(time.Second).String()
				}
				return ""
			}()})
	}
	var open []map[string]any
	for _, t := range agOpen {
		open = append(open, map[string]any{"npc": t.Name, "proposal": t.Direction, "age": time.Since(t.At).Round(time.Second).String()})
	}
	var carry []map[string]any
	for _, t := range agCarry {
		carry = append(carry, map[string]any{"npc": t.Name, "lens": t.Lens, "direction": t.Direction})
	}
	agLoadBuried()
	return map[string]any{"lenses": lenses, "open_proposals": open, "on_their_minds": carry, "buried_topics": len(agBuried)}
}
