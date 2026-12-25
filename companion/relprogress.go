package main

// (2.2.29) Quantifiable relationship progression. How each person sees the player, in numbers:
//   Affinity -100..100 and Familiarity: the relationship record ViceNet already keeps (relationships.json); its
//     familiarity is shown 0..100 here (x2.5, capped)
//   Trust, Respect, Loyalty, Romantic interest 0..100: kept here (relattrs.json, per save chain). First read of
//     someone seeds them from what's already there (their relationship level, staff or companion), so nobody
//     starts from zero after the update.
// Every change is a transaction in a ledger keyed by its source (a quest, an activity, an offer): the same key is
// never applied twice. Rewards come from one configurable table (Settings → Relationships), with diminishing
// returns for the same thing with the same person inside a day (never below 35%, so a routine still counts), and a
// small bonus for something you haven't done together this week. Romantic interest only moves when the source
// says it's romantic. The numbers reach behaviour: the person's prompt says how they see you and what that means
// for how they talk and what they'll ask or share; how often they suggest doing things and what they ask you for
// go by them too (needs.go, offers.go).

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type RelDelta struct {
	Affinity    float64 `json:"affinity,omitempty"`
	Trust       float64 `json:"trust,omitempty"`
	Respect     float64 `json:"respect,omitempty"`
	Loyalty     float64 `json:"loyalty,omitempty"`
	Familiarity float64 `json:"familiarity,omitempty"` // in ViceNet's familiarity units (friend at 10 by default)
	Romantic    float64 `json:"romantic,omitempty"`
}

type relAttrs struct {
	Trust    float64 `json:"trust"`
	Respect  float64 `json:"respect"`
	Loyalty  float64 `json:"loyalty"`
	Romantic float64 `json:"romantic"`
	Seeded   bool    `json:"seeded"`
}

type relTx struct {
	ID      string    `json:"id"` // source:id:npc key, applied once
	NPC     string    `json:"npc"`
	Name    string    `json:"name"`
	Kind    string    `json:"kind"`
	Reason  string    `json:"reason"`
	Source  string    `json:"source"` // quest | activity | offer | api | penalty
	Base    RelDelta  `json:"base"`
	Applied RelDelta  `json:"applied"`
	Factor  float64   `json:"factor"`
	At      time.Time `json:"at"`
}

// RewardCtx: what shapes a reward beyond the table.
type RewardCtx struct {
	Requested   bool    // they asked for it
	Initiated   bool    // the player started it
	Importance  float64 // 0..1 how much it mattered to them (0: normal)
	Exceptional bool    // the player went beyond what was asked
	Romantic    bool    // it was romantic for them (only then does romantic interest move)
}

var (
	raMu   sync.Mutex
	raPath string
	raData struct {
		Attrs  map[string]*relAttrs `json:"attrs"`
		Ledger []relTx              `json:"ledger"`
	}
)

func raFile() string { return filepath.Join(chainDir(), "relattrs.json") }

func raLoadLocked() {
	f := raFile()
	if f == raPath && raData.Attrs != nil {
		return
	}
	raPath = f
	raData.Attrs, raData.Ledger = map[string]*relAttrs{}, nil
	if b, err := os.ReadFile(f); err == nil {
		_ = json.Unmarshal(b, &raData)
	}
	if raData.Attrs == nil {
		raData.Attrs = map[string]*relAttrs{}
	}
}

func raSaveLocked() {
	if len(raData.Ledger) > 3000 {
		raData.Ledger = raData.Ledger[len(raData.Ledger)-3000:]
	}
	b, err := json.MarshalIndent(raData, "", " ")
	if err != nil || raPath == "" {
		return
	}
	_ = os.WriteFile(raPath+".tmp", b, 0o644)
	_ = os.Rename(raPath+".tmp", raPath)
}

