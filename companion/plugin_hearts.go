package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Vice Hearts (1.22, after M.A.R.A.S. for SkyrimNet): romance, dating, marriage, affairs and NPC couples for
// Vice City. Written for ViceNet from scratch, with only what GTA VI can really do (no houses, children, buffs or
// shops: the game has none of that for NPCs). What it does:
//   - a relationship ladder for you and anyone, and between NPCs: hookup (casual lovers) / dating / engaged /
//     married, and the ways out: ex-lover, ex, jilted, divorced;
//   - affection (0-100) per partner: talking in person, texting, BuckMe, gifts and dates out together raise it
//     (with a daily cap), neglect wears it down; moods happy / content / unhappy / estranged; an estranged
//     partner gives you three game days, then leaves (a divorce comes with a settlement they ask for);
//   - proposals are judged (affection, time together, what you've got, their class and temperament) and the
//     odds go into their prompt; an NPC asking YOU is a choice in the game's own HUD (Accept / Decline);
//   - exclusive or open; affairs are secret: get seen with someone else by your partner and you're caught;
//     a side lover or a friend can expose you; confess, forgive or end it;
//   - couples the game spawned together (walking side by side) become real couples, and background
//     matchmaking pairs up people you know; couples bicker and flirt as Game Master scenes;
//   - every NPC's prompt gets their relationships from their own perspective (secrets only to who knows).

type hrtPair struct {
	A         string    `json:"a"` // keys, A < B ("player" or an NPC record key)
	B         string    `json:"b"`
	AName     string    `json:"a_name"`
	BName     string    `json:"b_name"`
	Status    string    `json:"status"` // hookup | dating | engaged | married | ex_lover | ex | jilted | divorced
	Open      bool      `json:"open,omitempty"`
	Secret    bool      `json:"secret,omitempty"` // an affair the other partners don't know about
	KnownBy   []string  `json:"known_by,omitempty"`
	Affection float64   `json:"affection"` // the NPC's for the player (player pairs); the pair's (NPC pairs)
	Since     time.Time `json:"since"`
	SinceGame time.Time `json:"since_game"`
	LastTouch time.Time `json:"last_touch"`         // real time of the last real contact
	DayKey    string    `json:"day_key"`            // game date the daily gain counts for
	DayGain   float64   `json:"day_gain"`           // gained this game day
	Estranged time.Time `json:"estranged"`          // game time affection fell under 25
	Settle    int       `json:"settle"`             // a divorce settlement asked for ($)
	Imported  bool      `json:"imported,omitempty"` // a couple the game spawned together
	HowMet    string    `json:"how_met,omitempty"`  // 1.31: how they met (a backstory for couples the game made)
	Together  string    `json:"together,omitempty"` // 1.31: how long they've been together ("about 6 years")
}

type hrtState struct {
	Pairs     map[string]*hrtPair `json:"pairs"`
	Log       []string            `json:"log"`
	LastMatch time.Time           `json:"last_match"`
	Seen      map[string]int      `json:"seen"` // key -> last Bucked / item count seen
	Items     map[string]int      `json:"items"`
	Dates     map[string]float64  `json:"dates"` // key -> seconds out together at a date place today
	DateDay   map[string]string   `json:"date_day"`
	Checked   map[string]bool     `json:"checked"` // pairs out together already considered as a couple
	lastDL    int64
}

var (
	hrtMu     sync.Mutex
	hrt       = hrtState{Pairs: map[string]*hrtPair{}, Seen: map[string]int{}, Items: map[string]int{}, Dates: map[string]float64{}, DateDay: map[string]string{}, Checked: map[string]bool{}}
	hrtLoaded bool
	hrtSaved  time.Time
)

var hrtActive = map[string]bool{"hookup": true, "dating": true, "engaged": true, "married": true}
var hrtExclusive = map[string]bool{"dating": true, "engaged": true, "married": true}
var hrtWords = map[string]string{"hookup": "casual lovers (hooking up)", "dating": "dating", "engaged": "engaged", "married": "married",
	"ex_lover": "ex-lovers", "ex": "exes (broke up)", "jilted": "jilted (the engagement was called off)", "divorced": "divorced"}

func hrtFile() string { return filepath.Join(chainDir(), "plugin_hearts.json") }

func hrtLoad() {
	if hrtLoaded {
		return
	}
	hrtLoaded = true
	if b, err := os.ReadFile(hrtFile()); err == nil {
		var st hrtState
		if json.Unmarshal(b, &st) == nil && st.Pairs != nil {
			hrt.Pairs, hrt.Log, hrt.LastMatch = st.Pairs, st.Log, st.LastMatch
			for _, m := range []*map[string]int{&st.Seen, &st.Items} {
				if *m == nil {
					*m = map[string]int{}
				}
			}
			hrt.Seen, hrt.Items = st.Seen, st.Items
			if st.Checked != nil {
				hrt.Checked = st.Checked
			}
		}
	}
}

func hrtSave() {
	b, _ := json.MarshalIndent(hrt, "", " ")
	_ = os.WriteFile(hrtFile(), b, 0o644)
	hrtSaved = time.Now()
}

func hrtKey(a, b string) (string, string, string) {
	if b < a {
		a, b = b, a
	}
	return a + "|" + b, a, b
}

func hrtName(key string) string {
	if key == "player" {
		return playerName()
	}
	if n, ok := personaByKey(key); ok {
		return n.Name
	}
	return key
}

func hrtNote(s string) {
	hrt.Log = append(hrt.Log, time.Now().Format("15:04")+"  "+s)
	if len(hrt.Log) > 40 {
		hrt.Log = hrt.Log[len(hrt.Log)-40:]
	}
	publish("action", "Vice Hearts", s, nil)
}

