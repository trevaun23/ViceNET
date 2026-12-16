package main

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"
)

// Intel Director stories around the player that don't target the player (1.17).

func inDirNote(s string) {
	inMu.Lock()
	inNote("Director: " + s)
	inMu.Unlock()
}

// storyPed: someone near the player who can take part in a story (on foot, calm, not a story character).
func storyPeds(s *Snapshot, max float64) []Ped {
	var out []Ped
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || p.PC != 0 || p.Combat || p.Flee || p.Follower || p.Guard || p.Conv {
			continue
		}
		if d := s.distToPlayer(p); d < 4 || d > max {
			continue
		}
		out = append(out, p)
	}
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

var argueTopics = []string{
	"money one of them owes the other", "a parking spot / someone's car got dinged", "an ex, and who's seeing who now",
	"someone cutting the line", "a deal that went bad", "who said what about whose family", "being late, again",
	"a phone that got broken", "the rent", "a bet on last night's game", "someone being too loud", "a job one of them lost",
}

func inArgument(s *Snapshot, mayFight bool) bool {
	ps := storyPeds(s, nearbyR())
	for i := range ps {
		for j := i + 1; j < len(ps); j++ {
			a, b := ps[i], ps[j]
			if a.Veh || b.Veh || pedDist(a, b) > 7 || isolatedFromPed(a, b) {
				continue
			}
			topic := "an argument: " + argueTopics[rand.Intn(len(argueTopics))] + ". It gets heated (shouting is fine)."
			fight := mayFight && familiarity(a.ID, b.ID) < 0.5 && rand.Intn(3) == 0
			if fight {
				topic += " By the last line one of them is ready to swing."
			}
			getNPC(a.ID)
			getNPC(b.ID)
			inDirNote(npcName(a.ID) + " and " + npcName(b.ID) + " argue")
			emitEvent("director_story", map[string]any{"story": "argument"}, a.ID, b.ID, EmitOpts{Text: npcName(a.ID) + " and " + npcName(b.ID) + " are arguing", ShortLived: true, Importance: 2})
			triggerGameMasterTopic(topic, a.ID, b.ID)
			if fight {
				aid, bid := a.ID, b.ID
				go func() {
					time.Sleep(25 * time.Second)
					w := currentWorld()
					if w == nil {
						return
					}
					pa, ok1 := w.ped(aid)
					pb, ok2 := w.ped(bid)
					if !ok1 || !ok2 || pa.Dead || pb.Dead || pedDist(pa, pb) > 10 {
						return
					}
					act("brawl", npcSnapshot(aid), bid, "")
					emitEvent("director_story", map[string]any{"story": "scuffle"}, aid, bid, EmitOpts{Text: npcName(aid) + " and " + npcName(bid) + " started a fist fight", ShortLived: true, Importance: 3})
					inDirNote(npcName(aid) + " swings at " + npcName(bid))
				}()
			}
			return true
		}
	}
	return false
}

func inPhoneCall(s *Snapshot) bool {
	for _, p := range storyPeds(s, 15) {
		if p.Veh && !(p.Open != nil && *p.Open) {
			continue
		}
		id := p.ID
		getNPC(id)
		who := []string{"their partner", "their mom", "a friend", "their boss", "a guy who owes them money", "their sister", "their dealer", "an ex", "a coworker", "their landlord"}[rand.Intn(10)]
		if inUsed(id + "|call") {
			continue // (1.31) one call per person; no reruns
		}
		inMarkUsed(id + "|call")
		trig := fmt.Sprintf("(Your phone just rang: it's %s. You answer. Say your side of the call: what it's about follows from your life.)", who)
		inDirNote(npcName(id) + " takes a call from " + who)
		requestSpeak(P3Reaction, "intel-phone", trig, 0, func(t *SpeechTurn) {
			npcRespondT(id, "phone", trig, 1, t)
			// a second beat of the same call, sometimes
			if rand.Intn(2) == 0 {
				time.Sleep(4 * time.Second)
				npcRespondT(id, "phone", "(Still on the same call. The other person said something back; answer it, then maybe wrap it up.)", 1, nil)
			}
		})
		return true
	}
	return false
}