// defaultRelRewards: the spec's tables (quest activities and recognised organic experiences), and the penalties.
func defaultRelRewards() map[string]RelDelta {
	return map[string]RelDelta{
		"meal_together":       {Affinity: 5, Trust: 2, Familiarity: 1.5},
		"drinks_together":     {Affinity: 4, Trust: 1, Familiarity: 1.2},
		"time_together":       {Affinity: 3, Trust: 1, Familiarity: 1},
		"ride_given":          {Affinity: 2, Trust: 3, Familiarity: 0.6},
		"gift_requested":      {Affinity: 4, Trust: 1, Familiarity: 0.5},
		"gift_thoughtful":     {Affinity: 4, Trust: 1, Familiarity: 0.5},
		"errand_done":         {Affinity: 4, Trust: 5, Respect: 1, Familiarity: 0.8},
		"personal_problem":    {Affinity: 6, Trust: 7, Respect: 2, Loyalty: 2, Familiarity: 1.5},
		"business_support":    {Affinity: 3, Trust: 5, Respect: 4, Loyalty: 1, Familiarity: 0.8},
		"difficult_situation": {Affinity: 8, Trust: 8, Respect: 5, Loyalty: 3, Familiarity: 2},
		"protected_from_harm": {Affinity: 6, Trust: 10, Respect: 8, Loyalty: 5, Familiarity: 1.5},
		"commitment_kept":     {Affinity: 4, Trust: 8, Respect: 3, Loyalty: 2, Familiarity: 1},
		"meaningful_event":    {Affinity: 8, Trust: 5, Respect: 2, Loyalty: 2, Familiarity: 2},
		"medical_help":        {Affinity: 5, Trust: 7, Respect: 3, Loyalty: 2, Familiarity: 1},
		"promise_kept":        {Affinity: 3, Trust: 6, Respect: 2, Loyalty: 1, Familiarity: 0.8},
		"emergency_help":      {Affinity: 8, Trust: 8, Respect: 5, Loyalty: 3, Familiarity: 2},
		"shopping_together":   {Affinity: 3, Trust: 1, Familiarity: 1},
		// (2.2.41) hangouts, by tier (familiarity in the ledger's units: shown x2.5, so +2 shown is 0.8 here)
		"hangout_short":        {Affinity: 2, Trust: 1, Familiarity: 0.8},
		"hangout_outing":       {Affinity: 4, Trust: 2, Familiarity: 1.2},
		"hangout_extended":     {Affinity: 6, Trust: 3, Familiarity: 1.6},
		"hangout_celebration":  {Affinity: 8, Trust: 4, Familiarity: 2},
		"hangout_partial":      {Affinity: 1, Trust: 0.5, Familiarity: 0.4},
		"abandoned_request":    {Trust: -5},
		"mistreated":           {Affinity: -8},
		"broke_promise":        {Trust: -10},
		"abandoned_in_danger":  {Trust: -15, Loyalty: -8},
		"wasted_time":          {Affinity: -3},
		"dragged_into_danger":  {Affinity: -4, Trust: -6},
		"against_their_morals": {Affinity: -3, Respect: -2},
	}
}

func relRewardFor(kind string) (RelDelta, bool) {
	if m := C().RelRewards; m != nil {
		if d, ok := m[kind]; ok {
			return d, true
		}
	}
	d, ok := defaultRelRewards()[kind]
	return d, ok
}

