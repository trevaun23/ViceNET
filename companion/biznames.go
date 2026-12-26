package main

// (2.2.51) A visit's plan is written before anyone is spawned, and the model gives the visitors names ("I'm Carla
// Mendoza with Metro Insurance"). The people who then come are named by the game's ped (a man: Errol). Errol went
// on to say "I'm Carla". Once the crew are there and named, every name the plan made up for them is swapped for the
// real ones, in order (the first made-up name is the leader's), in the opener, the purpose, the deal, both endings,
// the outcomes and their follow-ups. Names of real people (the player, the staff, anyone in the game) stay.

import (
	"regexp"
	"strings"
	"time"
)

var bizIntroNameRe = regexp.MustCompile(`(?i:\b(?:i'?m|i am|name'?s|my name is|this is|that'?s|with me is|me and)\s+)([A-Z][a-z]+)\b|\b([A-Z][a-z]+)(?:\s+[A-Z][a-z]+)?\s+(?:and I|here)\b`)
var bizCapWordRe = regexp.MustCompile(`\b[A-Z][a-z]{2,}\b`)

// bizCrewFirsts: the crew's first names, leader first (waits a little for their records).
func bizCrewFirsts(ev *bizEvent) []string {
	var out []string
	for t0 := time.Now(); time.Since(t0) < 4*time.Second; time.Sleep(250 * time.Millisecond) {
		out = out[:0]
		ids := append([]string{ev.Leader}, ev.IDs...)
		seen := map[string]bool{}
		missing := false
		for _, id := range ids {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			n := npcSnapshot(id)
			f := strings.Fields(firstNonEmpty(n.First, n.Name) + " ")
			if len(f) == 0 {
				missing = true
				continue
			}
			out = append(out, f[0])
		}
		if !missing && len(out) > 0 {
			break
		}
	}
	return out
}

// bizMadeUpNames: first names in the plan's texts that aren't anyone real: introduced ("I'm Carla", "this is
// Luis") or plainly a first name (ViceNet's name lists), in the order they first appear.
func bizMadeUpNames(texts []string, real map[string]bool) []string {
	var out []string
	seen := map[string]bool{}
	add := func(w string) {
		lw := strings.ToLower(w)
		if w == "" || seen[lw] || real[lw] {
			return
		}
		seen[lw] = true
		out = append(out, w)
	}
	for _, t := range texts {
		for _, m := range bizIntroNameRe.FindAllStringSubmatch(t, -1) {
			add(firstNonEmpty(m[1], m[2]))
		}
	}
	for _, t := range texts {
		for _, w := range bizCapWordRe.FindAllString(t, -1) {
			if _, known := nameSex(w); known {
				add(w)
			}
		}
	}
	return out
}

func bizRealNames() map[string]bool {
	real := map[string]bool{}
	for _, w := range strings.Fields(playerName()) {
		real[strings.ToLower(w)] = true
	}
	if s := currentWorld(); s != nil {
		for _, p := range s.Peds {
			if n := npcSnapshot(p.ID); n.Name != "" {
				for _, w := range strings.Fields(n.Name) {
					real[strings.ToLower(w)] = true
				}
			}
		}
	}
	for _, e := range activeEmployees() {
		for _, w := range strings.Fields(e.Name) {
			real[strings.ToLower(w)] = true
		}
	}
	return real
}

func bizFixNames(ev *bizEvent, pick *bizPick) {
	if ev == nil || pick == nil {
		return
	}
	crew := bizCrewFirsts(ev)
	if len(crew) == 0 {
		return
	}
	real := bizRealNames()
	for _, c := range crew {
		delete(real, strings.ToLower(c)) // a crew name the plan happened to use is still theirs
	}
	fields := []*string{&pick.Opener, &pick.Purpose, &pick.Deal, &pick.IfYes, &pick.IfNo, &ev.Purpose, &ev.Deal, &ev.IfYes, &ev.IfNo}
	for i := range pick.Outcomes {
		fields = append(fields, &pick.Outcomes[i].Description)
	}
	for i := range ev.Outcomes {
		fields = append(fields, &ev.Outcomes[i].Description)
	}
	var texts []string
	for _, f := range fields {
		texts = append(texts, *f)
	}
	// a follow-up may name someone else (their boss, a contact): searched for made-up names only through
	// introductions, but the crew's made-up names in it are swapped like everywhere else
	var follows []*string
	for i := range pick.Outcomes {
		follows = append(follows, &pick.Outcomes[i].FollowUp)
	}
	for i := range ev.Outcomes {
		follows = append(follows, &ev.Outcomes[i].FollowUp)
	}
	made := bizMadeUpNames(texts, real)
	if len(made) == 0 {
		return
	}
	swap := map[string]string{}
	for i, m := range made {
		if strings.EqualFold(m, crew[i%len(crew)]) {
			continue
		}
		if i < len(crew) {
			swap[m] = crew[i]
		} else {
			swap[m] = "" // more made-up names than people who came: just dropped below
		}
	}
	for _, f := range append(fields, follows...) {
		*f = bizSwapNames(*f, swap)
	}
	docWrite("intel", "business visit: the plan's names "+strings.Join(made, ", ")+" are really "+strings.Join(crew, ", "))
}

// bizSwapNames: each made-up first name (and a surname right after it) becomes the real first name; a name with
// no one to take it becomes "my partner".
func bizSwapNames(t string, swap map[string]string) string {
	for from, to := range swap {
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(from) + `(\s+[A-Z][a-z]+)?\b`)
		if to == "" {
			to = "my partner"
		}
		t = re.ReplaceAllStringFunc(t, func(m string) string {
			// keep the next word if it isn't a surname-looking word that only made sense with the old name
			parts := strings.Fields(m)
			if len(parts) == 2 {
				if _, known := nameSex(parts[1]); known || strings.EqualFold(parts[1], "And") {
					return to + " " + parts[1]
				}
			}
			return to
		})
	}
	return t
}

// crewmatesOf (2.2.52): the others who came with them on a business visit. People talk about a colleague standing
// with them ("Tyrone's got the paperwork"); the "about someone right here" guardrail dropped Joel's yes twice for it.
func crewmatesOf(id string) []string {
	ev := bizVisitorOf(id)
	if ev == nil {
		return nil
	}
	var out []string
	for _, x := range ev.IDs {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}