func hrtGet(a, b string) *hrtPair {
	k, _, _ := hrtKey(a, b)
	return hrt.Pairs[k]
}

func hrtOther(p *hrtPair, me string) string {
	if p.A == me {
		return p.B
	}
	return p.A
}

// hrtPartners: the active relationships of one person.
func hrtPartners(key string) []*hrtPair {
	var out []*hrtPair
	for _, p := range hrt.Pairs {
		if (p.A == key || p.B == key) && hrtActive[p.Status] {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return hrtRank(out[i].Status) > hrtRank(out[j].Status) })
	return out
}

func hrtRank(s string) int {
	return map[string]int{"hookup": 1, "dating": 2, "engaged": 3, "married": 4}[s]
}

// hrtSet: a relationship changes. Cheating is worked out here: a new relationship while one of them is in an
// exclusive, closed one becomes a secret affair.
func hrtSet(a, b, status, why string) *hrtPair {
	k, x, y := hrtKey(a, b)
	p := hrt.Pairs[k]
	if p == nil {
		p = &hrtPair{A: x, B: y, Affection: 55, Since: time.Now(), LastTouch: time.Now()}
		hrt.Pairs[k] = p
	}
	p.AName, p.BName = hrtName(x), hrtName(y)
	old := p.Status
	p.Status = status
	if hrtActive[status] && !hrtActive[old] {
		p.Since = time.Now()
		if t, ok := gameNowT(); ok {
			p.SinceGame = t
		}
		// an affair: someone in an exclusive, closed relationship elsewhere
		p.Secret = false
		for _, who := range []string{x, y} {
			for _, q := range hrtPartners(who) {
				if q != p && hrtExclusive[q.Status] && !q.Open {
					p.Secret = true
					p.KnownBy = []string{x, y}
				}
			}
		}
	}
	if !hrtActive[status] {
		p.Secret, p.Open = false, false
	}
	if status == "married" || status == "engaged" {
		p.Secret = false
	}
	msg := fmt.Sprintf("%s & %s: %s", p.AName, p.BName, hrtWords[status])
	if why != "" {
		msg += " (" + why + ")"
	}
	hrtNote(msg)
	text := fmt.Sprintf("%s and %s are now %s", p.AName, p.BName, hrtWords[status])
	if p.Secret {
		text += " (secretly)"
	}
	for _, who := range []string{x, y} {
		if who != "player" {
			addMemory(who, text+".")
		}
	}
	if !p.Secret {
		go emitEvent("relationship_changed", map[string]any{"a": p.AName, "b": p.BName, "status": status, "was": old}, x, y,
			EmitOpts{Text: text, Importance: 4})
	}
	hrtSave()
	return p
}

// hrtMood: happy / content / unhappy / estranged.
func hrtMood(a float64) string {
	switch {
	case a >= 75:
		return "happy"
	case a >= 50:
		return "content"
	case a >= 25:
		return "unhappy"
	}
	return "estranged"
}

// hrtGain: affection for the player from a real interaction, capped per game day.
func hrtGain(p *hrtPair, amt float64, capDay float64) {
	day := ""
	if t, ok := gameNowT(); ok {
		day = t.Format("2006-01-02")
	}
	if p.DayKey != day {
		p.DayKey, p.DayGain = day, 0
	}
	if amt > 0 {
		amt = math.Min(amt, math.Max(0, capDay-p.DayGain))
		p.DayGain += amt
	}
	p.Affection = math.Max(0, math.Min(100, p.Affection+amt))
	p.LastTouch = time.Now()
}

// ---- class and temperament (for proposals and matchmaking)

func hrtClass(n NPC) int {
	switch wealthOf(n, 0) {
	case "none":
		return 0
	case "low":
		return 1
	case "high":
		return 3
	}
	return 2
}

func hrtTemper(n NPC) string {
	t := strings.ToLower(strings.Join(n.Traits, " "))
	switch {
	case strings.Contains(t, "flirty") || strings.Contains(t, "romantic"):
		return "romantic"
	case strings.Contains(t, "suspicious") || strings.Contains(t, "short-tempered") || strings.Contains(t, "jealous"):
		return "jealous"
	case strings.Contains(t, "boastful") || strings.Contains(t, "snob"):
		return "proud"
	case strings.Contains(t, "laid-back") || strings.Contains(t, "independent"):
		return "independent"
	}
	return "humble"
}

// hrtOdds: how likely this NPC says yes to the next step with the player (0..1) and why.
func hrtOdds(n NPC, step string) (float64, []string) {
	p := hrtGet(n.Key, "player")
	r := getRelation(n.Key, "player")
	aff := 40 + r.Affinity/3
	known := time.Since(r.First)
	if p != nil {
		aff = p.Affection
		known = time.Since(p.Since)
	}
	base := map[string]float64{"hookup": 0.35, "dating": 0.3, "engaged": 0.15, "married": 0.6}[step]
	var why []string
	o := base + (aff-50)/100
	why = append(why, fmt.Sprintf("affection %.0f", aff))
	if known > 2*time.Hour {
		o += 0.1
		why = append(why, "you've known each other a while")
	} else if step == "engaged" {
		o -= 0.2
		why = append(why, "it's too soon")
	}
	// (2.0.33) friends are open to more: a friend or close friend of the player starts from goodwill
	switch relationLevel(r) {
	case "confidant": // (2.0.64)
		o += 0.4
		why = append(why, "you trust them absolutely")
	case "close friend":
		o += 0.25
		why = append(why, "you're close")
	case "friend":
		o += 0.15
		why = append(why, "you're friends")
	}
	switch hrtTemper(n) {
	case "romantic":
		o += 0.1
		why = append(why, "a romantic")
	case "proud":
		o -= 0.1
		why = append(why, "proud: wants someone who's somebody")
	case "independent":
		if step != "hookup" {
			o -= 0.1
			why = append(why, "independent")
		}
	}
	if hrtClass(n) == 3 {
		o -= 0.05
		why = append(why, "well off: picky")
	}
	for _, q := range hrtPartners(n.Key) {
		if q.A != "player" && q.B != "player" && hrtExclusive[q.Status] {
			o -= 0.35
			why = append(why, "already with "+hrtName(hrtOther(q, n.Key)))
		}
	}
	return math.Max(0.02, math.Min(0.97, o)), why
}

