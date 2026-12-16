package main

import (
	"fmt"
	"strings"
)

// (2.0.56) What companions know about the player: how much money they have and whether the car they're in is
// stolen. Both come from the game itself through ViceNet.asi:
//   - money: the game's own wallet getters (wallet cash, bank, safehouse stash, total), read every 5 s; missing
//     when the game build doesn't match (then companions are told nothing about it);
//   - the car: the game's stolen flag on the car the player is in (IS_VEHICLE_STOLEN), plus ViceNet's own sighting
//     of the player getting in right after someone else got out of it (a carjack). The game has no "registered
//     to" query plugins can read, so "not stolen" is the closest there is to "their own car".
// Only for the player's companions (followers and bodyguards); each can be switched off in Settings.

func isCompanionNPC(n NPC) bool { return n.Following || n.Guard }

// playerMoneyNote: the player's money, for a companion's prompt.
func playerMoneyNote(n NPC) []string {
	if !C().CompKnowMoney || !isCompanionNPC(n) {
		return nil
	}
	s := currentWorld()
	if s == nil || s.Player.Cash == nil {
		return nil
	}
	pl := s.Player
	parts := []string{fmt.Sprintf("$%s cash on them", commas(int(*pl.Cash)))}
	if pl.Bank != nil {
		parts = append(parts, fmt.Sprintf("$%s in the bank", commas(int(*pl.Bank))))
	}
	if pl.Stash != nil && *pl.Stash > 0 {
		parts = append(parts, fmt.Sprintf("$%s stashed at the safehouse", commas(int(*pl.Stash))))
	}
	line := playerName() + " has " + joinAnd(parts)
	if pl.WTot != nil && len(parts) > 1 {
		line += fmt.Sprintf(" ($%s all told)", commas(int(*pl.WTot)))
	}
	line += ". You know roughly how they're doing for money; it isn't something to bring up unless it matters (paying, splitting, a score, being broke)."
	return []string{line}
}

// playerCarNote (2.0.56, wider in 2.0.77): the car the player is in, for anyone in it with them or close by:
// what kind of car it is (so they can react to it: a supercar, a beater, a police car) and its state, and
// whose it is. The game's own stolen flag (and a carjack ViceNet saw) says stolen; there's no "registered to"
// check plugins can read, so "not stolen" is the closest there is to "their own car". Companions know which
// (the "Companions know if your car is stolen" setting); a stranger doesn't, and is told not to assume.
func playerCarNote(n NPC) []string {
	s := currentWorld()
	if s == nil || !s.Player.Veh {
		return nil
	}
	p, d, ok := nearPlayer(n)
	comp := isCompanionNPC(n)
	if !ok || (!p.Inpv && d > 25 && !(comp && carFollowing(n.Key))) {
		return nil
	}
	car := carDesc(s.Player.Vmk)
	what := playerCarKind(s)
	line := fmt.Sprintf("%s is in %s", playerName(), car)
	if what != "" {
		line += ": " + what
	}
	if s.Player.Drv {
		line += ", driving it"
	}
	line += "."
	out := []string{line}
	took := csPlayerTook()
	stolen := took || (s.Player.VStl != nil && *s.Player.VStl)
	known := comp && C().CompKnowCar
	switch {
	case stolen && (known || took && d < 30):
		w := "It's a stolen car"
		if took {
			w = "It's a stolen car: they took it off someone just now"
		}
		out = append(out, w+". Not theirs, no insurance or payments of theirs on it: don't talk about their insurance, their car payments or the car being theirs. If it comes up, it's a stolen car (the heat, the cops, ditching it).")
	case !stolen && known && s.Player.VStl != nil && s.Player.Drv:
		out = append(out, "Nothing says it's stolen: as far as you can tell it's theirs.")
	default:
		out = append(out, "You don't know whose car it is: don't assume it's theirs (their insurance, their payments).")
	}
	return out
}

// playerCarKind: what kind of car the player's is, in a few words ("" if unknown): from ViceNet's own list of
// cars by the model, else the game's vehicle class; plus damage when it's badly damaged.
func playerCarKind(s *Snapshot) string {
	kind := ""
	loadRuntimeData()
	if v, ok := rtVehicles[normKey(s.Player.Vmk)]; ok && v.Name != "" {
		name := strings.ToLower(v.Name)
		for tier, list := range carTiers {
			for _, c := range list {
				if c.model == name {
					kind = c.kind + carTierWord[tier]
				}
			}
		}
	}
	if kind == "" && s.Player.VInfo != nil && s.Player.VInfo.Cls != nil {
		kind = vehClassWords[*s.Player.VInfo.Cls]
	}
	if vi := s.Player.VInfo; vi != nil && vi.HP != nil {
		hp := *vi.HP
		if hp > 1.5 {
			hp /= 100
		}
		switch {
		case hp < 0.35:
			kind = strings.TrimPrefix(kind+", badly smashed up", ", ")
		case hp < 0.7:
			kind = strings.TrimPrefix(kind+", dented and scraped", ", ")
		}
	}
	return kind
}

var carTierWord = map[string]string{"beater": " (old, cheap)", "mid": "", "rental": "", "high": " (expensive)", "super": " (very expensive, flashy: people notice it)",
	"truck": "", "muscle": " (loud)", "lowrider": "", "bike": ""}

// the game's vehicle class numbers (as ViceNet reads them; class 18 is emergency vehicles)
var vehClassWords = map[int]string{0: "a compact car", 1: "a sedan", 2: "an SUV", 3: "a coupe", 4: "a muscle car (loud)",
	5: "a classic sports car (a collector's car)", 6: "a sports car (fast, expensive)", 7: "a supercar (very expensive, flashy: people notice it)",
	8: "a motorcycle", 9: "an off-roader", 10: "an industrial vehicle", 11: "a utility vehicle", 12: "a van", 13: "a bicycle",
	14: "a boat", 15: "a helicopter", 16: "a plane", 17: "a service vehicle", 18: "an emergency vehicle (police car, ambulance or fire truck)",
	19: "a military vehicle", 20: "a commercial truck"}

func joinAnd(p []string) string {
	switch len(p) {
	case 0:
		return ""
	case 1:
		return p[0]
	}
	return strings.Join(p[:len(p)-1], ", ") + " and " + p[len(p)-1]
}
