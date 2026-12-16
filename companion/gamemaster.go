package main

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The Game Master picks two people standing near each other and has them talk.

var (
	gmPairHistory = map[string][]string{} // pair key -> earlier lines
	gmNext        time.Time
	gmForce       = make(chan struct{}, 1)
)

// gmTopicNext (1.17): the topic the next forced scene is about (the Intel Director's stories); "" = the Game
// Master decides.
var (
	gmTopicMu   sync.Mutex
	gmTopicNext string
	gmPairNext  [2]string
)

func triggerGameMasterTopic(topic, a, b string) {
	gmTopicMu.Lock()
	gmTopicNext, gmPairNext = topic, [2]string{a, b}
	gmTopicMu.Unlock()
	triggerGameMaster()
}

func triggerGameMaster() {
	select {
	case gmForce <- struct{}{}:
	default:
	}
}

func runGameMaster() {
	gmNext = time.Now().Add(45 * time.Second)
	t := time.NewTicker(2 * time.Second)
	for {
		forced := false
		select {
		case <-t.C:
		case <-gmForce:
			forced = true
		}
		c := C()
		if !forced && (!c.GameMaster || time.Now().Before(gmNext) || !isConnected()) {
			continue
		}
		interval := float64(c.GMInterval)
		if interval < 10 {
			interval = 10
		}
		// (1.17) chatty places (bars, restaurants, beaches, shops with staff) get scenes far more often; banks,
		// offices and government buildings less
		if s := currentWorld(); s != nil {
			interval /= placeChatterAround(s)
			if interval < 8 {
				interval = 8
			}
		}
		// ±30% so it doesn't feel clockwork.
		gmNext = time.Now().Add(time.Duration(interval*(0.7+0.6*rand.Float64())) * time.Second)
		if speechBusy() && !forced {
			continue
		}
		f := forced
		requestSpeak(P1Directed, "gm", "Game Master scene", 0, func(t *SpeechTurn) {
			if ok := gmConversation(); !ok && f {
				logf("Game Master: nobody nearby to start a conversation") // (1.26) the log only, no notice
			}
		})
	}
}

func eligibleForGM(p Ped, s *Snapshot) bool {
	return p.Human && !p.Dead && !p.Combat && !p.Flee && !p.Ragdoll && !unconscious(p) && !p.Shoot && !p.Prot && s.distToPlayer(p) <= nearbyR() &&
		!(justPlacedNear(p.ID) && s.distToPlayer(p) > 6) // (2.0.38) someone just put near you: you go to them
}