func init() {
	registerPlugin(&Plugin{
		ID: "hearts", Name: "Vice Hearts", Inspired: "M.A.R.A.S.",
		Description: "Romance, dating, marriage, affairs and breakups with anyone, and NPC couples living their own soap opera: affection with moods, proposals that are judged, exclusive or open, secret affairs that get caught, divorce settlements.",
		Settings: []PluginSetting{
			{Key: "player_romance", Label: "Romance with the player", Type: "bool", Default: true},
			{Key: "npc_couples", Label: "NPC couples: people the game spawned together become couples", Type: "bool", Default: true},
			{Key: "matchmaking", Label: "Background matchmaking between people you know", Type: "bool", Default: true},
			{Key: "match_min", Label: "Matchmaking every (real minutes)", Type: "number", Default: 90.0, Min: 2, Max: 600, Step: 1},
			{Key: "affairs", Label: "Affairs and getting caught", Type: "bool", Default: true},
			{Key: "decay", Label: "Neglect lowers affection", Type: "bool", Default: true},
			{Key: "decay_h", Label: "Affection drops 3 per real hour of play after this many real hours without contact", Type: "number", Default: 8.0, Min: 0.5, Max: 48, Step: 0.5},
			{Key: "daily_cap", Label: "Most affection gained per game day", Type: "number", Default: 12.0, Min: 2, Max: 50, Step: 1},
			{Key: "ultimatum_days", Label: "An estranged partner leaves after (game days)", Type: "number", Default: 3.0, Min: 1, Max: 14, Step: 1},
			{Key: "settlements", Label: "Divorce settlements", Help: "A divorced spouse asks for a share; with Sever on it's a debt they collect.", Type: "bool", Default: true},
			{Key: "banter", Label: "Couples talk as Game Master scenes", Type: "bool", Default: true},
		},
		Actions: hrtActions, Tick: hrtTick, Context: hrtContext, Status: hrtStatus,
		Command: func(p *Plugin, cmd string, args map[string]string) (any, error) {
			hrtMu.Lock()
			defer hrtMu.Unlock()
			hrtLoad()
			switch cmd {
			case "match_now":
				hrt.LastMatch = time.Time{}
				return "matchmaking on the next tick", nil
			case "reset":
				hrt.Pairs = map[string]*hrtPair{}
				hrt.Checked = map[string]bool{}
				hrtSave()
				return "all relationships cleared", nil
			}
			return nil, fmt.Errorf("unknown command %q", cmd)
		},
	})
}

// ---- actions (said in conversation; the speaker is the NPC)

