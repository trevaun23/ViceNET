package main

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Making friends (2.0.10).
//
// Before this, talking to someone only nudged how much they liked the player by half a point a line, however
// well or badly it went, so a stranger almost never warmed up enough to share a number. Now:
//
//  1. Each person has a way they like to be talked to, from their traits: what wins them over and what puts
//     them off (approachLikes). It's in their prompt, not said outright: they show it, and leave hints.
//  2. Everyone is open to a conversation in their own way (a shy one gives short answers but doesn't shut a
//     friendly stranger down).
//  3. After an introduction (the first exchanges), they end with one natural question or remark that hints at
//     who they are ("You always walk up to strangers like that?", "Is that your car?").
//  4. Every line they say back to the player carries how the player's line landed with them (VIBE: -3..+3,
//     stripped before it's spoken). That moves how much they like the player for real (rapport).
//  5. Warmed up enough, they may offer their number themselves; asked for it too early, they deflect in their
//     own way (a condition, a joke, "maybe next time").

type likeRule struct {
	key        string
	pos        bool // the trait's positive pole (true) or its negative pole
	like, dont string
}

var approachRules = []likeRule{
	{"humorous", true, "banter and jokes, someone who doesn't take themselves too seriously", "stiff, humorless small talk"},
	{"humorous", false, "being taken seriously and talked to straight", "clowning around and corny jokes"},
	{"friendly", true, "warmth and a smile", "coldness and rudeness"},
	{"friendly", false, "someone who gives them a reason to talk instead of just barging in", "being crowded or pushed by a stranger"},
	{"trusting", false, "people who are upfront about who they are and what they want", "nosy personal questions too early"},
	{"trusting", true, "honesty; they open up quickly to someone who seems genuine", "being lied to"},
	{"flirtatious", true, "flirting back, a bit of playful tension", "dull, timid approaches"},
	{"flirtatious", false, "respect and taking it slow", "cheesy pickup lines and being hit on straight away"},
	{"respectful", true, "good manners", "pushy, disrespectful behavior"},
	{"proper", true, "clean, polite talk", "crude talk and vulgar jokes"},
	{"proper", false, "rough, unfiltered banter", "prissy, stuck-up talk"},
	{"materialistic", true, "nice cars, money and success", "someone who seems broke or cheap"},
	{"status_seeking", true, "people with status, connections, a nice ride", "being looked down on"},
	{"empathetic", true, "someone who asks how they're actually doing and listens", "self-centered people who only talk about themselves"},
	{"talkative", true, "being asked about themselves and their day", "one-word answers"},
	{"talkative", false, "short, easy back-and-forth", "being interrogated with question after question"},
	{"attention_seeking", true, "compliments and attention", "being ignored"},
	{"attention_seeking", false, "low-key conversation", "being fussed over or loudly complimented"},
	{"extroverted", true, "invitations, plans, going out", "boring, going-nowhere talk"},
	{"extroverted", false, "a calm one-on-one", "loud, over-the-top energy"},
	{"confrontational", true, "someone who can hold their own and push back", "pushovers"},
	{"confrontational", false, "calm, easygoing people", "aggression and arguing"},
	{"fashion_conscious", true, "someone who notices their style", "sloppy, careless looks"},
	{"thrill_seeker", true, "excitement: fast cars, a little danger", "playing it safe and boring"},
	{"thrill_seeker", false, "feeling safe", "reckless talk and danger"},
	{"romantic", true, "sweet, thoughtful gestures", "crass come-ons"},
	{"crime_loving", true, "a bit of an edge, street smarts", "goody-goodies and snitches"},
	{"crime_loving", false, "decent, law-abiding people", "crime talk and guns waved around"},
	{"party_loving", true, "talk of nights out, clubs, a good time", "homebody talk"},
	{"foodie", true, "talking about good food and places to eat", ""},
	{"sensitive", true, "kindness and tact", "teasing and insults, even as a joke"},
	{"sensitive", false, "teasing and roasting each other", ""},
	{"patient", false, "getting to the point", "rambling and stalling"},
	{"ambitious", true, "people with drive and plans", "aimless slackers"},
	{"judgmental", true, "people who seem to have it together", "anything they find trashy"},
	{"perverted", true, "innuendo and dirty jokes", "prudes"},
	{"perverted", false, "clean, decent talk", "sleazy innuendo"},
}