func clamp01(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// raAttrsLocked: their attributes, seeded on first use from what ViceNet already knows.
func raAttrsLocked(key string) *relAttrs {
	a := raData.Attrs[key]
	if a == nil {
		a = &relAttrs{}
		raData.Attrs[key] = a
	}
	if !a.Seeded {
		a.Seeded = true
		switch relationLevel(getRelation(key, "player")) {
		case "met once":
			a.Trust, a.Respect = 12, 15
		case "acquaintance":
			a.Trust, a.Respect = 22, 20
		case "friend":
			a.Trust, a.Respect = 40, 30
		case "close friend":
			a.Trust, a.Respect = 55, 40
		case "confidant":
			a.Trust, a.Respect = 75, 50
		case "enemy":
			a.Trust, a.Respect = 0, 10
		default:
			a.Trust, a.Respect = 8, 12
		}
		if _, ok := employeeByKey(key); ok {
			a.Loyalty = math.Max(a.Loyalty, 35)
		}
		if b := svBondPeek(key); b != nil { // Sever's follower rapport, where there is one (-100..100 -> 0..100)
			a.Trust = math.Max(a.Trust, (b.Trust+100)/2*0.8)
			a.Loyalty = math.Max(a.Loyalty, (b.Loyalty+100)/2*0.8)
		}
	}
	return a
}

// svBondPeek: Sever's bond record, without making one.
func svBondPeek(key string) *svBond {
	svMu.Lock()
	defer svMu.Unlock()
	if b, ok := svBonds[key]; ok && b != nil {
		c := *b
		return &c
	}
	return nil
}

// RelView: everything about how someone sees the player.
type RelView struct {
	NPC         string  `json:"npc"`
	Name        string  `json:"name"`
	Affinity    float64 `json:"affinity"`
	Trust       float64 `json:"trust"`
	Respect     float64 `json:"respect"`
	Loyalty     float64 `json:"loyalty"`
	Familiarity float64 `json:"familiarity"` // 0..100
	Romantic    float64 `json:"romantic"`
	Level       string  `json:"level"`
	LoyaltyTier string  `json:"loyalty_tier,omitempty"` // staff and crew
}

func relView(key string) RelView {
	r := getRelation(key, "player")
	raMu.Lock()
	raLoadLocked()
	a := *raAttrsLocked(key)
	raMu.Unlock()
	v := RelView{NPC: key, Name: socialKeyName(key), Affinity: math.Round(r.Affinity), Trust: math.Round(a.Trust), Respect: math.Round(a.Respect),
		Loyalty: math.Round(a.Loyalty), Familiarity: math.Round(math.Min(100, r.Familiarity*2.5)), Romantic: math.Round(a.Romantic)}
	v.Level = relLevelName(v)
	if _, ok := employeeByKey(key); ok || isCompanionKey(key) {
		v.LoyaltyTier = loyaltyTier(v.Loyalty)
	}
	return v
}

func isCompanionKey(key string) bool {
	n := npcSnapshot(entOf(key))
	return n.Key != "" && isCompanionNPC(n)
}

func relLevelName(v RelView) string {
	switch {
	case v.Affinity <= -50:
		return "Hostile"
	case v.Affinity <= -15:
		return "Disliked"
	case v.Familiarity < 5:
		return "Stranger"
	case v.Affinity >= 65 && v.Trust >= 75 && v.Familiarity >= 70:
		return "Trusted Companion"
	case v.Affinity >= 55 && v.Trust >= 55 && v.Familiarity >= 60:
		return "Close Friend"
	case v.Affinity >= 35 && v.Trust >= 40 && v.Familiarity >= 45:
		return "Good Friend"
	case v.Affinity >= 15 && v.Familiarity >= 25:
		return "Friend"
	case v.Familiarity >= 15:
		return "Familiar"
	}
	return "Acquaintance"
}

func loyaltyTier(l float64) string {
	switch {
	case l >= 80:
		return "devoted"
	case l >= 60:
		return "loyal"
	case l >= 40:
		return "reliable"
	case l >= 20:
		return "wavering"
	}
	return "disloyal"
}

// applyRel: a relationship change for one person, once per txID. Returns what was applied and whether it was
// new. base is the table's entry for kind unless given.
func applyRel(npcKey, txID, kind, source, reason string, base *RelDelta, ctx RewardCtx) (RelDelta, bool) {
	if npcKey == "" || npcKey == "player" || txID == "" {
		return RelDelta{}, false
	}
	var d RelDelta
	if base != nil {
		d = *base
	} else if t, ok := relRewardFor(kind); ok {
		d = t
	} else {
		return RelDelta{}, false
	}
	raMu.Lock()
	raLoadLocked()
	for i := len(raData.Ledger) - 1; i >= 0; i-- {
		if raData.Ledger[i].ID == txID {
			raMu.Unlock()
			return RelDelta{}, false // never twice
		}
	}
	// diminishing returns: the same kind with the same person in the last 24 h; variety: not in 7 days
	n, week := 0, false
	for _, t := range raData.Ledger {
		if t.NPC == npcKey && t.Kind == kind {
			if time.Since(t.At) < 24*time.Hour {
				n++
			}
			if time.Since(t.At) < 7*24*time.Hour {
				week = true
			}
		}
	}
	f := 1.0
	positive := d.Affinity+d.Trust+d.Respect+d.Loyalty > 0
	if positive {
		f = math.Max(0.35, 1/(1+0.5*float64(n)))
		if !week {
			f *= 1.15
		}
		if ctx.Requested {
			f *= 1.1 // they asked for it: following through counts
		}
		if ctx.Exceptional {
			f *= 1.25
		}
		f *= 1 + 0.4*clamp01(ctx.Importance, 0, 1)
	}
	ap := RelDelta{Affinity: d.Affinity * f, Trust: d.Trust * f, Respect: d.Respect * f, Loyalty: d.Loyalty * f, Familiarity: d.Familiarity}
	if ctx.Romantic {
		ap.Romantic = d.Romantic * f
	}
	a := raAttrsLocked(npcKey)
	a.Trust = clamp01(a.Trust+ap.Trust, 0, 100)
	a.Respect = clamp01(a.Respect+ap.Respect, 0, 100)
	a.Loyalty = clamp01(a.Loyalty+ap.Loyalty, 0, 100)
	a.Romantic = clamp01(a.Romantic+ap.Romantic, 0, 100)
	name := socialKeyName(npcKey)
	raData.Ledger = append(raData.Ledger, relTx{ID: txID, NPC: npcKey, Name: name, Kind: kind, Reason: reason, Source: source, Base: d, Applied: ap, Factor: math.Round(f*100) / 100, At: time.Now()})
	raSaveLocked()
	raMu.Unlock()
	if ap.Affinity != 0 || ap.Familiarity != 0 {
		bumpRelation(npcKey, "player", ap.Familiarity, ap.Affinity, reason)
	}
	emitEvent("relationship_changed", map[string]any{"kind": kind, "source": source, "affinity": ap.Affinity, "trust": ap.Trust, "respect": ap.Respect, "loyalty": ap.Loyalty, "tx": txID},
		entOf(npcKey), "player", EmitOpts{Text: fmt.Sprintf("%s's view of %s changed (%s)", firstNonEmpty(name, "someone"), playerName(), strings.ReplaceAll(kind, "_", " ")), ShortLived: true, Importance: 1})
	return ap, true
}

// relLedgerOf: the person's relationship transactions, newest first.
func relLedgerOf(key string, max int) []relTx {
	raMu.Lock()
	defer raMu.Unlock()
	raLoadLocked()
	var out []relTx
	for i := len(raData.Ledger) - 1; i >= 0 && len(out) < max; i-- {
		if key == "" || raData.Ledger[i].NPC == key {
			out = append(out, raData.Ledger[i])
		}
	}
	return out
}

// relAttrNote: how they see the player, for their prompt, with what it means for how they act.
func relAttrNote(n NPC) []string {
	if n.Key == "" || !C().RelProgression {
		return nil
	}
	v := relView(n.Key)
	if v.Familiarity < 5 && v.Affinity == 0 {
		return nil
	}
	var how []string
	switch {
	case v.Affinity >= 50:
		how = append(how, "you really like them: warm, glad to see them, happy to spend time and do things together")
	case v.Affinity >= 20:
		how = append(how, "you like them")
	case v.Affinity <= -30:
		how = append(how, "you don't like them: cool, short with them")
	}
	switch {
	case v.Trust >= 70:
		how = append(how, "you trust them: you confide in them, share personal things, take their promises at face value and ask them for help with things that matter")
	case v.Trust >= 40:
		how = append(how, "you trust them with ordinary things, not yet your secrets")
	case v.Trust < 20:
		how = append(how, "you don't trust them yet: you keep personal things to yourself and don't count on their promises")
	}
	if v.Respect >= 60 {
		how = append(how, "you respect them: you take their opinion seriously and go along with their lead")
	}
	if v.LoyaltyTier != "" {
		how = append(how, "your loyalty to them and their crew: "+v.LoyaltyTier)
	}
	if v.Familiarity >= 50 {
		how = append(how, "you know them well: you refer back to things you've done together, no introductions")
	}
	ledger := relLedgerOf(n.Key, 3)
	var recent []string
	for _, t := range ledger {
		if time.Since(t.At) < 3*24*time.Hour && t.Reason != "" {
			recent = append(recent, t.Reason)
		}
	}
	out := fmt.Sprintf("HOW YOU SEE %s (%s): affinity %.0f, trust %.0f, respect %.0f, familiarity %.0f of 100. %s.", strings.ToUpper(playerName()), v.Level, v.Affinity, v.Trust, v.Respect, v.Familiarity, capFirst(strings.Join(how, "; ")))
	if len(recent) > 0 {
		out += " Lately: " + strings.Join(recent, "; ") + "."
	}
	return []string{out}
}

func webRelProgress(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/relationship", func(w http.ResponseWriter, r *http.Request) {
		id := resolveWho(r.URL.Query().Get("id"))
		key := relKey(id)
		if key == "" || key == "player" {
			fail(w, 400, "id (entity id, NPC key or name) is needed")
			return
		}
		writeJSON(w, relView(key))
	})
	mux.HandleFunc("GET /api/v1/relationship/history", func(w http.ResponseWriter, r *http.Request) {
		key := ""
		if q := r.URL.Query().Get("id"); q != "" {
			key = relKey(resolveWho(q))
		}
		writeJSON(w, map[string]any{"ledger": relLedgerOf(key, 200)})
	})
	mux.HandleFunc("GET /api/v1/relationship/rewards", func(w http.ResponseWriter, r *http.Request) {
		m := defaultRelRewards()
		for k, v := range C().RelRewards {
			m[k] = v
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		writeJSON(w, map[string]any{"kinds": keys, "table": m})
	})
	// a validated change: kind from the table (or deltas within ±15 each), a tx id that's applied only once
	mux.HandleFunc("POST /api/v1/relationship/apply", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID, Tx, Kind, Reason string
			Deltas               *RelDelta
			Requested            bool
			Romantic             bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(w, 400, "bad json")
			return
		}
		key := relKey(resolveWho(in.ID))
		if key == "" || key == "player" || in.Tx == "" {
			fail(w, 400, "id and tx are needed")
			return
		}
		if in.Deltas != nil {
			for _, v := range []float64{in.Deltas.Affinity, in.Deltas.Trust, in.Deltas.Respect, in.Deltas.Loyalty, in.Deltas.Romantic} {
				if math.Abs(v) > 15 {
					fail(w, 400, "each change must be within ±15")
					return
				}
			}
			in.Kind = firstNonEmpty(in.Kind, "custom")
		} else if _, ok := relRewardFor(in.Kind); !ok {
			fail(w, 400, "unknown kind (see /api/v1/relationship/rewards)")
			return
		}
		ap, isNew := applyRel(key, "api:"+in.Tx+":"+key, in.Kind, "api", in.Reason, in.Deltas, RewardCtx{Requested: in.Requested, Romantic: in.Romantic})
		writeJSON(w, map[string]any{"applied": isNew, "delta": ap, "view": relView(key)})
	})
}