func hrtActions() []*ActionDef {
	pl := pluginByID("hearts")
	with := func(n NPC) *hrtPair {
		hrtMu.Lock()
		defer hrtMu.Unlock()
		hrtLoad()
		if p := hrtGet(n.Key, "player"); p != nil {
			c := *p
			return &c
		}
		return nil
	}
	status := func(n NPC) string {
		if p := with(n); p != nil {
			return p.Status
		}
		return ""
	}
	adult := func(n NPC) bool { a := ageOf(n); return a == 0 || a >= 18 }
	romance := func(n NPC) bool { return pl.on("player_romance") && !n.Police && adult(n) }
	near := func(pd Ped, s *Snapshot) bool { return s != nil && s.distToPlayer(pd) < 25 }
	step := func(n NPC, to, why string) string {
		hrtMu.Lock()
		hrtLoad()
		p := hrtSet(n.Key, "player", to, why)
		if to == "dating" || to == "engaged" || to == "married" {
			hrtGain(p, 8, 100)
		}
		secret := p.Secret
		hrtMu.Unlock()
		msg := map[string]string{"hookup": "You and " + n.Name + " are hooking up", "dating": "You're dating " + n.Name, "engaged": "You're engaged to " + n.Name, "married": "You married " + n.Name}[to]
		if secret {
			msg += " (behind someone's back)"
		}
		uiBig(strings.ToUpper(hrtWords[to]), msg)
		return ""
	}
	end := func(n NPC, to, why string) string {
		hrtMu.Lock()
		hrtLoad()
		p := hrtSet(n.Key, "player", to, why)
		p.Affection = math.Max(0, p.Affection-30)
		hrtSave()
		hrtMu.Unlock()
		uiBig("IT'S OVER", n.Name+": "+hrtWords[to])
		return ""
	}
	// an NPC asks the player: a choice in the game's HUD
	ask := func(n NPC, to, question string) string {
		go uiChoice(strings.ToUpper(n.Name), question, []string{"Accept", "Decline"}, 12, func(a int) {
			switch a {
			case 1:
				step(n, to, n.Name+" asked")
				trig := fmt.Sprintf("(%s said YES to being %s with you. React, in person.)", playerName(), hrtWords[to])
				requestSpeak(P1Directed, "hearts-yes", trig, 0, func(ts *SpeechTurn) { npcRespondT(n.ID, "player", trig, 1, ts) })
			case 2:
				hrtMu.Lock()
				if p := hrtGet(n.Key, "player"); p != nil {
					p.Affection = math.Max(0, p.Affection-8)
					hrtSave()
				}
				hrtMu.Unlock()
				addMemory(n.Key, playerName()+" turned you down when you asked them to be "+hrtWords[to]+".")
				trig := fmt.Sprintf("(%s just turned you down: they don't want to be %s with you. React.)", playerName(), hrtWords[to])
				requestSpeak(P1Directed, "hearts-no", trig, 0, func(ts *SpeechTurn) { npcRespondT(n.ID, "player", trig, 1, ts) })
			}
		})
		return ""
	}
	return []*ActionDef{
		{Name: "AgreeToHookUp", Category: "Romance", Description: "Agree to (or suggest) a casual, no-strings thing with the player: lovers, not a couple.",
			Effect: "you become casual lovers", When: "you're into the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				return romance(n) && near(pd, s) && (status(n) == "" || status(n) == "ex_lover")
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string { return step(n, "hookup", "agreed") }},
		{Name: "AgreeToDate", Category: "Romance", Description: "Say yes when the player asks you out / to be exclusive (or when you two decide to go steady).",
			Effect: "you start dating the player", When: "single or casual with the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				st := status(n)
				return romance(n) && near(pd, s) && (st == "" || st == "hookup" || st == "ex" || st == "ex_lover")
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string { return step(n, "dating", "agreed") }},
		{Name: "AskPlayerOut", Category: "Romance", Description: "Ask the player to go steady with you (they answer Yes or No).",
			Effect: "the player gets the question", When: "you've been seeing them or you really like them",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				st := status(n)
				return romance(n) && near(pd, s) && (st == "hookup" || st == "")
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				return ask(n, "dating", n.Name+" asks you to go steady.")
			}},
		{Name: "AcceptProposal", Category: "Romance", Description: "Say yes when the player proposes marriage.",
			Effect: "you're engaged", When: "dating the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return romance(n) && near(pd, s) && status(n) == "dating" },
			run:      func(s *Snapshot, n NPC, prm map[string]string) string { return step(n, "engaged", "said yes") }},
		{Name: "ProposeToPlayer", Category: "Romance", Description: "Propose marriage to the player (they answer).",
			Effect: "the player gets the proposal", When: "dating a while and happy",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				p := with(n)
				return romance(n) && near(pd, s) && p != nil && p.Status == "dating" && p.Affection >= 70
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				return ask(n, "engaged", n.Name+" is proposing to you.")
			}},
		{Name: "Marry", Category: "Romance", Description: "Get married to the player, here and now (you've been engaged at least a game day and you both want it).",
			Effect: "you're married", When: "engaged a game day or more",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				p := with(n)
				if !romance(n) || !near(pd, s) || p == nil || p.Status != "engaged" {
					return false
				}
				t, ok := gameNowT()
				return ok && !p.SinceGame.IsZero() && t.Sub(p.SinceGame) >= 24*time.Hour
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string { return step(n, "married", "the wedding") }},
		{Name: "BreakUp", Category: "Romance", Description: "End it with the player (dating or casual).",
			Effect: "you split up", When: "dating or hooking up with the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { st := status(n); return st == "dating" || st == "hookup" },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				to := "ex"
				if status(n) == "hookup" {
					to = "ex_lover"
				}
				return end(n, to, "broke it off")
			}},
		{Name: "CallOffEngagement", Category: "Romance", Description: "Call off your engagement to the player.",
			Effect: "the engagement is off", When: "engaged to the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return status(n) == "engaged" },
			run:      func(s *Snapshot, n NPC, prm map[string]string) string { return end(n, "jilted", "called it off") }},
		{Name: "Divorce", Category: "Romance", Description: "Divorce the player.", Effect: "you're divorced (and you may want a settlement)", When: "married to the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return status(n) == "married" },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				end(n, "divorced", "divorce")
				hrtSettle(n)
				return ""
			}},
		{Name: "OpenRelationship", Category: "Romance", Description: "Agree to (or ask for) an open relationship: you can both see other people.",
			Effect: "seeing others isn't cheating anymore", When: "in an exclusive relationship with the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				p := with(n)
				return p != nil && hrtExclusive[p.Status] && !p.Open && hrtTemper(n) != "jealous"
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				hrtMu.Lock()
				if p := hrtGet(n.Key, "player"); p != nil {
					p.Open = true
					hrtNote(n.Name + " & " + playerName() + ": open relationship")
					hrtSave()
				}
				hrtMu.Unlock()
				uiToast("Open relationship with " + n.Name)
				return ""
			}},
		{Name: "CloseRelationship", Category: "Romance", Description: "Make it exclusive again: no more seeing other people.",
			Effect: "exclusive again", When: "in an open relationship with the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { p := with(n); return p != nil && p.Open },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				hrtMu.Lock()
				if p := hrtGet(n.Key, "player"); p != nil {
					p.Open = false
					hrtSave()
				}
				hrtMu.Unlock()
				uiToast("Exclusive again with " + n.Name)
				return ""
			}},
		{Name: "ConfessAffair", Category: "Romance", Params: `{"partner": "who you're confessing to (the player, or a name)"}`,
			Description: "Confess that you've been seeing someone behind your partner's back.", Effect: "your partner learns about the affair", When: "you're having a secret affair",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return pl.on("affairs") && hrtHasSecret(n.Key) },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				hrtReveal(n.Key, "", "confessed")
				return ""
			}},
		{Name: "ExposeAffair", Category: "Romance", Params: `{"cheater": "who is cheating"}`,
			Description: "Tell the player (or someone) that their partner is cheating, if you know it.", Effect: "the secret's out", When: "you know about someone's affair",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return pl.on("affairs") && near(pd, s) && hrtKnowsSecret(n.Key) },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				hrtReveal("", n.Key, "exposed by "+n.Name)
				return ""
			}},
		{Name: "ForgiveAffair", Category: "Romance", Description: "Forgive your partner (the player) for cheating, and stay together.", Effect: "you stay together, hurt", When: "you found out the player cheated on you",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return hrtWasCheated(n.Key) },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				hrtMu.Lock()
				if p := hrtGet(n.Key, "player"); p != nil {
					p.Affection = math.Max(0, p.Affection-5)
				}
				hrtClearCheated(n.Key)
				hrtSave()
				hrtMu.Unlock()
				addMemory(n.Key, "You forgave "+playerName()+" for cheating on you. You haven't forgotten.")
				return ""
			}},
	}
}

