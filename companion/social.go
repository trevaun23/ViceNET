package main

import (
	"fmt"
	"strings"
)

// How social someone is from what they were doing and where, the first time ViceNet saw them (2.0.13).
// Someone first seen twerking or dancing ("lite stand joh makeitrain far"), partying or drinking with others,
// or met in a bar or club (Bar Jack of Hearts) is out to be social: very friendly, talkative and easy to approach.
// Someone whose job is in a social place (a bar, a club, a restaurant) is used to chatting with strangers.
// It feeds their seeded traits, the trait-writing prompt (with a floor afterwards so the model can't make the
// twerking woman in the club a shy introvert), how much they chatter, and how open they are to the player.

var socialPostureWords = []struct {
	w string
	v int
}{
	{"makeitrain", 3}, {"twerk", 3}, {"dance", 3}, {"dancing", 3}, {"party", 3}, {"club", 2}, {"strip", 2}, {"pole", 2}, {"cheer", 2},
	{"flirt", 3}, {"hangout", 2}, {"hang out", 2}, {"drink", 1}, {"beer", 1}, {"cocktail", 1}, {"toast", 2}, {"selfie", 1}, {"music", 1},
	{"guitar", 1}, {"bongo", 1}, {"musician", 1}, {"chat", 1}, {"smoke", 0}, {"beg", -1}, {"sleep", -2}, {"passed out", -2}, {"read", -1},
	{"sit ground", -1}, {"tweak", -1},
}

// postureSocial: how social what they're doing is (-2..3), and the activity name.
func postureSocial(scenario string) int {
	s := strings.ToLower(scenario)
	if s == "" {
		return 0
	}
	best, found := 0, false
	for _, x := range socialPostureWords {
		if strings.Contains(s, x.w) {
			if !found || x.v > best || (best <= 0 && x.v < best) {
				best, found = x.v, true
			}
		}
	}
	return best
}

var socialPlaceWords = []string{"bar", "club", "lounge", "pub", "tavern", "nightclub", "strip", "casino", "party", "cantina", "saloon",
	"jack of hearts", "cabaret", "brewery", "beer", "cocktail", "hookah", "karaoke", "disco"}

// placeSocial: 2 for a bar / club / lounge, 1 for any other social place (food, entertainment, beach, park...),
// -1 for a quiet one (bank, church, hospital...), 0 otherwise.
func placeSocial(name, kind string) int {
	low := " " + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return ' '
	}, strings.ToLower(name)) + " "
	for _, w := range socialPlaceWords {
		if strings.Contains(low, " "+w+" ") || strings.Contains(low, " "+w+"s ") {
			return 2
		}
	}
	switch kind {
	case "social":
		return 1
	case "quiet":
		return -1
	}
	return 0
}

// noteFirstSeen: what they were doing and where, the first time (people whose traits aren't rated yet).
// Caller holds npcMu (from the snapshot update).
func noteFirstSeen(n *NPC, p Ped) {
	if n.FirstNoted || len(n.TraitVals) > 0 || p.Veh {
		return
	}
	n.FirstNoted = true
	n.FirstDoing = scenarioName(p.Scnt)
	kind, name := placeKind(p.X, p.Y, intOf(p))
	n.FirstPlace = name
	sc := postureSocial(n.FirstDoing) + placeSocial(name, kind)
	if sc > 4 {
		sc = 4
	}
	if sc < -2 {
		sc = -2
	}
	n.FirstSocial = sc
}

// workSocial: their usual day has them working somewhere social (a bar, club, restaurant, beach...).
func workSocial(n NPC) bool {
	for _, it := range scheduleOf(n) {
		if strings.EqualFold(it.Category, "work") && placeSocial(it.LocationName, "") >= 2 {
			return true
		}
	}
	o := strings.ToLower(n.Occupation)
	for _, w := range []string{"bartend", "waitress", "waiter", "server", "dancer", "stripper", "promoter", "dj", "hostess", "bouncer", "barista", "bottle girl"} {
		if strings.Contains(o, w) {
			return true
		}
	}
	return false
}

// socialness: 0 (ordinary) up to 5 (out to be social), from where/what they were first seen at and their job.
func socialness(n NPC) int {
	s := n.FirstSocial
	if workSocial(n) {
		s += 2
	}
	if s < 0 {
		s = 0
	}
	if s > 5 {
		s = 5
	}
	return s
}

// socialSeed: the seeded-trait push for a social first sighting / job.
func socialSeed(n NPC, add func(k string, v int)) {
	k := n.FirstSocial
	if k != 0 {
		add("friendly", 10*k)
		add("talkative", 14*k)
		add("extroverted", 14*k)
		add("trusting", 4*k)
		if k > 0 {
			add("party_loving", 12*k)
			add("energetic", 8*k)
			add("humorous", 5*k)
		}
		if postureSocial(n.FirstDoing) >= 3 {
			add("flirtatious", 15)
			add("attention_seeking", 15)
			add("spontaneous", 15)
		}
	}
	if workSocial(n) {
		add("talkative", 20)
		add("extroverted", 15)
		add("friendly", 15)
	}
}

// socialFloor: after the model rated them, a social first sighting keeps them social.
func socialFloor(n NPC, vals map[string]int) map[string]int {
	s := socialness(n)
	if s < 2 || vals == nil {
		return vals
	}
	floor := map[string]int{"friendly": 10 + 10*s, "talkative": 15 + 12*s, "extroverted": 15 + 12*s}
	if n.FirstSocial >= 3 {
		floor["party_loving"] = 50
	}
	for k, f := range floor {
		if f > 85 {
			f = 85
		}
		if vals[k] < f {
			vals[k] = f
		}
	}
	return vals
}

// firstSeenText: for the trait-writing and bio prompts.
func firstSeenText(n NPC) string {
	var b []string
	if n.FirstDoing != "" {
		b = append(b, "doing \""+n.FirstDoing+"\"")
	}
	if n.FirstPlace != "" {
		b = append(b, "at "+n.FirstPlace)
	}
	if len(b) == 0 {
		return ""
	}
	t := "When first seen they were " + strings.Join(b, ", ") + "."
	switch s := socialness(n); {
	case s >= 3:
		t += " That says they're out to be social: very friendly, talkative, extroverted and easy to approach."
	case s >= 2:
		t += " That's a social setting: they're more talkative and open with strangers than most."
	case n.FirstSocial < 0:
		t += " That's a quiet or withdrawn setting."
	}
	if workSocial(n) {
		t += " They work somewhere social, so they're used to chatting with strangers all day."
	}
	return t
}

// socialOpenness: overrides opennessText for the very social.
func socialOpenness(n NPC) string {
	switch s := socialness(n); {
	case s >= 3:
		return "You're out to have a good time and very easy to talk to: a stranger striking up a conversation is part of the fun, and you give as good as you get."
	case s >= 2:
		return "You're in a social mood and easy to approach: you chat with strangers readily."
	}
	return ""
}

// postureChatter: a chattiness factor from what they're doing right now (dancing in the club: much chattier).
func postureChatter(p Ped) float64 {
	switch v := postureSocial(scenarioName(p.Scnt)); {
	case v >= 3:
		return 2.2
	case v >= 1:
		return 1.4
	case v < 0:
		return 0.6
	}
	return 1
}

var _ = fmt.Sprint
