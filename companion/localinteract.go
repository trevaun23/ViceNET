package main

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// Local interactions (1.16.2): every person gets a short list of things around them they can use, each with an
// ID, and one action, LocalInteraction {id, what}, to use one. What the game lets a script do with them:
//   - the nearest seat or spot (bench, chair, bar stool, railing, wall...): the game's own scenario at that spot
//     (TASK_USE_NEAREST_SCENARIO_TO_COORD) — sit, lean, smoke, drink, whatever the spot is for;
//   - a shop, stand or bar nearby: walk in, and buy something (it goes into their ViceNet inventory);
//   - a positioned thing from the game's data (drive-thru speaker, pool table, EV charger...): walk to it and
//     use whatever scenario the game has there.
// The game gives scripts no way to pick up a single prop (an apple on a stand) or press an elevator button, so
// those are buys and walk-ups, not object handling.

type LocalThing struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Kind  string  `json:"kind"`           // do (what someone near is doing), seat, shop, thing
	Scen  int64   `json:"scen,omitempty"` // do: the game's activity (scenario type hash)
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Z     float64 `json:"z"`
	D     float64 `json:"d"`
}

var (
	localMu     sync.Mutex
	localThings = map[string][]LocalThing{} // NPC key -> the list they were shown last
)

func localThingsFor(s *Snapshot, p Ped) []LocalThing {
	var out []LocalThing
	// (1.19) what the people around are doing right now: each is something the game can do right here, so
	// it's first on the list ("do what the guy by the wall is doing: leaning, smoking")
	if !p.Veh {
		seen := map[int64]bool{p.Scnt: p.Scnt != 0}
		type obs struct {
			q Ped
			d float64
		}
		var os []obs
		for _, q := range s.Peds {
			if q.ID == p.ID || q.Dead || !q.Human || q.Veh || q.Scnt == 0 || seen[q.Scnt] {
				continue
			}
			if d := pedDist(p, q); d < 30 {
				os = append(os, obs{q, d})
			}
		}
		sort.Slice(os, func(i, j int) bool { return os[i].d < os[j].d })
		for _, o := range os {
			if seen[o.q.Scnt] || len(out) >= 6 {
				continue
			}
			seen[o.q.Scnt] = true
			what := postureOf(o.q)
			if what == "" {
				what = scenarioName(o.q.Scnt)
			}
			if what == "" {
				continue
			}
			out = append(out, LocalThing{Label: fmt.Sprintf("do what %s is doing: %s", otherFor(p.ID, o.q), what), Kind: "do", Scen: o.q.Scnt,
				X: o.q.X, Y: o.q.Y, Z: o.q.Z, D: o.d})
		}
	}
	if !p.Veh {
		out = append(out, LocalThing{Label: "the nearest seat or spot to sit, lean or hang out at (whatever is right here)", Kind: "seat", X: p.X, Y: p.Y, Z: p.Z})
	}
	loadRuntimeExtras()
	for _, t := range rtThings {
		if d := math.Hypot(t.X-p.X, t.Y-p.Y); d < 30 && math.Abs(t.Z-p.Z) < 6 {
			out = append(out, LocalThing{Label: t.Name, Kind: "thing", X: t.X, Y: t.Y, Z: t.Z, D: d})
		}
	}
	for _, sp := range spotsNear(p.X, p.Y, 45, 5, nil) {
		k := strings.ToLower(sp.Kind)
		if k == "" || strings.Contains(k, "district") {
			continue
		}
		out = append(out, LocalThing{Label: fmt.Sprintf("%s (%s): go in, buy something", sp.Name, sp.Kind), Kind: "shop", X: sp.X, Y: sp.Y, Z: p.Z, D: math.Hypot(sp.X-p.X, sp.Y-p.Y)})
	}
	// (2.0.15) someone following you only picks things near you, in the same building, nothing like the bins
	if n := npcSnapshot(p.ID); n.Following || n.Guard {
		keep := out[:0]
		for _, t := range out {
			if followerThingOK(s, t) {
				keep = append(keep, t)
			}
		}
		out = keep
	}
	// what people are doing first (closest first), then the rest by distance
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Kind == "do") != (out[j].Kind == "do") {
			return out[i].Kind == "do"
		}
		return out[i].D < out[j].D
	})
	if len(out) > 12 {
		out = out[:12]
	}
	for i := range out {
		out[i].ID = fmt.Sprintf("L%d", i+1)
	}
	return out
}