// ---- secrets

func hrtHasSecret(key string) bool {
	hrtMu.Lock()
	defer hrtMu.Unlock()
	hrtLoad()
	for _, p := range hrt.Pairs {
		if p.Secret && hrtActive[p.Status] && (p.A == key || p.B == key) {
			return true
		}
	}
	return false
}

// hrtKnowsSecret: someone who isn't in the affair knows about it.
func hrtKnowsSecret(key string) bool {
	hrtMu.Lock()
	defer hrtMu.Unlock()
	hrtLoad()
	for _, p := range hrt.Pairs {
		if p.Secret && hrtActive[p.Status] && p.A != key && p.B != key && hrtIn(p.KnownBy, key) {
			return true
		}
	}
	return false
}

func hrtIn(l []string, k string) bool {
	for _, x := range l {
		if x == k {
			return true
		}
	}
	return false
}

var hrtCheated = map[string]bool{}

func hrtWasCheated(key string) bool { hrtMu.Lock(); defer hrtMu.Unlock(); return hrtCheated[key] }
func hrtClearCheated(key string)    { delete(hrtCheated, key) }

// hrtReveal: an affair comes out. cheater "" = any affair the teller knows about.
func hrtReveal(cheater, teller, how string) {
	hrtMu.Lock()
	defer hrtMu.Unlock()
	hrtLoad()
	hrtRevealLocked(cheater, teller, how)
}

func hrtRevealLocked(cheater, teller, how string) {
	for _, p := range hrt.Pairs {
		if !p.Secret || !hrtActive[p.Status] {
			continue
		}
		if cheater != "" && p.A != cheater && p.B != cheater {
			continue
		}
		if teller != "" && !hrtIn(p.KnownBy, teller) {
			continue
		}
		p.Secret = false
		for _, who := range []string{p.A, p.B} {
			for _, q := range hrtPartners(who) {
				if q == p || !hrtExclusive[q.Status] || q.Open {
					continue
				}
				victim := hrtOther(q, who)
				q.Affection = math.Max(0, q.Affection-35)
				hrtCheated[victim] = true
				text := fmt.Sprintf("%s has been cheating on %s with %s (%s)", hrtName(who), hrtName(victim), hrtName(hrtOther(p, who)), how)
				hrtNote(text)
				if victim != "player" {
					addMemory(victim, "You found out: "+text+".")
					if vn, ok := personaByKey(victim); ok && vn.ID != "" {
						trig := fmt.Sprintf("(You just found out %s has been cheating on you with %s. React.)", hrtName(who), hrtName(hrtOther(p, who)))
						go requestSpeak(P1Directed, "hearts-caught", trig, 0, func(ts *SpeechTurn) { npcRespondT(vn.ID, relTargetID(who), trig, 2, ts) })
					}
				}
				if victim == "player" || who == "player" {
					go uiBig("BUSTED", text)
				}
				go emitEvent("affair_revealed", map[string]any{"cheater": hrtName(who), "with": hrtName(hrtOther(p, who)), "partner": hrtName(victim), "how": how}, who, victim,
					EmitOpts{Text: text, Importance: 5})
			}
		}
	}
	hrtSave()
}

func relTargetID(key string) string {
	if key == "player" {
		return "player"
	}
	if n, ok := personaByKey(key); ok && n.ID != "" {
		return n.ID
	}
	return "player"
}

// hrtSettle: a divorced spouse wants a share (a Sever debt when Sever is on, else just a demand they remember).
func hrtSettle(n NPC) {
	if !pluginByID("hearts").on("settlements") {
		return
	}
	amt := 500 + rand.Intn(10)*250
	if hrtClass(n) >= 3 {
		amt = 0 // well off: doesn't need your money, wants you gone
	}
	if amt == 0 {
		return
	}
	hrtMu.Lock()
	if p := hrtGet(n.Key, "player"); p != nil {
		p.Settle = amt
		hrtSave()
	}
	hrtMu.Unlock()
	if pluginEnabled("sever") {
		svMu.Lock()
		svLoad()
		svAdd(n, "player", amt, "divorce settlement")
		svMu.Unlock()
	}
	addMemory(n.Key, fmt.Sprintf("You want $%d from %s as your divorce settlement.", amt, playerName()))
	uiBig("DIVORCED", fmt.Sprintf("%s wants a $%s settlement.", n.Name, commas(amt)))
}

// ---- the tick: affection, neglect, ultimatums, getting caught, couples, matchmaking

var hrtNext time.Time

