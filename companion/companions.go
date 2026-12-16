package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Who is with whom (1.16). People need to know who is standing right next to them and who they came with:
// a man whose wife stands beside him can't say there's nobody there.
//
// Together means any of:
//   - the game put them in one buddy group (_ARE_BOTH_PEDS_IN_SAME_BUDDY_GROUP) or the same ped group;
//   - they ride in the same vehicle;
//   - for 6 of the last 8 seconds they stayed within 3 m of each other and moved the same way (walking side
//     by side, or standing together).
// People who are together become acquaintances (or more) in the relationship records once, so their bios and
// talk can treat them as a couple, friends or family.

type togetherRec struct {
	hist   uint8 // last 8 one-second samples, 1 = side by side
	bumped bool
	seen   time.Time
}

var (
	togMu      sync.Mutex
	together   = map[string]*togetherRec{}
	togLastAt  time.Time
	togLastPos = map[string][2]float64{}
	togStrong  = map[string]time.Time{} // pairs the game itself groups, last seen
)

func togKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

func bits8(x uint8) int {
	n := 0
	for ; x != 0; x &= x - 1 {
		n++
	}
	return n
}

// trackTogether: once a second, from the snapshot.
func trackTogether(s *Snapshot) {
	if s == nil {
		return
	}
	togMu.Lock()
	defer togMu.Unlock()
	now := time.Now()
	for _, b := range s.Buddies {
		togStrong[togKey(b[0], b[1])] = now
	}
	if now.Sub(togLastAt) < time.Second {
		return
	}
	togLastAt = now
	var ps []Ped
	for _, p := range s.Peds {
		if p.Human && !p.Dead && s.distToPlayer(p) < 60 {
			ps = append(ps, p)
		}
	}
	near := map[string]bool{}
	for i := 0; i < len(ps); i++ {
		for j := i + 1; j < len(ps); j++ {
			a, b := ps[i], ps[j]
			d := math.Hypot(a.X-b.X, a.Y-b.Y)
			if d > 3 || math.Abs(a.Z-b.Z) > 2 {
				continue
			}
			k := togKey(a.ID, b.ID)
			if a.Gix != "" && a.Gix == b.Gix {
				togStrong[k] = now
			}
			if a.Veh && b.Veh && a.Vmk != "" && a.Vmk == b.Vmk {
				togStrong[k] = now // same car
			}
			// moved the same way since the last sample (both standing counts too)
			same := true
			if pa, ok := togLastPos[a.ID]; ok {
				if pb, ok2 := togLastPos[b.ID]; ok2 {
					dax, day := a.X-pa[0], a.Y-pa[1]
					dbx, dby := b.X-pb[0], b.Y-pb[1]
					same = math.Hypot(dax-dbx, day-dby) < 1.2
				}
			}
			if same {
				near[k] = true
			}
		}
	}
	for k := range near {
		if together[k] == nil {
			together[k] = &togetherRec{}
		}
	}
	for k, r := range together {
		r.hist <<= 1
		if near[k] {
			r.hist |= 1
			r.seen = now
		}
		if r.hist == 0 && now.Sub(r.seen) > 30*time.Second {
			delete(together, k)
			continue
		}
		if !r.bumped && bits8(r.hist) >= 6 {
			r.bumped = true
			ids := strings.SplitN(k, "|", 2)
			go bumpRelation(ids[0], ids[1], 3, 15, "out together")
		}
	}
	for k, t := range togStrong {
		if now.Sub(t) > 2*time.Minute {
			delete(togStrong, k)
		} else if r := together[k]; r == nil || !r.bumped {
			if r == nil {
				r = &togetherRec{seen: now}
				together[k] = r
			}
			r.bumped = true
			ids := strings.SplitN(k, "|", 2)
			go bumpRelation(ids[0], ids[1], 3, 15, "out together")
		}
	}
	for k := range togLastPos {
		delete(togLastPos, k)
	}
	for _, p := range ps {
		togLastPos[p.ID] = [2]float64{p.X, p.Y}
	}
}

// forgetTogether (2.0.13): drops the side-by-side pairs someone is in (they're at work, not out with anyone).
func forgetTogether(id string) {
	if id == "" {
		return
	}
	togMu.Lock()
	defer togMu.Unlock()
	for k := range together {
		ids := strings.SplitN(k, "|", 2)
		if ids[0] == id || (len(ids) > 1 && ids[1] == id) {
			delete(together, k)
		}
	}
}

// isTogether: the game groups them, or they've been side by side for most of the last 8 seconds.
func isTogether(a, b string) bool {
	togMu.Lock()
	defer togMu.Unlock()
	k := togKey(a, b)
	if t, ok := togStrong[k]; ok && time.Since(t) < 2*time.Minute {
		return true
	}
	r := together[k]
	return r != nil && (bits8(r.hist) >= 6 || (r.bumped && time.Since(r.seen) < 20*time.Second))
}