// inNPCVisit: a persistent NPC who knows someone near the player comes to see them.
func inNPCVisit(s *Snapshot) bool {
	near := storyPeds(s, nearbyR()+20)
	for _, t := range near {
		tn := npcSnapshot(t.ID)
		if tn.Key == "" {
			continue
		}
		for _, r := range relationsOf(t.ID, 1) {
			other, _ := r["with"].(string)
			if other == "" || other == "player" {
				continue
			}
			var v NPC
			found := false
			for _, n := range personas() {
				if n.Key == other {
					v, found = n, true
				}
			}
			if !found {
				continue
			}
			if v.ID != "" {
				if q, here := s.ped(v.ID); here && pedDist(q, t) < 30 {
					continue // already with them
				}
			}
			if inUsed("visit|" + v.Key + "|" + tn.Key) {
				continue // (1.31) not the same visit twice
			}
			inMarkUsed("visit|" + v.Key + "|" + tn.Key)
			// (2.0.12) they come to the person they know, not past the player: spawned out of sight on the far side
			// of that person (away from the player), walk over to them, and the two talk. No shouting across the
			// street, no full visit routine (that one is for coming to see the player).
			if v.Deceased || strings.Trim(v.ModelKey, "0") == "" {
				continue
			}
			if _, ok := inWorld(s, v); ok {
				continue
			}
			// (2.0.49) never put closer than 100 m to the player; outdoors they come in their own car, park by
			// the person they know and walk the last bit
			dx, dy := t.X-s.Player.X, t.Y-s.Player.Y
			l := math.Max(1, math.Hypot(dx, dy))
			var id string
			var err error
			byCar := s.Player.Interior == 0
			if byCar {
				id, _, err = spawnInCarMin(v, s, false, 100)
			} else {
				out := math.Max(28, 100-l+5)
				sx, sy := t.X+dx/l*out, t.Y+dy/l*out
				id, err = spawnPersonAt(v, sx, sy, t.Z, 0)
			}
			if err != nil {
				continue
			}
			linkEntity(v.Key, id)
			keepAlive(id)
			withNPC(v.Key, func(x *NPC) { x.Despawned = false })
			notePlacedNear(id)
			inDirNote(v.Name + " comes by to see " + tn.Name)
			tid, vname, tname, vkey := t.ID, v.Name, tn.Name, v.Key
			tx, ty, tz := t.X, t.Y, t.Z
			go func() {
				time.Sleep(1500 * time.Millisecond)
				if byCar {
					driveParkWalk(npcSnapshot(vkey), tx, ty, tz, tname, true)
					for t0 := time.Now(); time.Since(t0) < 5*time.Minute; time.Sleep(time.Second) {
						w := currentWorld()
						if w == nil {
							continue
						}
						a, ok := w.ped(id)
						if ok && (a.Dead || a.Combat) {
							return
						}
						if _, driving := drivingTo(vkey); ok && !a.Veh && !driving {
							break
						}
					}
				}
				sendCmd("ACT", "approach", id, tid, "")
				for t0 := time.Now(); time.Since(t0) < 30*time.Second; time.Sleep(time.Second) {
					w := currentWorld()
					if w == nil {
						continue
					}
					a, ok1 := w.ped(id)
					b, ok2 := w.ped(tid)
					if !ok1 || !ok2 {
						return
					}
					if pedDist(a, b) < 4 {
						break
					}
				}
				triggerGameMasterTopic(vname+" came by to see "+tname+"; they talk about something from their own lives (not about anyone around them)", id, tid)
			}()
			return true
		}
	}
	return false
}

// inErrand: someone walks into a shop or up to a stand nearby and buys something.
func inErrand(s *Snapshot) bool {
	for _, p := range storyPeds(s, nearbyR()) {
		if p.Veh || p.Scen {
			continue
		}
		l := localThingsFor(s, p)
		var shops []LocalThing
		for _, t := range l {
			if t.Kind == "shop" && t.D > 4 && t.D < 40 {
				shops = append(shops, t)
			}
		}
		if len(shops) == 0 {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.ID == "" {
			getNPC(p.ID)
			n = npcSnapshot(p.ID)
		}
		sh := shops[rand.Intn(len(shops))]
		localMu.Lock()
		localThings[n.Key] = l
		localMu.Unlock()
		item := []string{"a coffee", "smokes", "a soda", "gum", "a lottery ticket", "a snack", "a beer", "water", "a phone charger"}[rand.Intn(9)]
		if localInteraction(s, n, sh.ID, item) == "" {
			continue
		}
		place := strings.SplitN(sh.Label, " (", 2)[0]
		inDirNote(n.Name + " goes to " + place + " for " + item)
		id := p.ID
		trig := fmt.Sprintf("(You're heading into %s to grab %s. Mutter something about it to yourself.)", place, item)
		requestSpeak(P4Continuation, "", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "self", trig, 1, t) })
		return true
	}
	return false
}

// inCarjack: an armed gang member near the player pulls a driver out and takes the car.
func inCarjack(s *Snapshot) bool {
	if s.Player.Wanted > 0 {
		return false
	}
	for _, p := range storyPeds(s, nearbyR()) {
		if p.Veh {
			continue
		}
		n := npcSnapshot(p.ID)
		if !(strings.HasPrefix(strings.ToLower(n.ModelName), "g_") || strings.Contains(strings.ToLower(n.Group), "gang")) {
			continue
		}
		v, ok := nearestCar(s, p, true, 30)
		if !ok {
			continue
		}
		act("jack_car", n, v.ID, "")
		emitEvent("director_story", map[string]any{"story": "carjack"}, p.ID, v.Driver, EmitOpts{Text: n.Name + " is carjacking someone", ShortLived: true, Importance: 3})
		inDirNote(n.Name + " carjacks a car")
		id := p.ID
		trig := "(You're jacking this car right now. Shout at the driver to get out.)"
		requestSpeak(P2Urgent, "intel-carjack", trig, 0, func(t *SpeechTurn) { npcRespondT(id, v.Driver, trig, 1, t) })
		return true
	}
	return false
}

// inJoinIn (1.19): someone near the player who's just standing around does what someone else here is doing
// (leans on the wall next to them, lights up, sits at the bar, gets on the phone), for real.
func inJoinIn(s *Snapshot) bool {
	for _, p := range storyPeds(s, nearbyR()) {
		if p.Veh || p.Scen || p.Mv == "run" || p.Mv == "sprint" {
			continue
		}
		var dos []LocalThing
		for _, t := range localThingsFor(s, p) {
			if t.Kind == "do" && t.D < 15 {
				dos = append(dos, t)
			}
		}
		if len(dos) == 0 {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.ID == "" {
			getNPC(p.ID)
			n = npcSnapshot(p.ID)
		}
		t := dos[rand.Intn(len(dos))]
		localMu.Lock()
		localThings[n.Key] = []LocalThing{t}
		localMu.Unlock()
		localInteraction(s, n, t.ID, "")
		inDirNote(n.Name + ": " + t.Label)
		return true
	}
	return false
}