func hrtTick(pl *Plugin) {
	if time.Now().Before(hrtNext) {
		return
	}
	hrtNext = time.Now().Add(3 * time.Second)
	s := currentWorld()
	if s == nil {
		return
	}
	hrtMu.Lock()
	defer hrtMu.Unlock()
	hrtLoad()
	capDay := pl.num("daily_cap")
	now := time.Now()
	gnow, gok := gameNowT()
	// what was said to partners in person since the last look
	lines := lastDLines(200)
	var maxID int64
	for _, d := range lines {
		if d.ID > maxID {
			maxID = d.ID
		}
		if d.ID <= hrt.lastDL || d.SpeakerID != "player" || d.TargetID == "" || d.TargetID == "player" {
			continue
		}
		tn := npcSnapshot(d.TargetID)
		if p := hrtGet(tn.Key, "player"); p != nil && hrtActive[p.Status] {
			hrtGain(p, 1.5, capDay)
		}
	}
	if hrt.lastDL == 0 || maxID > hrt.lastDL {
		hrt.lastDL = maxID
	}
	for _, p := range hrt.Pairs {
		if !hrtActive[p.Status] || (p.A != "player" && p.B != "player") {
			continue
		}
		key := hrtOther(p, "player")
		n, ok := personaByKey(key)
		if !ok {
			continue
		}
		// BuckMe and gifts
		if last, seen := hrt.Seen[key]; seen && n.Bucked > last {
			hrtGain(p, math.Min(10, float64(n.Bucked-last)/50), capDay+10)
		}
		hrt.Seen[key] = n.Bucked
		if last, seen := hrt.Items[key]; seen && len(n.Items) > last {
			hrtGain(p, 4, capDay+8)
		}
		hrt.Items[key] = len(n.Items)
		// texts
		for _, m := range thread(key) {
			if m.From == "player" && m.Time.After(p.LastTouch) {
				hrtGain(p, 1, capDay)
			}
		}
		// a date: out together at a bar, restaurant, club or the beach for 10 real minutes, once a game day
		if pd, ok := s.ped(n.ID); ok && (pd.Follower || pd.Inpv || s.distToPlayer(pd) < 6) {
			p.LastTouch = now
			if pl2, d := nearestPlace(s.Player.X, s.Player.Y); d < 80 && (pl2.Category == "Food & Drink" || pl2.Category == "Entertainment & Leisure" || strings.Contains(strings.ToLower(pl2.Name), "beach")) {
				day := gnow.Format("2006-01-02")
				if hrt.DateDay[key] != day {
					hrt.Dates[key] += 3
					if hrt.Dates[key] >= 600 {
						hrt.DateDay[key], hrt.Dates[key] = day, 0
						hrtGain(p, 10, capDay+10)
						hrtNote(fmt.Sprintf("A date with %s at %s", n.Name, pl2.Name))
						addMemory(key, fmt.Sprintf("You went out with %s at %s. It was a date.", playerName(), pl2.Name))
					}
				}
			}
		}
		// neglect
		if pl.on("decay") {
			if idle := now.Sub(p.LastTouch); idle > time.Duration(pl.num("decay_h")*float64(time.Hour)) {
				rate := 3.0
				if p.Status == "married" {
					rate = 2
				}
				p.Affection = math.Max(0, p.Affection-rate*3/3600)
			}
		}
		// estranged: an ultimatum, then they leave
		if p.Affection < 25 && gok {
			if p.Estranged.IsZero() {
				p.Estranged = gnow
				addMemory(key, fmt.Sprintf("You're fed up with %s. If nothing changes in a few days, you're done.", playerName()))
				go uiBig("TROUBLE AT HOME", n.Name+" is fed up with you.")
			} else if gnow.Sub(p.Estranged) > time.Duration(pl.num("ultimatum_days")*24)*time.Hour {
				to := map[string]string{"hookup": "ex_lover", "dating": "ex", "engaged": "jilted", "married": "divorced"}[p.Status]
				hrtSet(key, "player", to, "estranged")
				go uiBig("IT'S OVER", n.Name+" left you.")
				if to == "divorced" {
					go hrtSettle(n)
				}
				p.Estranged = time.Time{}
			}
		} else if p.Affection >= 35 {
			p.Estranged = time.Time{}
		}
	}
	// caught: your partner sees you out with someone you're secretly seeing
	if pl.on("affairs") {
		for _, p := range hrt.Pairs {
			if !p.Secret || !hrtActive[p.Status] || (p.A != "player" && p.B != "player") {
				continue
			}
			lover, _ := personaByKey(hrtOther(p, "player"))
			lp, ok := s.ped(lover.ID)
			if !ok || !(lp.Follower || lp.Inpv || s.distToPlayer(lp) < 4) {
				continue
			}
			for _, q := range hrtPartners("player") {
				if q == p || !hrtExclusive[q.Status] || q.Open {
					continue
				}
				partner, _ := personaByKey(hrtOther(q, "player"))
				if pp, ok := s.ped(partner.ID); ok && !pp.Veh && s.distToPlayer(pp) < 30 {
					p.KnownBy = append(p.KnownBy, partner.Key)
					hrtRevealLocked("player", "", partner.Name+" saw "+playerName()+" with "+lover.Name)
					break
				}
			}
		}
	}
	// couples the game spawned together
	if pl.on("npc_couples") {
		for _, pr := range s.Buddies {
			a, b := npcSnapshot(pr[0]), npcSnapshot(pr[1])
			hrtCouple(a, b)
		}
		for _, x := range s.Peds {
			if !x.Human || x.Dead {
				continue
			}
			for _, y := range companionsOf(s, x.ID) {
				if x.ID < y.ID {
					hrtCouple(npcSnapshot(x.ID), npcSnapshot(y.ID))
				}
			}
		}
	}
	// matchmaking between people you know
	if pl.on("matchmaking") && now.Sub(hrt.LastMatch) > time.Duration(pl.num("match_min")*float64(time.Minute)) {
		hrt.LastMatch = now
		hrtMatch(gnow)
	}
	// couple banter
	if pl.on("banter") && rand.Intn(40) == 0 {
		for _, p := range hrt.Pairs {
			if !hrtActive[p.Status] || p.A == "player" || p.B == "player" {
				continue
			}
			a, _ := personaByKey(p.A)
			b, _ := personaByKey(p.B)
			pa, oka := s.ped(a.ID)
			pb, okb := s.ped(b.ID)
			if oka && okb && s.distToPlayer(pa) < 30 && math.Hypot(pa.X-pb.X, pa.Y-pb.Y) < 8 {
				topic := fmt.Sprintf("They're %s; a couple's talk: plans, a small fight, flirting, jealousy, money, whatever fits them", hrtWords[p.Status])
				if p.Secret {
					topic = "They're having a secret affair; they talk low so nobody finds out"
				}
				go triggerGameMasterTopic(topic, a.ID, b.ID)
				break
			}
		}
	}
	if time.Since(hrtSaved) > 30*time.Second {
		hrtSave()
	}
}

