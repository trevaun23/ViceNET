package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

var dayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
var monthNames = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// month0 turns the game's month into 0..11 (GTA uses 0-based months; accept 1..12 too).
func month0(m int) int {
	if m >= 0 && m <= 11 {
		return m
	}
	if m == 12 {
		return 11
	}
	return 6
}

func timeOfDay(h int) string {
	switch {
	case h < 5:
		return "late night"
	case h < 8:
		return "early morning"
	case h < 12:
		return "morning"
	case h < 14:
		return "midday"
	case h < 18:
		return "afternoon"
	case h < 21:
		return "evening"
	default:
		return "night"
	}
}

func clockText(s *Snapshot) string {
	k := s.Clock
	h12, ap := k.H%12, "AM"
	if h12 == 0 {
		h12 = 12
	}
	if k.H >= 12 {
		ap = "PM"
	}
	day := "unknown day"
	if k.Dow >= 0 && k.Dow < 7 {
		day = dayNames[k.Dow]
	}
	return fmt.Sprintf("%d:%02d %s (%s), %s %s %d, %d", h12, k.M, ap, timeOfDay(k.H), day, monthNames[month0(k.Mon)], k.Day, k.Yr)
}

func temperatureText(s *Snapshot, weather string) string {
	f := estimateTempF(month0(s.Clock.Mon), s.Clock.H, weather)
	if C().MetricTemperature {
		return fmt.Sprintf("about %.0f°C", (f-32)*5/9)
	}
	return fmt.Sprintf("about %.0f°F", f)
}

// pedState describes what a ped is doing, from the game's flags (1.16: how they move, where they stand,
// what's in their hand).
func pedState(p Ped) string {
	var st []string
	switch {
	case p.Dead:
		return "dead"
	case p.Combat && p.Mel:
		st = append(st, "in a fist fight")
	case p.Combat:
		st = append(st, "fighting")
	case p.Flee:
		st = append(st, "running away in fear")
	case p.Ragdoll:
		st = append(st, "lying on the ground")
	case p.Stun:
		st = append(st, "being tased")
	}
	if !p.Veh {
		if po := postureOf(p); po != "" && !p.Combat && !p.Flee {
			st = append(st, po) // (1.17) leaning is not sitting
		} else if m := moveText(p.Mv); m != "" && !(p.Flee && (p.Mv == "run" || p.Mv == "sprint")) {
			st = append(st, m)
		}
		if f := footText(p.Foot); f != "" && p.Mv != "swim" && p.Mv != "underwater" && !p.Wat {
			st = append(st, f)
		}
		if p.Wat && p.Mv != "swim" && p.Mv != "underwater" {
			st = append(st, "in the water")
		}
	}
	w := weaponText(p.Wpn)
	switch {
	case p.Shoot && w != "":
		st = append(st, "shooting "+w)
	case p.Shoot:
		st = append(st, "shooting")
	case p.Aimg && w != "":
		st = append(st, "aiming "+w)
	case w != "":
		st = append(st, "holding "+w)
	case p.Armed:
		st = append(st, "holding a weapon")
	}
	if p.Veh {
		if v := pedVehicleText(p.Vmk, p.Drv); v != "" {
			st = append(st, v)
		} else {
			st = append(st, "in a vehicle")
		}
	}
	if p.HP > 0 && p.HP < 120 {
		st = append(st, "injured")
	}
	if a := animalWith(currentWorld(), p); a != "" {
		st = append(st, a) // (1.23) a dog on a leash
	}
	if len(st) == 0 {
		return "going about their day"
	}
	return strings.Join(st, ", ")
}

func relText(r int) string {
	switch r {
	case 0:
		return "friendly companion"
	case 1, 2:
		return "friendly"
	case 4:
		return "dislikes the player"
	case 5:
		return "hostile to the player"
	}
	return "neutral"
}

