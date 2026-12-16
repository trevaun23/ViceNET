package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
)

// Traits (1.25): 55 opposing pairs on a -100..+100 scale. +100 is all the way to the trait (Pos), -100 all the
// way to its opposite (Neg), 0 is neither. They're written with the quick bio (or on their own for people who
// already have a bio), can be dragged on the NPC page, and are the lens for how a person talks, what they say,
// what they think and how they remember things (bioText, describePersona).

type TraitDef struct {
	Key  string `json:"key"`
	Pos  string `json:"pos"`
	Neg  string `json:"neg"`
	Desc string `json:"desc"`
	Cat  string `json:"cat"`
}

var traitDefs = func() []TraitDef {
	var out []TraitDef
	cat := ""
	add := func(pos, neg, desc string) {
		k := strings.ToLower(strings.NewReplacer("-", "_", " ", "_").Replace(pos))
		out = append(out, TraitDef{k, pos, neg, desc, cat})
	}
	cat = "Risk, crime and driving"
	add("Reckless Driver", "Cautious Driver", "Enjoys or dislikes speeding, drifting and dangerous driving.")
	add("Crime-Loving", "Law-Abiding", "Approves or disapproves of criminal activity.")
	add("Thrill-Seeker", "Risk-Averse", "Seeks or avoids dangerous situations.")
	add("Aggressive", "Peaceful", "Initiates or avoids physical confrontations.")
	add("Rebellious", "Obedient", "Challenges or respects authority.")
	add("Materialistic", "Non-Materialistic", "Places importance on possessions and wealth.")
	add("Vengeful", "Forgiving", "Seeks retaliation or moves past wrongdoing.")
	add("Mischievous", "Well-Behaved", "Enjoys or dislikes pranks and causing trouble.")
	add("Dishonest", "Honest", "Willingness to lie and deceive.")
	add("Corruptible", "Principled", "Willingness to accept bribes or compromise morals.")
	cat = "Social behavior"
	add("Extroverted", "Introverted", "Seeks social interaction or solitude.")
	add("Talkative", "Reserved", "How often and how long they talk.")
	add("Friendly", "Unfriendly", "First reaction to strangers.")
	add("Trusting", "Suspicious", "How easily they trust others.")
	add("Judgmental", "Accepting", "Reactions to other people's lifestyles and decisions.")
	add("Respectful", "Disrespectful", "Manners and how they treat others.")
	add("Humorous", "Serious", "Joking and playful conversation.")
	add("Attention-Seeking", "Unassuming", "Seeks or avoids being the center of attention.")
	add("Confrontational", "Conflict-Avoidant", "Willingness to argue.")
	add("Dominant", "Submissive", "Takes control or defers to others.")
	add("Proper", "Crude", "Polite, clean language and manners, or vulgar and coarse.")
	add("Social-Media-Obsessed", "Offline", "Posts, films and checks their phone for likes, or doesn't care about social media at all.")
	cat = "Emotional and romantic behavior"
	add("Romantic", "Unromantic", "Enjoys or dislikes romantic gestures.")
	add("Faithful", "Unfaithful", "Willingness to cheat on a partner.")
	add("Jealous", "Secure", "Reaction to romantic competition.")
	add("Affectionate", "Emotionally Distant", "How often they show affection.")
	add("Commitment-Oriented", "Commitment-Averse", "Seeks or avoids long-term relationships.")
	add("Flirtatious", "Restrained", "How often they flirt unprompted.")
	add("Sexual", "Chaste", "How much sex is on their mind and in what they say.")
	add("Perverted", "Decent", "Dirty-minded, innuendo and leering, or decent and clean-minded.")
	add("Empathetic", "Callous", "Concern for other people's suffering.")
	add("Sensitive", "Thick-Skinned", "Reaction to criticism and insults.")
	add("Hot-Tempered", "Calm", "How quickly they get angry.")
	add("Patient", "Impatient", "How long they'll wait, and how they take delays.")
	add("Optimistic", "Pessimistic", "Expectations and reactions to setbacks.")
	cat = "Lifestyle and daily behavior"
	add("Spontaneous", "Methodical", "Unexpected activities or planned routines.")
	add("Energetic", "Lethargic", "How physically active they are.")
	add("Clean", "Messy", "Cleanliness and keeping house.")
	add("Party-Loving", "Party-Averse", "Parties and nightlife.")
	add("Alcohol-Loving", "Alcohol-Averse", "Willingness to drink.")
	add("Gambling-Loving", "Gambling-Averse", "Interest in gambling.")
	add("Outdoorsy", "Homebody", "Outdoor activities or staying home.")
	add("Foodie", "Indifferent to Food", "Importance of food quality and variety.")
	add("Fashion-Conscious", "Fashion-Indifferent", "Clothes and spending on appearance.")
	add("Adventurous", "Habitual", "New experiences or familiar ones.")
	cat = "Work, ambition and finances"
	add("Ambitious", "Unambitious", "Desire for career advancement and success.")
	add("Hardworking", "Lazy", "Effort put into tasks and work.")
	add("Greedy", "Generous", "Willingness to share money and resources.")
	add("Frugal", "Extravagant", "Spending habits.")
	add("Competitive", "Noncompetitive", "Desire to outperform others.")
	add("Entrepreneurial", "Security-Oriented", "Own business or stable employment.")
	add("Authoritative", "Cooperative", "Directing others or working together.")
	add("Perfectionist", "Careless", "Attention to detail and quality of work.")
	add("Status-Seeking", "Status-Indifferent", "Values or ignores social rank and prestige.")
	add("Opportunistic", "Selfless", "Own advantage or other people's welfare.")
	return out
}()