// approachLikes: what wins them over and what puts them off (strongest first).
func approachLikes(n NPC) (likes, dislikes []string) {
	tv := traitsOf(n)
	type hit struct {
		s    int
		like string
		dont string
	}
	var hits []hit
	for _, r := range approachRules {
		v, ok := tv[r.key]
		if !ok {
			continue
		}
		if (r.pos && v >= 30) || (!r.pos && v <= -30) {
			hits = append(hits, hit{abs(v), r.like, r.dont})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].s > hits[j].s })
	for _, h := range hits {
		if len(likes) < 3 && h.like != "" {
			likes = append(likes, h.like)
		}
		if len(dislikes) < 3 && h.dont != "" {
			dislikes = append(dislikes, h.dont)
		}
	}
	return
}

// opennessText: how open to a conversation they are, in their own way.
func opennessText(n NPC) string {
	switch archetypeOf(n) { // (2.0.14)
	case "gang":
		return "A stranger walking up to you gets sized up: suspicion first, a hard stare or a \"the fuck you want?\"; disrespect gets you in their face fast. Earn it and you're cool."
	case "tweaker":
		return "A stranger walking up gets twitchy suspicion, a hustle, or a rant: your mood swings fast, and you snap easily."
	case "vagrant":
		return "A stranger walking up is either a mark for some change or a hassle: you're rough and quick to snap, though a little kindness or cash goes a long way."
	}
	if t := socialOpenness(n); t != "" {
		return t // (2.0.13) out partying, or works somewhere social
	}
	tv := traitsOf(n)
	f, t, e := tv["friendly"], tv["talkative"], tv["extroverted"]
	switch {
	case f >= 30 && (t >= 30 || e >= 30):
		return "You're easy to talk to: you'll happily chat with a stranger who's friendly."
	case f <= -30 && t <= -30:
		return "You're guarded and quiet with strangers, but not a wall: a friendly stranger gets short answers and a chance; they have to earn more."
	case f <= -30:
		return "You're wary of strangers at first: you'll talk, but you make them work for it."
	case t <= -30 || e <= -30:
		return "You're shy or reserved: short answers at first, warmer once someone puts you at ease. You don't shut a friendly stranger down."
	}
	return "You're open to a conversation with a friendly stranger, in your own way."
}

var (
	rpMu        sync.Mutex
	rpExchanges = map[string]int{}       // NPC key -> lines said back to the player (this session)
	rpLastVibe  = map[string]int{}       // NPC key -> last vibe
	rpScore     = map[string]float64{}   // NPC key -> rapport this session (sum of vibes)
	rpOffered   = map[string]time.Time{} // NPC key -> when the "offer your number" nudge was last shown
)

var rpIntroRe = regexp.MustCompile(`(?i)\b(i'?m|i am|my name'?s|my name is|call me|name'?s)\s+[a-z]`)