func playerText(s *Snapshot) string {
	p := s.Player
	var st []string
	if p.Veh {
		what := "driving"
		if !p.Drv {
			what = "riding as a passenger (NOT driving)"
			for _, q := range s.Peds {
				if q.Inpv && q.Drv {
					what = "riding as a passenger (" + npcName(q.ID) + " is driving)"
				}
			}
		}
		if v := vehicleInfo(p.Vmk); v != "" {
			what += " a " + v
		}
		st = append(st, fmt.Sprintf("%s (%.0f mph)", what, p.Speed*2.237))
		if p.VInfo != nil {
			if t := vehStateText(*p.VInfo); t != "" {
				st = append(st, t)
			}
		}
		if r := radioName(p.Radio); r != "" {
			st = append(st, "radio on "+r)
		}
	} else {
		foot := "on foot"
		if m := moveText(p.Mv); m != "" {
			foot = m
		}
		if f := footText(p.Foot); f != "" {
			foot += " " + f
		}
		st = append(st, foot)
	}
	w := weaponText(p.Wpn)
	switch {
	case p.Shooting && w != "":
		st = append(st, "shooting "+w)
	case p.Shooting:
		st = append(st, "shooting")
	case w != "":
		st = append(st, "holding "+w)
	case p.Armed:
		st = append(st, "holding a weapon")
	}
	if p.Aim != "" && p.Aim != noID {
		st = append(st, "aiming at someone")
	}
	if p.Wanted > 0 {
		st = append(st, fmt.Sprintf("wanted by the police (%d star%s)", p.Wanted, plural(p.Wanted)))
	}
	if p.MaxHP > 0 && float64(p.HP) < float64(p.MaxHP)*0.5 {
		st = append(st, "visibly hurt")
	}
	who := "a man"
	if !p.Male {
		who = "a woman"
	}
	return who + ", " + strings.Join(st, ", ")
}

// worldContext: the shared situation block for every prompt.
func worldContext(s *Snapshot) string {
	if s == nil {
		return "No game data yet."
	}
	w, raining := weatherNow(s) // (2.0.88) the real weather, not the type's name
	var b strings.Builder
	fmt.Fprintf(&b, "Place: Vice City, Leonida; %s\n", describeLocation(s.Player.X, s.Player.Y, s.Player.Interior))
	fmt.Fprintf(&b, "Time: %s\n", clockText(s))
	fmt.Fprintf(&b, "Weather: %s", w)
	b.WriteString(weatherNextText(s))
	if s.Weather.Rain != nil && !raining {
		b.WriteString("; it is NOT raining right now (don't say it is, and nobody is wet from rain)")
	}
	fmt.Fprintf(&b, "; temperature %s (estimated)\n", temperatureText(s, w))
	fmt.Fprintf(&b, "The player: %s\n", playerText(s))
	if l := lookText(s); l != "" {
		fmt.Fprintf(&b, "The player is looking at: %s\n", l)
	}
	if v := vehiclesText(s, s.Player.X, s.Player.Y, 6); v != "" {
		fmt.Fprintf(&b, "Vehicles around: %s\n", v)
	}
	if sp := spotsText(s.Player.X, s.Player.Y, s.Player.H, 350, 7); sp != "" {
		fmt.Fprintf(&b, "Places around (names from the game's Portuguese text: say them in English): %s\n", sp)
	}
	return b.String()
}

// nearbyText: who else is around the speaker, closest to them first (1.16: distances from the speaker, not
// from the player, and who they're with first).
func nearbyText(s *Snapshot, self string, max int) string {
	if s == nil {
		return ""
	}
	ox, oy := s.Player.X, s.Player.Y
	sp, isPed := s.ped(self)
	if isPed {
		ox, oy = sp.X, sp.Y
	}
	type pd struct {
		p Ped
		d float64
	}
	var list []pd
	for _, p := range s.Peds {
		if p.ID == self || !p.Human {
			continue
		}
		list = append(list, pd{p, math.Hypot(p.X-ox, p.Y-oy)})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].d < list[j].d })
	var b strings.Builder
	if isPed {
		if c := companionsText(s, self); c != "" {
			b.WriteString(c + "\n")
		}
		pn := playerName()
		if pn != "the player" {
			pn += " (the player)"
		}
		pt := ""
		if t := statusTagOf("player"); t != "" {
			pt = " | " + t // (statustags.go) a mod's status on the player
		}
		fmt.Fprintf(&b, "- %s: %.0f m from you%s%s%s\n", pn, math.Hypot(s.Player.X-ox, s.Player.Y-oy), playerWearingTag(), crewText(s, self), pt) // (2.0.90) what they have on
	}
	n := 0
	refs := map[string]string{} // (2.0.50) P1, P2...: who GoOver goes to
	for _, x := range list {
		if n >= max {
			break
		}
		if isPed && (isTogether(self, x.p.ID) || x.d < 2.5) {
			continue // already listed above
		}
		where := "from you"
		if !isPed {
			where = "from the player"
		}
		who := lookOf(x.p)
		if isPed {
			who = otherFor(self, x.p)
		}
		line := fmt.Sprintf("- %s, %.0f m %s, %s", who, x.d, where, pedState(x.p))
		if isPed && x.p.ID != "" {
			ref := fmt.Sprintf("P%d", len(refs)+1)
			refs[ref] = x.p.ID
			line = fmt.Sprintf("- [%s] %s", ref, line[2:])
		}
		if g := groupTag(s, self, x.p); g != "" {
			line += " | " + g
		}
		if t := statusTagOf(x.p.ID); t != "" {
			line += " | " + t // (statustags.go) what a mod says about them ("topless", "in a scene with ...")
		}
		// (1.18) what anyone can tell about the people close by (and what you know if you know them)
		if x.d < 15 && n < 5 && x.p.ID != "" {
			if pl := publicLine(x.p); pl != "" {
				line += " | " + pl
			}
			if w := wearingOf(x.p.ID); w != "" { // (2.0.90)
				line += " | wearing " + w
			}
			if isPed {
				if k := knownAbout(self, x.p.ID); k != "" {
					line += " | " + k
				}
			}
		}
		b.WriteString(line + "\n")
		n++
	}
	if isPed {
		peopleRefMu.Lock()
		peopleRefs[self] = refs
		peopleRefMu.Unlock()
	}
	if b.Len() == 0 {
		return "nobody else close by"
	}
	return strings.TrimSpace(b.String())
}