// hrtCouple: two adults the game put together: half the time they're a couple (decided once per pair).
func hrtCouple(a, b NPC) {
	if a.Key == "" || b.Key == "" || a.Police || b.Police {
		return
	}
	k, _, _ := hrtKey(a.Key, b.Key)
	if hrt.Checked[k] {
		return
	}
	hrt.Checked[k] = true
	aa, ab := ageOf(a), ageOf(b)
	if (aa > 0 && aa < 18) || (ab > 0 && ab < 18) || (aa > 0 && ab > 0 && math.Abs(float64(aa-ab)) > 15) {
		return
	}
	// (1.31) toned down: a third of the pairs the game puts together are couples (most others are friends,
	// coworkers, family), and the relationship fits their age
	if len(hrtPartners(a.Key)) > 0 || len(hrtPartners(b.Key)) > 0 || rand.Float64() > 0.33 {
		return
	}
	young := (aa > 0 && aa < 27) || (ab > 0 && ab < 27)
	st := "dating"
	switch r := rand.Float64(); {
	case !young && r < 0.35:
		st = "married"
	case !young && r < 0.45:
		st = "engaged"
	case r < 0.65:
		st = "dating"
	case r < 0.8:
		st = "hookup"
	}
	p := hrtSet(a.Key, b.Key, st, "out together")
	p.Imported = true
	p.Affection = 50 + float64(rand.Intn(40))
	p.HowMet = hrtHowMet(young)
	p.Together = hrtTogether(st, young)
}

// hrtMatch: background matchmaking: people you know who know each other may start something, move on to the
// next step or split (a dice roll weighted by how well they fit; affairs are rare).
func hrtMatch(gnow time.Time) {
	var singles []NPC
	for _, n := range personas() {
		if n.Police || ageOf(n) > 0 && ageOf(n) < 18 {
			continue
		}
		if len(hrtPartners(n.Key)) == 0 {
			singles = append(singles, n)
		}
	}
	rand.Shuffle(len(singles), func(i, j int) { singles[i], singles[j] = singles[j], singles[i] })
	made := 0
	for i := 0; i < len(singles) && made < 1; i++ {
		for j := i + 1; j < len(singles) && made < 1; j++ {
			a, b := singles[i], singles[j]
			r := getRelation(a.Key, b.Key)
			if r.Familiarity <= 0 && r.Interactions == 0 {
				continue
			}
			fit := 0.3 + r.Affinity/200
			if d := math.Abs(float64(ageOf(a) - ageOf(b))); d > 12 {
				fit -= 0.2
			}
			if math.Abs(float64(hrtClass(a)-hrtClass(b))) >= 2 {
				fit -= 0.15
			}
			if rand.Float64() < fit*0.2 { // (1.31) much rarer
				q := hrtSet(a.Key, b.Key, []string{"hookup", "dating", "dating"}[rand.Intn(3)], "matchmaking")
				q.HowMet = "met through you (they both know you)"
				made++
			}
		}
	}
	for _, p := range hrt.Pairs {
		if p.A == "player" || p.B == "player" || !hrtActive[p.Status] {
			continue
		}
		age := gnow.Sub(p.SinceGame)
		switch {
		case p.Status == "dating" && age > 72*time.Hour && rand.Float64() < 0.15:
			hrtSet(p.A, p.B, "engaged", "matchmaking")
		case p.Status == "engaged" && age > 120*time.Hour && rand.Float64() < 0.3:
			hrtSet(p.A, p.B, "married", "the wedding")
		case p.Affection < 35 && rand.Float64() < 0.2:
			hrtSet(p.A, p.B, map[string]string{"hookup": "ex_lover", "dating": "ex", "engaged": "jilted", "married": "divorced"}[p.Status], "it fell apart")
		case pluginByID("hearts").on("affairs") && hrtExclusive[p.Status] && rand.Float64() < 0.03:
			// one of them strays with someone they know
			who := []string{p.A, p.B}[rand.Intn(2)]
			for _, n := range personas() {
				if n.Key != p.A && n.Key != p.B && getRelation(who, n.Key).Affinity > 20 && len(hrtPartners(n.Key)) == 0 {
					hrtSet(who, n.Key, "hookup", "an affair")
					break
				}
			}
		}
		if rand.Float64() < 0.5 {
			p.Affection = math.Max(0, math.Min(100, p.Affection+float64(rand.Intn(9)-4)))
		}
	}
}

// ---- prompt context (their own perspective)