// rapportNote: for their prompt while they're talking to the player and don't have each other's numbers.
func rapportNote(n NPC, speaker, target string, trigger string) []string {
	if target != "player" || n.Key == "" || n.Police || hasContact(speaker) {
		return nil
	}
	r := getRelation(n.Key, "player")
	lv := relationLevel(r)
	if lv == "enemy" {
		return nil
	}
	var out []string
	likes, dislikes := approachLikes(n)
	line := opennessText(n)
	if len(likes) > 0 {
		line += " What wins you over: " + strings.Join(likes, "; ") + "."
	}
	if len(dislikes) > 0 {
		line += " What puts you off: " + strings.Join(dislikes, "; ") + "."
	}
	line += " You never say this outright: you show it. Warm up when " + playerName() + " gets it right, cool off when they don't, and leave little hints in what you ask, notice or light up about, so they can figure you out."
	out = append(out, line)
	rpMu.Lock()
	ex := rpExchanges[n.Key]
	offered := rpOffered[n.Key]
	rpMu.Unlock()
	if ex < 2 && (r.Familiarity <= 2 || rpIntroRe.MatchString(trigger)) {
		// (2.0.90) no quotable examples: the model kept saying the example ("You always walk up to people like
		// that?") to everyone. One angle per conversation, picked at random, described not quoted.
		out = append(out, "You've only just met. After you answer, you may leave an opening that hints at who you are and how you like to be talked to: "+rapportAngle()+". Say it in your own words, tied to what was actually said and to the place; not every reply needs one. Never comment on the way they came up to you or started talking (no \"do you always walk up to people like that\" or anything like it): it's been said far too often.")
	}
	mood := "neutral so far"
	warm := r.Affinity // the vibes go into affinity
	switch {
	case warm >= 30:
		mood = "you're really enjoying talking to them"
	case warm >= 15:
		mood = "you're warming up to them"
	case warm <= -10:
		mood = "they're rubbing you the wrong way"
	}
	out = append(out, "How "+playerName()+" is doing with you so far: "+mood+".")
	switch {
	case warm >= 22 && time.Since(offered) > 5*time.Minute:
		out = append(out, "You like them enough that if it feels natural, you could offer to swap numbers or ask to keep in touch (GiveContactToPlayer) - only if it fits the moment and who you are.")
		rpMu.Lock()
		rpOffered[n.Key] = time.Now()
		rpMu.Unlock()
	case warm < 12:
		out = append(out, "If they ask for your phone number now, it's too soon for you: deflect in your own way (a joke, a condition, \"maybe if I see you around again\") - don't give it yet unless they've really won you over.")
	}
	return out
}

var vibeRe = regexp.MustCompile(`(?im)^\s*\**VIBE\**\s*:\s*([+-]?\s*\d)\s*\**\s*$`)

// splitVibe: "VIBE: +2" out of a reply (how the player's line landed), 0 when there's none.
func splitVibe(reply string) (string, int, bool) {
	m := vibeRe.FindStringSubmatchIndex(reply)
	if m == nil {
		return reply, 0, false
	}
	v, err := strconv.Atoi(strings.ReplaceAll(reply[m[2]:m[3]], " ", ""))
	if err != nil {
		return strings.TrimSpace(reply[:m[0]] + reply[m[1]:]), 0, false
	}
	if v > 3 {
		v = 3
	}
	if v < -3 {
		v = -3
	}
	return strings.TrimSpace(reply[:m[0]] + reply[m[1]:]), v, true
}

// applyVibe: how the player's line landed moves how much they like the player (rapport, for real).
func applyVibe(speaker string, n NPC, vibe int) {
	if n.Key == "" {
		return
	}
	rpMu.Lock()
	rpExchanges[n.Key]++
	rpLastVibe[n.Key] = vibe
	rpScore[n.Key] += float64(vibe)
	rpMu.Unlock()
	if vibe == 0 {
		return
	}
	aff := float64(vibe) * 4
	if vibe > 0 {
		// diminishing returns once they already like the player a lot
		r := getRelation(n.Key, "player")
		aff *= math.Max(0.35, 1-r.Affinity/120)
	}
	bumpRelation(speaker, "player", 0, aff, fmt.Sprintf("the player's line landed %+d", vibe))
}

// rapportAngle (2.0.90): one way to keep a first conversation going, at random, so strangers don't all open the
// same way.
func rapportAngle() string {
	angles := []string{
		"something about your own day, mood or where you're headed",
		"a remark about something you both can see right here (the place, a car, the weather, someone passing)",
		"a question about what they're up to around here",
		"a light tease about something they said (not about how they approached you)",
		"a bit of your own opinion or a complaint that shows your personality",
		"asking their name, or giving yours",
		"something about your work or what you were just doing",
		"a remark about the neighbourhood or what's going on in town",
		"a question about something they're wearing, carrying or driving",
		"just answering and letting a pause hang, waiting to see what they say next",
	}
	return angles[rand.Intn(len(angles))]
}