// npcContext: everything about one NPC for its dialogue prompt.
func npcContext(s *Snapshot, n NPC) string {
	var b strings.Builder
	b.WriteString(describePersona(n) + "\n")
	if s != nil {
		if p, ok := s.ped(n.ID); ok {
			fmt.Fprintf(&b, "Right now: %s; %.0f m from the player; attitude to the player: %s\n", pedState(p), s.distToPlayer(p), relText(p.Rel))
			if c := companionsText(s, n.ID); c != "" {
				b.WriteString("Who you're with:\n" + c + "\n")
			}
		}
	}
	b.WriteString("Clothing: not readable from the game in this build, so don't describe specific clothes.\n")
	if n.Following {
		b.WriteString("You are currently following the player around.\n")
	}
	if len(n.Memories) > 0 {
		b.WriteString("Things you remember today:\n")
		start := int(math.Max(0, float64(len(n.Memories)-8)))
		for _, m := range n.Memories[start:] {
			b.WriteString("- " + m + "\n")
		}
	}
	return b.String()
}

func historyText(n NPC, max int) string {
	if len(n.History) == 0 {
		return "(you haven't talked before)"
	}
	start := len(n.History) - max
	if start < 0 {
		start = 0
	}
	var b strings.Builder
	for _, l := range n.History[start:] {
		fmt.Fprintf(&b, "%s: %s\n", l.Speaker, l.Text)
	}
	return strings.TrimSpace(b.String())
}

// vehiclesText (1.15): the vehicles around, by name (runtime vehicle data): "a Lapwing Streamer (parked, 8 m
// west); a Declasse ... (driving past, 20 m north)". Unknown models are counted, not named.
func vehiclesText(s *Snapshot, x, y float64, max int) string {
	if s == nil {
		return ""
	}
	var parts []string
	unknown := 0
	for _, v := range s.Vehs {
		if v.Mine {
			continue
		}
		name := vehicleInfo(v.MK)
		if name == "" {
			unknown++
			continue
		}
		st := "parked"
		switch {
		case v.Speed > 2 && v.Driver != "":
			st = "driving by"
		case v.Driver != "" && v.Driver != noID:
			st = "someone at the wheel"
		}
		if vs := vehStateText(v); vs != "" {
			st += ", " + vs
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %.0f m %s)", name, st, math.Hypot(v.X-x, v.Y-y), compassDir(x, y, v.X, v.Y)))
		if len(parts) >= max {
			break
		}
	}
	if unknown > 0 {
		parts = append(parts, fmt.Sprintf("%d other vehicle(s)", unknown))
	}
	return strings.Join(parts, "; ")
}

// pedVehicleText: "driving a Vapid ..." / "riding in a ..." for someone in a vehicle ("" if not).
func pedVehicleText(vmk string, driving bool) string {
	name := vehicleInfo(vmk)
	if name == "" {
		return ""
	}
	if driving {
		return "driving a " + name
	}
	return "riding in a " + name
}