// gmConversation picks a pair and plays their exchange. Returns false if no pair was found.
func gmConversation() bool {
	s := currentWorld()
	if s == nil {
		return false
	}
	var cands []Ped
	for _, p := range s.Peds {
		if p.PC != 0 && !p.Follower && !p.Guard && s.distToPlayer(p) < 20 {
			return false // a story character right here (not just tagging along): stay out of the scene
		}
	}
	for _, p := range s.Peds {
		if eligibleForGM(p, s) {
			cands = append(cands, p)
		}
	}
	type pair struct {
		a, b Ped
		d    float64
	}
	var pairs []pair
	for i := range cands {
		for j := i + 1; j < len(cands); j++ {
			a, b := cands[i], cands[j]
			d := dist(a.X, a.Y, a.Z, b.X, b.Y, b.Z)
			if d > 9 || a.Veh != b.Veh || isolatedFromPed(a, b) {
				continue
			}
			// (1.17) chatty people (staff at work, people in social places) first; guards last
			ch := (chattiness(a) + chattiness(b)) / 2
			pairs = append(pairs, pair{a, b, (d + 0.3*(s.distToPlayer(a)+s.distToPlayer(b))) / math.Max(0.2, ch)})
		}
	}
	if len(pairs) == 0 {
		return false
	}
	// Random among the best few, so it isn't always the same two.
	for i := 1; i < len(pairs); i++ {
		for j := i; j > 0 && pairs[j].d < pairs[j-1].d; j-- {
			pairs[j], pairs[j-1] = pairs[j-1], pairs[j]
		}
	}
	k := len(pairs)
	if k > 3 {
		k = 3
	}
	pr := pairs[rand.Intn(k)]
	gmTopicMu.Lock()
	forcedTopic, want := gmTopicNext, gmPairNext
	gmTopicNext, gmPairNext = "", [2]string{}
	gmTopicMu.Unlock()
	if want[0] != "" {
		for _, x := range pairs {
			if (x.a.ID == want[0] && x.b.ID == want[1]) || (x.a.ID == want[1] && x.b.ID == want[0]) {
				pr = x
			}
		}
	}
	if !claim(pr.a.ID) {
		return true
	}
	defer release(pr.a.ID)
	if !claim(pr.b.ID) {
		return true
	}
	defer release(pr.b.ID)

	ensureQuickBio(pr.a.ID, 3*time.Second)
	ensureQuickBio(pr.b.ID, 3*time.Second)
	na, nb := npcSnapshot(pr.a.ID), npcSnapshot(pr.b.ID)
	if na.Name == "someone" {
		getNPC(pr.a.ID)
		na = npcSnapshot(pr.a.ID)
	}
	if nb.Name == "someone" {
		getNPC(pr.b.ID)
		nb = npcSnapshot(pr.b.ID)
	}
	key := pr.a.ID + pr.b.ID
	c := C()
	maxLines := c.GMMaxLines
	if maxLines < 2 {
		maxLines = 2
	}
	scene, _ := sceneDescription()
	bioA := bioText(na) + "\nRight now: " + pedState(pr.a)
	bioB := bioText(nb) + "\nRight now: " + pedState(pr.b)
	// (1.18) what each can tell about the other, their usual day, and whether they're out of their area
	extraFor := func(n NPC, me, other Ped) string {
		var x []string
		if t := targetPublicText(me.ID, other.ID); t != "" {
			x = append(x, "What they can tell about the other one: "+t)
		}
		if u := scheduleText(n, s); u != "" {
			x = append(x, "Their usual day:\n"+u)
		}
		if u := unfamiliarText(n, me); u != "" {
			x = append(x, strings.Replace(u, "You're", "They're", 1))
		}
		if len(x) == 0 {
			return ""
		}
		return "\n" + strings.Join(x, "\n")
	}
	bioA += extraFor(na, pr.a, pr.b)
	bioB += extraFor(nb, pr.b, pr.a)
	heard := dialogueText(heardAround(pr.a.X, pr.a.Y, pr.a.Z, 8, 10*time.Minute))
	// SkyrimNet's gamemaster_evaluation role decides whether a scene fits and what it's about.
	topic := forcedTopic
	if topic == "" && roleUsable("gamemaster_evaluation") {
		plan, err := chat("gamemaster_evaluation", []Msg{{Role: "user", Content: renderPrompt("gm_plan.tmpl", map[string]any{
			"World": worldContext(s), "Scene": scene, "Events": eventLines(recentEvents("", 6)), "Heard": heard,
			"A": describePersona(na) + "; " + pedState(pr.a), "B": describePersona(nb) + "; " + pedState(pr.b),
		})}}, na.Name+" & "+nb.Name)
		if err == nil {
			up := strings.ToUpper(strings.TrimSpace(plan))
			if strings.HasPrefix(up, "NONE") {
				publish("gm", "Game Master", "No scene between "+na.Name+" and "+nb.Name, nil)
				return true
			}
			if i := strings.Index(up, "TOPIC:"); i >= 0 {
				topic = strings.TrimSpace(plan[i+6:])
			}
		}
	}
	publish("gm", "Game Master", "Scene: "+na.Name+" and "+nb.Name+map[bool]string{true: " — " + topic, false: ""}[topic != ""], nil)
	maskID := pr.a.ID // neither of them knows the player's name: the scene doesn't either
	if knowsPlayerName(pr.a.ID) || knowsPlayerName(pr.b.ID) {
		maskID = "player"
	}
	out, err := chatL("default", maskPlayerName(maskID, []Msg{{Role: "user", Content: renderPrompt("gm_conversation.tmpl", map[string]any{
		"Setting": renderPrompt("setting.tmpl", nil), "Player": playerName(), "World": worldContext(s), "Scene": scene,
		"Events": eventLines(recentEvents("", 6)), "Heard": heard, "A": bioA, "B": bioB, "Topic": topic,
		"MannerA": mannerFor(na, pr.a.ID), "MannerB": mannerFor(nb, pr.b.ID),
		"History": strings.Join(gmPairHistory[key], "\n"), "MinLines": 2, "MaxLines": maxLines,
		"ThoughtsOn": c.Thoughts, "Familiarity": familiarityText(pr.a.ID, pr.b.ID), "Place": placeMood(pr.a),
	})}}), na.Name+" & "+nb.Name)
	if err != nil {
		publish("system", "", "Game Master AI error: "+err.Error(), nil)
		return true
	}
	gmCall := lastCallFor(na.Name + " & " + nb.Name)
	lines := parseGMLines(out, maxLines)
	if len(lines) == 0 {
		return true
	}
	if c.DialectPass && c.TranslatorScenes {
		lines = dialectGM(na, nb, pr.a.ID, pr.b.ID, lines)
	}
	// Both stop, face each other and keep together while they talk (the conversation package).
	applyTalkPackage(pr.a.ID, pr.b.ID)
	applyTalkPackage(pr.b.ID, pr.a.ID)
	for _, l := range lines {
		if p0Active.Load() > 0 {
			break // the player started talking: the overheard scene stops
		}
		if l.b {
			applyTalkPackage(pr.b.ID, pr.a.ID)
		} else {
			applyTalkPackage(pr.a.ID, pr.b.ID)
		}
		id, n := pr.a.ID, na
		if l.b {
			id, n = pr.b.ID, nb
		}
		l.text = capRoleplay(npcSnapshot(id), stripSpokenNumber(npcSnapshot(id), tameSpanish(npcSnapshot(id), tameFillers(npcSnapshot(id), l.text)), "")) // (1.25) the same filler limits as one-on-one talk; (2.0.61) no phone numbers
		if l.text == "" {
			continue
		}
		if volumeOf(l.tone, false) == "shout" && !strings.HasSuffix(l.text, "!") {
			l.text = strings.TrimRight(l.text, ".?, ") + "!"
		}
		addHistory(id, n.Name, l.text)
		other := pr.b.ID
		if l.b {
			other = pr.a.ID
		}
		addHistory(other, n.Name, l.text)
		addDialogue(id, other, l.text, "gm", false, "")
		keepThought(id, l.thought, l.text, other)
		gmPairHistory[key] = append(gmPairHistory[key], map[bool]string{false: "A", true: "B"}[l.b]+": "+l.text)
		publish("speech", n.Name, l.text, map[string]any{"gm": true, "call": gmCall})
		if volumeOf(l.tone, false) == "shout" {
			go shoutHeard(id, other, l.text)
		}
		sayToneAndWait(id, n.Name, l.text, l.tone, n)
	}
	if len(gmPairHistory[key]) > 16 {
		gmPairHistory[key] = gmPairHistory[key][len(gmPairHistory[key])-16:]
	}
	addMemory(pr.a.ID, "chatted with "+nb.Name)
	addMemory(pr.b.ID, "chatted with "+na.Name)
	return true
}