// localThingsText: the list for a person's prompt (and it's remembered for their LocalInteraction).
func localThingsText(id string) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(id)
	if !ok {
		return ""
	}
	l := localThingsFor(s, p)
	n := npcSnapshot(id)
	localMu.Lock()
	localThings[n.Key] = l
	localMu.Unlock()
	var b strings.Builder
	for _, t := range l {
		if ago, done := localDoneAgo(n.Key, t.Label); done {
			fmt.Fprintf(&b, "- (done %s ago: %s; you finished it, move on)\n", humanDur(ago), t.Label)
			continue
		}
		if t.D > 0 {
			fmt.Fprintf(&b, "- %s: %s, %.0f m\n", t.ID, t.Label, t.D)
		} else {
			fmt.Fprintf(&b, "- %s: %s\n", t.ID, t.Label)
		}
	}
	return strings.TrimSpace(b.String())
}

// localInteraction carries out LocalInteraction {id, what}.
func localInteraction(s *Snapshot, n NPC, id, what string) string {
	// (2.0.42) a companion in a car (or following you in theirs) doesn't wander off to a local thing
	if p, ok := s.ped(n.ID); ok && (n.Following || n.Guard || p.Follower || p.Guard) && (p.Veh || carFollowing(n.Key)) {
		docWrite("action", n.Name+": LocalInteraction skipped (your companion is in a car)")
		return ""
	}
	localMu.Lock()
	l := localThings[n.Key]
	localMu.Unlock()
	if len(l) == 0 {
		if p, ok := s.ped(n.ID); ok {
			l = localThingsFor(s, p)
		}
	}
	var t *LocalThing
	for i := range l {
		if strings.EqualFold(strings.TrimSpace(id), l[i].ID) {
			t = &l[i]
		}
	}
	if t == nil {
		return ""
	}
	if _, done := localDoneAgo(n.Key, t.Label); done {
		publish("action", n.Name, "LocalInteraction: already did "+t.Label+" (skipped)", nil)
		return "" // (1.30) done a moment ago: not again
	}
	localDone(n.Key, t.Label)
	// (1.27) they're off to do it: the conversation package lets go (it kept them standing there, looking at you)
	// (1.28) a local interaction lasts 60-90 seconds (a walk there on top for places further off): they do it,
	// playing the fitting animation, then go back to what they were doing before (a follower follows again)
	stay := time.Duration(60+rand.Intn(31)) * time.Second
	if t.D > 15 {
		stay += time.Duration(t.D/1.4) * time.Second // walking there
	}
	releaseForAction(n.ID, stay)
	if n.Following || n.Guard {
		startDetour(n, stay, "LocalInteraction") // (2.0.15) with the 6 m / walk-off / other-building rules
	}
	if t.Kind == "seat" {
		act("sit", n, "", "")
		return "LocalInteraction: " + t.Label
	}
	if t.Kind == "do" {
		// a seat, a wall, a bar: the free spot next to where they're doing it; anything else (smoking, the phone,
		// drinking, dancing): right where you are
		l := strings.ToLower(t.Label)
		if strings.Contains(l, "sitting") || strings.Contains(l, "leaning") || strings.Contains(l, "lying") || strings.Contains(l, "bench") || strings.Contains(l, "bar") {
			act("use_near", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", t.X, t.Y, t.Z))
		} else {
			act("scenario", n, "", fmt.Sprintf("%d:%d", uint32(t.Scen), stay.Milliseconds()))
		}
		publish("action", n.Name, n.Name+": "+t.Label, nil)
		return ""
	}
	act("goto", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", t.X, t.Y, t.Z))
	go func(t LocalThing) {
		for i := 0; i < 90; i++ {
			time.Sleep(time.Second)
			w := currentWorld()
			if w == nil {
				continue
			}
			p, ok := w.ped(n.ID)
			if !ok || p.Combat || p.Flee {
				return
			}
			if math.Hypot(p.X-t.X, p.Y-t.Y) < 3.5 {
				switch t.Kind {
				case "shop":
					item := strings.TrimSpace(what)
					if item == "" {
						item = "something"
					}
					place := strings.SplitN(t.Label, " (", 2)[0]
					staff := staffNear(w, t.X, t.Y, n.ID)
					if staff != "" {
						// (1.30) someone works there (or is there): they order from them, out loud
						sendCmd("ACT", "approach", n.ID, staff, "")
						st, it := staff, item
						go func() {
							time.Sleep(4 * time.Second)
							trig := fmt.Sprintf("(You're at the counter of %s. Order %s from %s, short and natural.)", place, it, npcName(st))
							requestSpeak(P2Urgent, "order", trig, 0, func(ts *SpeechTurn) { npcRespondT(n.ID, st, trig, 2, ts) })
						}()
						publish("action", n.Name, n.Name+" orders "+item+" at "+place, nil)
					} else if iid := interiorAt(t.X, t.Y, t.Z); iid > 0 || peopleNear(w, t.X, t.Y, n.ID, 12) > 0 {
						// (1.28) a real walk-in interior: they go in on foot and use whatever is in there (a counter, a
						// shelf, a seat) for the visit; nobody disappears
						act("use_near", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", t.X, t.Y, t.Z))
						publish("action", n.Name, n.Name+" is in "+place+" buying "+item, nil)
					} else {
						// a facade the game has no interior behind: they go "in" (out of the world for the visit)
						// instead of touching the door and walking off
						act("go_inside", n, "", fmt.Sprint(stay.Milliseconds()))
						publish("action", n.Name, n.Name+" went inside "+place+" and bought "+item, nil)
					}
					withNPC(n.Key, func(x *NPC) { x.Items = append(x.Items, item) })
					addMemory(n.Key, "You got "+item+" at "+place+". Done: you have it now, no need to go back.")
				default:
					// whatever the game has right there to use (sit, lean, look), for the visit
					act("use_near", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", t.X, t.Y, t.Z))
				}
				return
			}
		}
	}(*t)
	return "LocalInteraction: " + t.Label
}

// Done interactions (1.30): what someone did lately (so they don't go and do the same thing again and again).
var (
	localDoneMu sync.Mutex
	localDoneAt = map[string]map[string]time.Time{}
)

func localDoneKey(label string) string {
	return strings.ToLower(strings.TrimSpace(strings.SplitN(label, " (", 2)[0]))
}

func localDone(key, label string) {
	localDoneMu.Lock()
	defer localDoneMu.Unlock()
	if localDoneAt[key] == nil {
		localDoneAt[key] = map[string]time.Time{}
	}
	localDoneAt[key][localDoneKey(label)] = time.Now()
}

func localDoneAgo(key, label string) (time.Duration, bool) {
	localDoneMu.Lock()
	defer localDoneMu.Unlock()
	if t, ok := localDoneAt[key][localDoneKey(label)]; ok && time.Since(t) < 25*time.Minute {
		return time.Since(t), true
	}
	return 0, false
}

func humanDur(d time.Duration) string {
	if d < time.Minute {
		return "a moment"
	}
	return fmt.Sprintf("%d min", int(d.Minutes()))
}

// staffNear: someone working at a spot (the game's service group, or using a scenario right there).
func staffNear(s *Snapshot, x, y float64, except string) string {
	if s == nil {
		return ""
	}
	best, bd := "", 12.0
	for _, q := range s.Peds {
		if q.ID == except || q.Dead || !q.Human || q.Follower || q.Guard || q.Prot {
			continue
		}
		d := math.Hypot(q.X-x, q.Y-y)
		if d >= bd {
			continue
		}
		if groupName(uint32(q.Grp)) == "REL_SERVICE" || (q.Scen && d < 6) {
			best, bd = q.ID, d
		}
	}
	return best
}

func peopleNear(s *Snapshot, x, y float64, except string, r float64) int {
	n := 0
	if s == nil {
		return 0
	}
	for _, q := range s.Peds {
		if q.ID != except && !q.Dead && q.Human && math.Hypot(q.X-x, q.Y-y) < r {
			n++
		}
	}
	return n
}