// companionsOf: the people this person is out with, closest first.
func companionsOf(s *Snapshot, id string) []Ped {
	self, ok := s.ped(id)
	if !ok {
		return nil
	}
	var out []Ped
	selfWork := -1 // (2.0.13) at work: only the game's grouping or a shared car makes someone their company
	for _, p := range s.Peds {
		if p.ID != id && p.Human && !p.Dead && math.Hypot(p.X-self.X, p.Y-self.Y) < 12 && isTogether(id, p.ID) {
			if !strongTogether(id, p.ID) {
				if selfWork < 0 {
					selfWork = map[bool]int{true: 1, false: 0}[atWorkNow(s, self)]
				}
				if selfWork == 1 || atWorkNow(s, p) {
					continue
				}
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return math.Hypot(out[i].X-self.X, out[i].Y-self.Y) < math.Hypot(out[j].X-self.X, out[j].Y-self.Y)
	})
	return out
}

// lookOf: how someone looks to a stranger, from the game's ped model ("a young woman, a tourist").
func lookOf(p Ped) string {
	n := npcSnapshot(p.ID)
	g := "man"
	if !p.Male {
		g = "woman"
	}
	pp := parseModelName(n.ModelName)
	age := ""
	switch pp.Age {
	case "young":
		age = "young "
	case "older":
		age = "older "
	case "middle-aged":
		age = "middle-aged "
	}
	s := "a " + age + g
	if pp.Kind == "service worker / uniformed" {
		s += " in uniform"
	}
	if n.Police {
		s = "a police officer (" + g + ")"
	}
	switch {
	case strings.Contains(pp.Style, "tourist"):
		s += ", looks like a tourist"
	case pp.Style == "corporate":
		s += ", dressed for the office"
	case strings.Contains(pp.Style, "vagrant"):
		s += ", looks homeless"
	case pp.Style == "swim", pp.Outfit == "swim":
		s += ", in swimwear"
	}
	return s
}

// otherFor: how speaker sees person p: their name if they know each other, else their look.
func otherFor(speaker string, p Ped) string {
	n := npcSnapshot(p.ID)
	look := lookOf(p)
	if n.Key != "" && n.Name != "" && n.Name != "someone" && speaker != "" && speaker != "player" {
		r := getRelation(speaker, p.ID)
		if r.Familiarity >= 1 || isTogether(speaker, p.ID) {
			return fmt.Sprintf("%s (%s)", n.Name, strings.TrimPrefix(look, "a "))
		}
	}
	return look
}

// companionsText: the lines for a person's prompt about who they're with and who stands beside them.
func companionsText(s *Snapshot, id string) string {
	self, ok := s.ped(id)
	if !ok {
		return ""
	}
	var b strings.Builder
	with := map[string]bool{}
	for _, p := range companionsOf(s, id) {
		with[p.ID] = true
		d := math.Hypot(p.X-self.X, p.Y-self.Y)
		how := "out together with you"
		if self.Veh && p.Veh {
			how = "riding in the same vehicle as you"
		}
		fmt.Fprintf(&b, "- With you: %s%s, %.0f m away, %s (you came here together: a partner, family or friend; decide which fits both of you and keep it)\n", otherFor(id, p), wearingTag(p.ID), d, how)
	}
	if len(with) > 0 {
		b.WriteString("- Being out with them is no reason to brush off someone new who talks to you: you can still talk, joke, flirt or swap numbers in your own way, and bring your company into it when it fits.\n")
	}
	for _, p := range s.Peds {
		if p.ID == id || with[p.ID] || !p.Human || p.Dead {
			continue
		}
		if d := math.Hypot(p.X-self.X, p.Y-self.Y); d < 2.5 {
			fmt.Fprintf(&b, "- Right next to you (%.0f m): %s%s, %s\n", math.Max(d, 1), otherFor(id, p), wearingTag(p.ID), pedState(p))
		}
	}
	return strings.TrimSpace(b.String())
}

// crewText (1.22): who is with the player (their followers and bodyguards), as seen by self. Everyone around
// knows these people came with the player: they're the player's crew.
func crewText(s *Snapshot, self string) string {
	var names []string
	for _, p := range s.Peds {
		if p.ID == self || p.Dead || !p.Human {
			continue
		}
		n := npcSnapshot(p.ID)
		if !(p.Follower || p.Guard || n.Following || n.Guard) {
			continue
		}
		role := "with them"
		if p.Guard || n.Guard {
			role = "their bodyguard"
		}
		names = append(names, otherFor(self, p)+" ("+role+")"+wearingTag(p.ID))
	}
	if len(names) == 0 {
		return ""
	}
	if sn := npcSnapshot(self); sn.Following || sn.Guard {
		return "; you're part of their crew, together with " + strings.Join(names, ", ")
	}
	return "; their crew (came with them, on their side): " + strings.Join(names, ", ")
}

// groupTag (1.22): which group someone nearby belongs to: the player's crew, or the people they're out with.
func groupTag(s *Snapshot, self string, p Ped) string {
	n := npcSnapshot(p.ID)
	if p.Follower || p.Guard || n.Following || n.Guard {
		if sn := npcSnapshot(self); sn.Following || sn.Guard {
			return "in your crew with " + playerName()
		}
		return "with " + playerName() + " (part of their crew)"
	}
	var with []string
	for _, q := range companionsOf(s, p.ID) {
		if q.ID == self {
			with = append(with, "you")
			continue
		}
		with = append(with, otherFor(self, q))
		if len(with) >= 3 {
			break
		}
	}
	if len(with) == 0 {
		return ""
	}
	return "together with " + strings.Join(with, ", ")
}