type gmLine struct {
	b       bool
	text    string
	tone    string
	thought string // 1.17: what they thought right before saying it
}

var gmThoughtRe = regexp.MustCompile(`(?i)^\s*\**\s*([AB])\s*[-–( ]\s*(?:thought|thinks)\s*\)?\s*[:\-–]\s*(.+)$`)

var gmLineRe = regexp.MustCompile(`^\s*\**\s*([AB])\s*\**\s*[:\-–]\s*\**\s*(.+)$`)

func parseGMLines(out string, max int) []gmLine {
	var lines []gmLine
	pending := map[string]string{}
	for _, raw := range strings.Split(out, "\n") {
		if t := gmThoughtRe.FindStringSubmatch(raw); t != nil {
			pending[strings.ToUpper(t[1])] = strings.Trim(strings.TrimSpace(t[2]), "\"*")
			continue
		}
		m := gmLineRe.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		body, tone := splitTone(m[2])
		t := cleanSpeech(body)
		if t == "" {
			continue
		}
		lines = append(lines, gmLine{b: m[1] == "B", text: t, tone: tone, thought: pending[m[1]]})
		delete(pending, m[1])
		if len(lines) >= max {
			break
		}
	}
	return lines
}

// ---------------------------------------------------------------- reacting on their own (1.5)

