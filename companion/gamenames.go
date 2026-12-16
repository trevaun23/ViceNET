package main

import (
	"strings"
	"unicode"
)

// Game-named people (2.0.13). Story and unique characters already have a name in their ped model
// (cs_jada_watts is Jada Watts). Anyone whose model isn't an ordinary ambient one (a_, s_, g_ ...) gets a name
// check first: if the model carries a name, that's their name, for good (no generated first name, no model
// picking one). Only when it doesn't does the usual naming run.

// nonAmbientModel: story / cutscene / unique characters (cs_, csb_, ig_, u_, hc_, player_).
func nonAmbientModel(model string) bool {
	m := strings.ToLower(model)
	for _, p := range []string{"cs_", "csb_", "ig_", "u_", "hc_", "player_", "mp_"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return false
}

// generic words that say what someone is, not who: models made of these carry no name.
var gnGeneric = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`cop cops police officer guard guards security boss worker workers girl girls boy boys man men woman women lady
		ladies guy guys dude dealer dealers chef cook bartender barman barmaid dancer stripper doctor doc nurse cashier clerk prisoner inmate tourist
		hooker pimp biker bikers gang gangster goon goons thug thugs pilot driver mechanic hipster hobo tramp homeless vendor staff crew agent agents
		sheriff deputy ranger paramedic medic fireman firefighter swat fib iaa merc mercs soldier army military mafia cartel henchman bodyguard valet
		waiter waitress barber priest jogger cyclist generic ped peds civ civilian civilians customer customers shopper hostage victim body corpse
		bouncer manager owner employee clerks attendant janitor cleaner maid butler chauffeur rapper dj singer fan fans reporter journalist cameraman
		photographer lawyer judge mayor senator kid kids child teen teens old young fat thin m f y o x male female mule runner lookout shooter
		sniper hitman buyer seller client john punter mark target gunman gunmen robber robbers thief burglar crook pusher junkie tweaker addict
		alien zombie clown mascot model models extra extras crowd npc test dummy temp double stunt stand in out`) {
		gnGeneric[w] = true
	}
}

// gameNameFor: the name in a non-ambient model ("cs_jada_watts" -> "Jada", "Watts"), ok=false when it has none.
func gameNameFor(model string) (first, last string, ok bool) {
	if !nonAmbientModel(model) {
		return "", "", false
	}
	f := strings.Split(strings.ToLower(model), "_")[1:]
	// u_m_y_name / mp_f_name: drop the sex and age letters
	for len(f) > 0 && len(f[0]) == 1 {
		f = f[1:]
	}
	var words []string
	for _, w := range f {
		if w == "" {
			continue
		}
		digits := true
		for _, c := range w {
			if !unicode.IsDigit(c) {
				digits = false
			}
		}
		if digits {
			continue // variant number
		}
		for _, c := range w {
			if !unicode.IsLetter(c) {
				return "", "", false // "cop2", "e1": not a name
			}
		}
		words = append(words, w)
	}
	if len(words) == 0 || len(words) > 3 {
		return "", "", false
	}
	for _, w := range words {
		if gnGeneric[w] || len(w) < 3 {
			return "", "", false
		}
	}
	title := func(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
	first = title(words[0])
	if len(words) > 1 {
		last = title(words[len(words)-1])
	}
	return first, last, true
}

// checkGameName: once per person, when their model is known. Caller holds npcMu (it runs inside updates).
func checkGameName(n *NPC) {
	if n.GameNameChecked || n.ModelName == "" {
		return
	}
	n.GameNameChecked = true
	if n.PCHash != "" && knownCharacter(parsePC(n.PCHash)) != "" {
		return
	}
	first, last, ok := gameNameFor(n.ModelName)
	if !ok {
		return
	}
	n.GameName = strings.TrimSpace(first + " " + last)
	n.First, n.Middle, n.Last = first, "", last
	n.KeepFirst = true
	n.Name = n.GameName
}