func traitDef(k string) (TraitDef, bool) {
	for _, d := range traitDefs {
		if d.Key == k {
			return d, true
		}
	}
	return TraitDef{}, false
}

func clampTrait(v int) int {
	if v > 100 {
		return 100
	}
	if v < -100 {
		return -100
	}
	return v
}

// traitKeysText: the list for prompts ("key: Pos (+) vs Neg (-)").
func traitKeysText() string {
	var b strings.Builder
	for _, d := range traitDefs {
		fmt.Fprintf(&b, "%s: +%s / -%s\n", d.Key, d.Pos, d.Neg)
	}
	return b.String()
}

// parseTraits: {"key": n} from a model reply; unknown keys and labels are mapped, values clamped.
func parseTraits(raw json.RawMessage) map[string]int {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]float64
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	out := map[string]int{}
	for k, v := range m {
		kk := strings.ToLower(strings.NewReplacer("-", "_", " ", "_").Replace(strings.TrimSpace(k)))
		if _, ok := traitDef(kk); !ok {
			for _, d := range traitDefs { // the model used the opposite's name: flip the sign
				if strings.EqualFold(strings.ReplaceAll(d.Neg, " ", "_"), kk) || strings.EqualFold(strings.ReplaceAll(strings.ReplaceAll(d.Neg, " ", "_"), "-", "_"), kk) {
					kk, v = d.Key, -v
					break
				}
			}
		}
		if _, ok := traitDef(kk); ok {
			out[kk] = clampTrait(int(math.Round(v)))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// seededTraits: a starting set from what the game says (sex, age, money, group, job), with some spread.
// Used where the model left traits out, and for people met before 1.25 until theirs are written.
// Most people are calm, friendly and respectful; city locals especially.
func seededTraits(n NPC) map[string]int {
	h := fnv.New64a()
	h.Write([]byte(n.Key + n.UUID + n.Name))
	seed := h.Sum64()
	rnd := func() int { // -25..25, a cheap deterministic spread
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return int(seed%51) - 25
	}
	t := map[string]int{}
	for _, d := range traitDefs {
		t[d.Key] = rnd()
	}
	add := func(k string, v int) { t[k] = clampTrait(t[k] + v) }
	// (2.0.15) less sanitized: a bit friendly, not saintly; a little rude, a little hot
	add("friendly", 15)
	add("respectful", 0)
	add("hot_tempered", 0)
	add("aggressive", -15)
	add("empathetic", 5)
	add("patient", -10)
	add("proper", -20)
	add("humorous", 15)
	add("judgmental", 15)
	add("confrontational", 10)
	add("perverted", -25)
	add("social_media_obsessed", -30) // (1.26) most people don't live on social media
	add("sexual", -5)
	if n.Age > 0 && n.Age < 28 {
		add("social_media_obsessed", 15)
		add("party_loving", 20)
		add("reckless_driver", 15)
		add("thrill_seeker", 15)
		add("patient", -10)
	}
	if n.Age >= 55 {
		add("methodical", 0)
		add("spontaneous", -20)
		add("party_loving", -25)
		add("patient", 15)
		add("proper", 15)
	}
	if !n.Male {
		add("empathetic", 10)
		add("aggressive", -10)
		add("affectionate", 10)
		// (2.0.80) GTA's women: more flirtatious and sexual, by age (adults only)
		switch a := n.Age; {
		case a >= 18 && a < 35, a == 0:
			add("flirtatious", 30)
			add("sexual", 25)
			add("attention_seeking", 10)
		case a >= 35 && a < 50:
			add("flirtatious", 18)
			add("sexual", 18)
		case a >= 50:
			add("flirtatious", 5)
			add("sexual", 8)
		}
	}
	switch wealthOf(n, 0) {
	case "high":
		add("materialistic", 20)
		add("status_seeking", 20)
		add("fashion_conscious", 20)
		add("proper", 15)
		add("ambitious", 15)
	case "low":
		add("frugal", 25)
		add("proper", -10)
	}
	g := strings.ToUpper(n.Group)
	if strings.Contains(g, "GANG") || g == "DEALER" || g == "CRIMINAL" {
		add("crime_loving", 55)
		add("aggressive", 35)
		add("hot_tempered", 30)
		add("friendly", -35)
		add("trusting", -30)
		add("proper", -25)
	}
	if n.Police {
		add("crime_loving", -60)
		add("authoritative", 40)
		add("suspicious_x", 0)
		add("trusting", -25)
	}
	delete(t, "suspicious_x")
	socialSeed(n, add) // (2.0.13) first seen dancing in a club, works in a bar...
	return t
}

// traitsOf: their values (written or seeded).
func traitsOf(n NPC) map[string]int {
	if n.TraitsByHand {
		return traitsOfRaw(n)
	}
	return alignTraits(n, traitsOfRaw(n)) // (2.0.14) inside what their ped type allows
}

func traitsOfRaw(n NPC) map[string]int {
	if len(n.TraitVals) == 0 {
		return seededTraits(n)
	}
	if len(n.TraitVals) >= len(traitDefs) {
		return n.TraitVals
	}
	out := map[string]int{} // (1.26) traits added later get their starting value
	for k, v := range seededTraits(n) {
		out[k] = v
	}
	for k, v := range n.TraitVals {
		out[k] = v
	}
	return out
}

func traitWord(v int) string {
	a := v
	if a < 0 {
		a = -a
	}
	switch {
	case a >= 80:
		return "extremely"
	case a >= 60:
		return "very"
	case a >= 45:
		return "quite"
	}
	return "somewhat"
}

// traitsLens: their strongest traits as plain words, for prompts.
func traitsLens(n NPC, max int) string {
	t := traitsOf(n)
	type kv struct {
		d TraitDef
		v int
	}
	var l []kv
	for _, d := range traitDefs {
		if v := t[d.Key]; v >= 35 || v <= -35 {
			l = append(l, kv{d, v})
		}
	}
	sort.SliceStable(l, func(i, j int) bool { return abs(l[i].v) > abs(l[j].v) })
	if len(l) > max {
		l = l[:max]
	}
	var parts []string
	for _, x := range l {
		name := x.d.Pos
		if x.v < 0 {
			name = x.d.Neg
		}
		parts = append(parts, fmt.Sprintf("%s %s (%+d)", traitWord(x.v), strings.ToLower(name), x.v))
	}
	if len(parts) == 0 {
		return "even-keeled: no extreme traits"
	}
	return strings.Join(parts, ", ")
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// traitsSection: the block in a character's profile.
func traitsSection(n NPC) string {
	return "### Traits (the lens for everything: what you notice, how you judge it, what you say and how, what you remember)\n" + traitsLens(n, 12) + "\n"
}

// talkChance (1.25): how likely a companion is to speak up when the Game Master checks in, from their
// traits: talkative and extroverted people speak up more, reserved and introverted ones less.
func talkChance(n NPC, base float64) float64 {
	t := traitsOf(n)
	f := 1 + 0.6*float64(t["talkative"])/100 + 0.4*float64(t["extroverted"])/100
	f *= drunkChatter(n.Key) // (2.0.13)
	p := base * f
	if p < 0.05 {
		p = 0.05
	}
	if p > 0.95 {
		p = 0.95
	}
	return p
}

var traitsMu sync.Mutex
var traitsPending = map[string]bool{}
var traitsSem = make(chan struct{}, 1)

// ensureTraits: people without trait values get them written (meta role) from their bio, else seeded.
func ensureTraits(id string) {
	n := npcSnapshot(id)
	if n.Key == "" || len(n.TraitVals) > 0 {
		return
	}
	traitsMu.Lock()
	if traitsPending[n.Key] {
		traitsMu.Unlock()
		return
	}
	traitsPending[n.Key] = true
	traitsMu.Unlock()
	go func() {
		defer func() { traitsMu.Lock(); delete(traitsPending, n.Key); traitsMu.Unlock() }()
		traitsSem <- struct{}{}
		defer func() { <-traitsSem }()
		writeTraits(n.Key)
	}()
}

// writeTraits: the meta role rates the 54 traits from who they are. Falls back to seeded values.
func writeTraits(key string) map[string]int {
	n := npcSnapshot(key)
	if n.Key == "" {
		if p, ok := personaByKey(key); ok {
			n = p
		} else {
			return nil
		}
	}
	var vals map[string]int
	if roleUsable("meta") && (n.Bio != nil || n.Quick != nil) {
		about := bioText(n)
		if fs := firstSeenText(n); fs != "" {
			about += "\n" + fs // (2.0.13)
		}
		if at := archetypeTruth(n); at != "" {
			about += "\n" + at // (2.0.14)
		}
		prompt := "Rate this person's traits for a GTA VI role-play.\n\n## The person\n" + about +
			"\n\n## Traits\nEach line is key: +trait / -opposite. Give every key a whole number from -100 (all the way to the opposite) to +100 (all the way to the trait); 0 is neither. " + traitGuidance + "\n" + traitKeysText() +
			"\nReply with one JSON object only: {\"key\": number, ...} with every key."
		if out, err := chatMin(charRole(), []Msg{{Role: "user", Content: prompt}}, n.Name+" (traits)", 1500); err == nil {
			out = stripThinking(out)
			if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
				vals = parseTraits(json.RawMessage(out[i : j+1]))
			}
		}
	}
	vals = alignTraits(n, socialFloor(n, fillTraits(n, vals)))
	withNPC(n.Key, func(x *NPC) { x.TraitVals = vals })
	saveNPCStore()
	return vals
}

// fillTraits: missing keys get the seeded value.
func fillTraits(n NPC, vals map[string]int) map[string]int {
	seed := seededTraits(n)
	if vals == nil {
		return seed
	}
	for k, v := range seed {
		if _, ok := vals[k]; !ok {
			vals[k] = v
		}
	}
	return vals
}

const traitGuidance = "Most people are moderate (-40 to +40) with a handful of strong traits that make them who they are. This is Vice City: ordinary people are a little crazy, crude and rough around the edges; friendly enough, but proper, patient and respectful are rarely high, judgmental and humorous often are; hotheads are common. Criminals, gang members and addicts are much worse. Perverted is negative for almost everyone. social_media_obsessed is neutral or negative for most people (0 to -70): only a few clout-chasers and influencer types are positive. Fit the values to their job, money, age, sex and group. Someone first seen dancing, twerking or partying, or met in a bar or club, is very social: friendly, talkative and extroverted well above +40; someone who works in a bar, club or restaurant is used to chatting with strangers."

// /api/fw/traits: the definitions; /api/fw/npc/{key}/traits: read, set (drag) or rewrite one person's.
func traitsAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/traits", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"traits": traitDefs})
	})
	mux.HandleFunc("GET /api/fw/npc/{key}/traits", func(w http.ResponseWriter, r *http.Request) {
		n, ok := personaOrNPC(r.PathValue("key"))
		if !ok {
			fail(w, 404, "no such NPC")
			return
		}
		writeJSON(w, map[string]any{"values": traitsOf(n), "written": len(n.TraitVals) > 0, "lens": traitsLens(n, 12)})
	})
	// (2.0.5) per-NPC "persist after death": "on", "off" or "" (the setting)
	mux.HandleFunc("POST /api/fw/npc/{key}/afterdeath", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Value string `json:"value"`
		}
		_ = readJSON(r, &in)
		n, ok := personaOrNPC(r.PathValue("key"))
		if !ok {
			fail(w, 404, "no such NPC")
			return
		}
		withNPC(n.Key, func(x *NPC) {
			switch in.Value {
			case "on":
				t := true
				x.KeepAfterDeath = &t
			case "off":
				f := false
				x.KeepAfterDeath = &f
			default:
				x.KeepAfterDeath = nil
			}
		})
		saveNPCStore()
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/fw/npc/{key}/traits", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Values     map[string]int `json:"values"`
			Regenerate bool           `json:"regenerate"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		n, ok := personaOrNPC(r.PathValue("key"))
		if !ok {
			fail(w, 404, "no such NPC")
			return
		}
		if in.Regenerate {
			withNPC(n.Key, func(x *NPC) { x.TraitVals, x.TraitsByHand = nil, false })
			v := writeTraits(n.Key)
			writeJSON(w, map[string]any{"values": v})
			return
		}
		cur := map[string]int{}
		for k, v := range traitsOf(n) {
			cur[k] = v
		}
		for k, v := range in.Values {
			if _, ok := traitDef(k); ok {
				cur[k] = clampTrait(v)
			}
		}
		withNPC(n.Key, func(x *NPC) { x.TraitVals, x.TraitsByHand = cur, true })
		saveNPCStore()
		writeJSON(w, map[string]any{"values": cur})
	})
}

// talkStyle (1.27): the Talkative trait sets how long their lines run and how often they ask things back.
func talkStyle(n NPC) string {
	t := traitsOf(n)
	v := t["talkative"]
	inq := ""
	switch {
	case v >= 60:
		inq = "You're very talkative: your lines run to the long end (up to two full sentences), you add a detail or a story, and you often ask a question back."
	case v >= 25:
		inq = "You're talkative: a sentence or two, and now and then a question back."
	case v <= -60:
		inq = "You're very reserved: as few words as possible, often a single word or a short phrase, and you almost never ask anything back."
	case v <= -25:
		inq = "You're reserved: short lines, and you rarely ask questions."
	}
	if t["extroverted"] <= -50 && inq == "" {
		inq = "You're introverted: short lines, you don't start conversations."
	}
	return inq
}