// runGMReactions: the Game Master doesn't only start NPC-to-NPC chats on a timer: when something is said
// (a vanilla game line, written down from the game's audio) or happens nearby, someone close may answer or
// comment on it by themselves, without the player starting anything.
var gmReactLast time.Time

func runGMReactions() {
	ch := subscribeEvents()
	for e := range ch {
		c := C()
		if !c.GameMaster || !c.GMReactions || !gameActive() {
			continue
		}
		vanilla := e.Type == "vanilla_line"
		if !vanilla && !(e.Source == "builtin" && e.ShortLived && !e.Narrate && e.Importance >= 2) {
			continue
		}
		minGap := time.Duration(c.GMReactGapS) * time.Second
		if time.Since(gmReactLast) < minGap || speechBusy() || rand.Float64() > c.GMReactChance {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		x, y, z := e.X, e.Y, e.Z
		// (1.17) Where it happened: the speaker's own spot and building. People shut in a car or in another building
		// don't hear chatter from there; a real game event (a crash, shots, an explosion: importance 3+) gets
		// through to them. Closest first; for a line said by someone, people who know them are likelier to answer
		// and strangers only sometimes (more in chatty places).
		var orig Ped
		origOK := false
		if e.Originator != "" && e.Originator != "player" {
			orig, origOK = s.ped(e.Originator)
		}
		evIn := s.Player.Interior
		if origOK {
			evIn = intOf(orig)
		}
		bigEvent := !vanilla && e.Importance >= 3
		var best Ped
		bd := 1e9
		for _, p := range s.Peds {
			if !eligibleForGM(p, s) || p.ID == e.Originator || p.ID == e.Target {
				continue
			}
			if !bigEvent && (isolated(p, x, y, z, evIn) || (origOK && isolatedFromPed(p, orig))) {
				continue
			}
			d := dist(p.X, p.Y, p.Z, x, y, z)
			if d >= 12 || s.distToPlayer(p) > nearbyR() {
				continue
			}
			if vanilla && origOK {
				f := familiarity(p.ID, e.Originator)
				if f < 0.5 && rand.Float64() > 0.35*chattiness(p) {
					continue
				}
				d -= 6 * f // someone who knows them answers before a closer stranger
			}
			if d < bd {
				best, bd = p, d
			}
		}
		if bd >= 1e9 {
			continue
		}
		gmReactLast = time.Now()
		to := e.Originator
		if to == "" || (to != "player" && func() bool { p, ok := s.ped(to); return !ok || p.Prot || p.Dead }()) {
			to = "player"
		}
		trigger := e.Text
		if vanilla {
			trigger = e.Text + " (said near you; answer or comment only if you'd naturally do so, briefly)"
		}
		id := best.ID
		requestSpeak(P3Reaction, "", e.Text, 1, func(t *SpeechTurn) {
			getNPC(id)
			npcRespondT(id, to, trigger, 1, t)
		})
	}
}

// ---------------------------------------------------------------- companions (1.13)

// runGMFollowers: every gm_followers_s seconds (10-60, default 30) the Game Master looks at who's with the player
// (followers and bodyguards nearby) and decides whether one of them says something: to the player, to another
// companion, or nothing.
func runGMFollowers() {
	next := time.Now().Add(20 * time.Second)
	for {
		time.Sleep(time.Second)
		c := C()
		if !c.GameMaster || !c.GMFollowers || !gameActive() || time.Now().Before(next) {
			continue
		}
		next = time.Now().Add(time.Duration(c.GMFollowersS) * time.Second)
		if speechBusy() || p0Active.Load() > 0 || storyTalking() {
			continue
		}
		// (2.0.16) not while you're talking with them: the conversation runs itself; this fills the quiet
		if time.Since(lastPlayerLineAt()) < 25*time.Second { // (2.0.31) was 45 s: companions talk more
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		// (2.0.53) nothing going on (nothing happened around in the last 90 s, you haven't said anything for a
		// while): one unprompted companion line every follower_idle_s (4 min by default), not every check-in
		happening := somethingHappened(90 * time.Second)
		if !happening && time.Since(gmIdleTalkAt) < time.Duration(max(30, c.FollowerIdleS))*time.Second {
			continue
		}
		var comps []Ped
		for _, p := range s.Peds {
			if (p.Follower || p.Guard) && !p.Dead && !unconscious(p) && !p.Combat && s.distToPlayer(p) <= nearbyR() {
				comps = append(comps, p)
			}
		}
		// (1.25) each companion has a CHANCE of speaking up at this check-in (gm_followers_chance, scaled by how
		// talkative and extroverted they are); nobody rolls it: nothing is said and no AI call is made.
		var rolled []Ped
		for _, p := range comps {
			if rand.Float64() < talkChance(npcSnapshot(p.ID), c.GMFollowersChance) {
				rolled = append(rolled, p)
			}
		}
		if len(rolled) == 0 {
			continue
		}
		speakers := map[string]bool{}
		for _, p := range rolled {
			speakers[p.ID] = true
		}
		var others []Ped // (2.0.31) up to two people close by who aren't companions
		for _, p := range s.Peds {
			if len(others) >= 2 {
				break
			}
			if p.Human && !p.Dead && !p.Combat && !p.Flee && !p.Follower && !p.Guard && !p.Prot && p.PC == 0 && s.distToPlayer(p) <= 10 {
				others = append(others, p)
			}
		}
		crit := map[string]string{"none": "Nobody says anything right now: nothing worth saying, or they just spoke."}
		type pick struct{ a, b string }
		keys := map[string]pick{}
		cs := map[string]any{}
		for i, a := range comps {
			prof := shortProfile(a, s)
			cs[fmt.Sprintf("c%d", i+1)] = prof
			if !speakers[a.ID] {
				continue // in the scene (others can talk to them), but not the one speaking this time
			}
			k := fmt.Sprintf("c%d_player", i+1)
			crit[k] = fmt.Sprintf("%s says something to %s", prof["name"], playerName())
			keys[k] = pick{a.ID, "player"}
			for j, b := range comps {
				if i != j {
					k2 := fmt.Sprintf("c%d_c%d", i+1, j+1)
					crit[k2] = fmt.Sprintf("%s says something to %s (another companion)", prof["name"], npcName(b.ID))
					keys[k2] = pick{a.ID, b.ID}
				}
			}
			// (2.0.68) on their own: a call on their phone (we hear their side), or muttering to themselves
			k4 := fmt.Sprintf("c%d_phone", i+1)
			if !a.Veh && s.Player.Speed < 0.5 && !s.Player.Veh && time.Since(compPhoneAt) > 6*time.Minute {
				crit[k4] = fmt.Sprintf("%s gets on their phone for a short call with someone from their own life (only now and then, in a lull)", prof["name"])
				keys[k4] = pick{a.ID, "@phone"}
			}
			k5 := fmt.Sprintf("c%d_self", i+1)
			crit[k5] = fmt.Sprintf("%s mutters something to themselves (now and then: a thought out loud)", prof["name"])
			keys[k5] = pick{a.ID, "@self"}
			// (2.0.31) now and then someone else close by (a bartender, a passer-by, someone they know)
			for j, o := range others {
				k3 := fmt.Sprintf("c%d_o%d", i+1, j+1)
				crit[k3] = fmt.Sprintf("%s says something to %s, who's close by (only now and then, when it fits)", prof["name"], npcName(o.ID))
				keys[k3] = pick{a.ID, o.ID}
			}
		}
		scene, _ := sceneDescription()
		state := map[string]any{"companions": cs, "recent_dialogue": recentDialogueState(8), "recent_events": eventLines(recentEvents("", 5)),
			"location": describeLocation(s.Player.X, s.Player.Y, s.Player.Interior), "scene": scene}
		choice, err := decideOrMeta("companion_talk", state, DecisionQuestion{Type: "choice", Criteria: crit,
			Instructions: "You are the Game Master. Decide whether one of the player's companions says something now, and to whom. Companions are people spending time with the player, and being together is the point: they comment on the place and what's around (observations), people passing, what just happened, ask the player questions, share stories from their own life (funny ones too), tease each other. If the player mentioned a plan, they go with it and add to it. They don't push errands, food or drinks, or going somewhere else (least of all right after arriving somewhere) unless the player brought it up. Now and then, in a lull, one of them gets on their phone for a short call or mutters something to themselves, like real people do. The player not talking is normal (they're busy playing): nobody remarks on their silence, calls them quiet, or pushes them to answer a question they let go. Real people out together are quiet a lot of the time: when nothing new has happened, nobody saying anything (none) is usually right. Mostly they talk to the player and to each other (when there are two or more, they often talk to each other); only now and then to someone else close by. Their traits decide how chatty they are. (The Agency lenses may also have given one of them something on their mind: let them raise it.)"}, "Game Master (companions)")
		if err != nil {
			if rand.Float64() < 0.2 {
				continue
			}
			a := rolled[rand.Intn(len(rolled))]
			choice = ""
			for k, v := range keys {
				if v.a == a.ID && v.b == "player" {
					choice = k
				}
			}
		}
		pk, ok := keys[choice]
		if !ok {
			continue
		}
		if !happening {
			gmIdleTalkAt = time.Now()
		}
		if pk.b == "@phone" || pk.b == "@self" {
			companionAside(pk.a, pk.b == "@phone")
			continue
		}
		trig := fmt.Sprintf("(You're spending time with %s. Say something to %s now, naturally: something you notice around you, someone passing, what just happened, a question, a jab or a joke, a story from your own life. Not a new plan, an errand, food, or going somewhere else; not a question you already asked.)", playerName(), npcName(pk.b))
		publish("gm", "Game Master", npcName(pk.a)+" talks to "+npcName(pk.b), nil)
		a, b := pk.a, pk.b
		requestSpeak(P1Directed, "gmf", trig, 0, func(t *SpeechTurn) { npcRespondT(a, b, trig, 1, t) })
	}
}

var gmIdleTalkAt time.Time

var compPhoneAt time.Time // (2.0.68) the last companion phone call (one every 6 minutes at most)

// companionAside (2.0.68): a companion on their own for a moment: a short phone call with someone from their life
// (the phone scenario, and only their side heard), or a thought muttered to themselves.
func companionAside(id string, phone bool) {
	if phone && injuredNow(npcSnapshot(id)) {
		phone = false // (2.0.81) hurt: no phone call, they mutter instead
	}
	who := npcName(id)
	if phone {
		compPhoneAt = time.Now()
		h := bestPhoneScenario()
		if h == 0 {
			h = standCellphone // (2.0.86) stand_cellphone; 0x924F0761 is a pull-up bar here
		}
		sendCmd("ACT", "scenario", id, noID, fmt.Sprintf("%d:%d", h, 22000))
		publish("gm", "Game Master", who+" takes a call", nil)
		trig := fmt.Sprintf("(Your phone: you're on a short call with someone from your own life (a friend, family, work: whoever fits you), not %s. Say your side of it, in the moment, a line or two; we only hear you. Then you'll hang up.)", playerName())
		requestSpeak(P1Directed, "gmf", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
		return
	}
	publish("gm", "Game Master", who+" mutters to themselves", nil)
	trig := "(Mutter something to yourself, under your breath: a thought out loud about something around you or on your mind. Not to anyone; a few words.)"
	requestSpeak(P1Directed, "gmf", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
}

// somethingHappened (2.0.53): an event worth talking about (importance 2+, not just someone talking) in the last d.
func somethingHappened(d time.Duration) bool {
	evMu.Lock()
	defer evMu.Unlock()
	cut := time.Now().Add(-d)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Time.Before(cut) {
			break
		}
		if e.Importance >= 2 && !strings.HasPrefix(e.Type, "dialogue") && e.Kind != "speech" && e.Type != "memory_created" && !strings.HasPrefix(e.Type, "package") {
			return true
		}
	}
	return false
}