func hrtContext(pl *Plugin, id string) []string {
	n := npcSnapshot(id)
	if n.Key == "" {
		return nil
	}
	hrtMu.Lock()
	defer hrtMu.Unlock()
	hrtLoad()
	var out []string
	for _, p := range hrtPartners(n.Key) {
		other := hrtOther(p, n.Key)
		l := fmt.Sprintf("Your relationship: %s with %s", hrtWords[p.Status], hrtName(other))
		if p.HowMet != "" {
			l += " (you " + p.HowMet + map[bool]string{true: "; " + p.Together, false: ""}[p.Together != ""] + ")"
		}
		if p.Open {
			l += " (open: you both see other people)"
		}
		if p.Secret {
			l += ". It's a SECRET affair: someone you're both meant to be faithful to doesn't know. Keep it quiet"
		}
		if other == "player" {
			l += fmt.Sprintf(". How you feel about them: %s (affection %.0f/100)", hrtMood(p.Affection), p.Affection)
			if !p.Estranged.IsZero() {
				l += ". You're fed up and close to leaving them"
			}
		}
		out = append(out, l+".")
	}
	// exes
	for _, p := range hrt.Pairs {
		if (p.A == n.Key || p.B == n.Key) && !hrtActive[p.Status] && p.Status != "" {
			out = append(out, fmt.Sprintf("Your past: %s with %s.", hrtWords[p.Status], hrtName(hrtOther(p, n.Key))))
			if p.Settle > 0 && hrtOther(p, n.Key) == "player" {
				out = append(out, fmt.Sprintf("You asked %s for a $%s divorce settlement.", playerName(), commas(p.Settle)))
			}
		}
	}
	// what they know about other people's secrets
	for _, p := range hrt.Pairs {
		if p.Secret && hrtActive[p.Status] && p.A != n.Key && p.B != n.Key && hrtIn(p.KnownBy, n.Key) {
			out = append(out, fmt.Sprintf("You know a secret: %s and %s are having an affair.", p.AName, p.BName))
		}
	}
	if hrtCheated[n.Key] {
		out = append(out, "You recently found out your partner cheated on you. Decide: forgive (ForgiveAffair) or end it.")
	}
	// the player's public relationships (what anyone could know)
	if pl.on("player_romance") {
		var pub []string
		for _, p := range hrtPartners("player") {
			if p.Secret || hrtOther(p, "player") == n.Key {
				continue
			}
			pub = append(pub, fmt.Sprintf("%s with %s", hrtWords[p.Status], hrtName(hrtOther(p, "player"))))
		}
		if len(pub) > 0 && (getRelation(n.Key, "player").Familiarity > 0) {
			out = append(out, playerName()+" is "+strings.Join(pub, "; ")+".")
		}
		if p := hrtGet(n.Key, "player"); p == nil || !hrtActive[p.Status] {
			odds, why := hrtOdds(n, "dating")
			if odds >= 0.55 {
				out = append(out, fmt.Sprintf("If %s asked you out you'd likely say yes (%s).", playerName(), strings.Join(why, ", ")))
			} else if lv := relationLevel(getRelation(n.Key, "player")); lv == "friend" || lv == "close friend" || lv == "confidant" {
				// (2.0.33) friends don't shut it down: open to it, at least a little, and they say what it would take
				out = append(out, fmt.Sprintf("If %s flirts or asks you out: you're not quite there yet (%s), but you're %s and open to it, at least a little. Don't shut it down or brush it off: be warm about it, flirt back a bit if it fits you, and hint at what it would take to get there (more time together, a real date, them showing you something, you being sure they're serious).", playerName(), strings.Join(why, ", "), map[bool]string{true: "close", false: "friends"}[lv == "close friend"]))
			} else if getRelation(n.Key, "player").Familiarity > 0 {
				out = append(out, fmt.Sprintf("If %s asked you out you'd likely say no for now (%s); not never, though: you could say what it would take.", playerName(), strings.Join(why, ", ")))
			}
		} else if p.Status == "dating" {
			odds, why := hrtOdds(n, "engaged")
			out = append(out, fmt.Sprintf("If %s proposed you'd %s (%s).", playerName(), map[bool]string{true: "say yes", false: "hesitate or say no"}[odds >= 0.5], strings.Join(why, ", ")))
		}
	}
	return out
}

func hrtStatus(pl *Plugin) map[string]any {
	hrtMu.Lock()
	defer hrtMu.Unlock()
	hrtLoad()
	var yours, couples []map[string]any
	for _, p := range hrt.Pairs {
		row := map[string]any{"status": hrtWords[p.Status], "since": ago(p.Since)}
		if p.Secret {
			row["secret"] = "affair"
		}
		if p.Open {
			row["open"] = "open"
		}
		if p.A == "player" || p.B == "player" {
			row["with"] = hrtName(hrtOther(p, "player"))
			row["affection"] = fmt.Sprintf("%.0f (%s)", p.Affection, hrtMood(p.Affection))
			yours = append(yours, row)
		} else {
			row["couple"] = p.AName + " & " + p.BName
			if p.HowMet != "" {
				row["how"] = p.HowMet
			} else if p.Imported {
				row["how"] = "together when you first saw them"
			} else {
				row["how"] = "met through people you know"
			}
			if p.Together != "" {
				row["since"] = p.Together
			}
			couples = append(couples, row)
		}
	}
	return map[string]any{"your_relationships": yours, "couples": couples, "log": append([]string(nil), hrt.Log...)}
}

// hrtHowMet / hrtTogether (1.31): a believable backstory for a couple the game made.
func hrtHowMet(young bool) string {
	l := []string{"met at work", "met through friends", "met at a bar on Ocean Beach", "met on a dating app", "neighbors who got talking",
		"met at the gym", "met at a friend's party", "met at church", "high school sweethearts", "met at a wedding", "met on vacation in the Keys"}
	if young {
		l = append(l, "met at school", "met in college", "met at a club", "met online")
	}
	return l[rand.Intn(len(l))]
}

func hrtTogether(status string, young bool) string {
	switch status {
	case "married":
		return fmt.Sprintf("married about %d years", 2+rand.Intn(map[bool]int{true: 4, false: 22}[young]))
	case "engaged":
		return fmt.Sprintf("together %d years, engaged", 1+rand.Intn(4))
	case "dating":
		return []string{"a few months", "about a year", "two years", "a few weeks"}[rand.Intn(4)]
	}
	return "a few weeks, nothing official"
}
