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

// Persistent cameos (1.23): the Intel Director reuses the people you've met. Someone persistent whose home, work,
// usual spots or last known place is around where you are now (within 300 m) shows up out of sight and goes
// about their life nearby: an NPC-to-NPC scene with someone there (a person they know first, else whoever is
// around). They keep their name, face, voice and memories.

var (
	camMu   sync.Mutex
	camLast = map[string]time.Time{}
)

// anchorsOf: the places someone is usually found.
func anchorsOf(n NPC) [][2]float64 {
	var out [][2]float64
	if n.Bio != nil && n.Bio.Address != nil && n.Bio.Address.X != 0 {
		out = append(out, [2]float64{n.Bio.Address.X, n.Bio.Address.Y})
	}
	if n.Quick != nil {
		if n.Quick.Home != nil && n.Quick.Home.X != 0 {
			out = append(out, [2]float64{n.Quick.Home.X, n.Quick.Home.Y})
		}
		for _, it := range n.Quick.Schedule {
			if it.LocationCoords[0] != 0 {
				out = append(out, [2]float64{it.LocationCoords[0], it.LocationCoords[1]})
			}
		}
	}
	if n.LastPos[0] != 0 || n.LastPos[1] != 0 {
		out = append(out, [2]float64{n.LastPos[0], n.LastPos[1]})
	}
	return out
}

// persistentNear: persistent people (not in the world right now) whose places are within r of (x, y).
func persistentNear(s *Snapshot, x, y, r float64) []NPC {
	type c struct {
		n NPC
		d float64
	}
	var cs []c
	for _, n := range personas() {
		if n.Police || isAnimalModel(n.ModelName) || strings.Trim(n.ModelKey, "0") == "" || n.Following || n.Guard {
			continue
		}
		if n.ID != "" {
			if _, here := s.ped(n.ID); here {
				continue
			}
		}
		best := 1e9
		for _, a := range anchorsOf(n) {
			best = math.Min(best, math.Hypot(a[0]-x, a[1]-y))
		}
		if best <= r {
			cs = append(cs, c{n, best})
		}
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].d < cs[j].d })
	out := make([]NPC, 0, len(cs))
	for _, x := range cs {
		out = append(out, x.n)
	}
	return out
}

// inPersistentCameo: the Director's story: a persistent NPC from around here shows up and has a scene.
func inPersistentCameo(s *Snapshot) bool {
	if s.Player.Veh || s.Player.Interior != 0 {
		return false
	}
	cands := persistentNear(s, s.Player.X, s.Player.Y, 300)
	camMu.Lock()
	var pick *NPC
	for i := range cands {
		if time.Since(camLast[cands[i].Key]) > 20*time.Minute {
			pick = &cands[i]
			camLast[pick.Key] = time.Now()
			break
		}
	}
	camMu.Unlock()
	if pick == nil {
		return false
	}
	n := *pick
	if _, ok := inWorld(s, n); ok {
		return false // (1.27) already around: no second one
	}
	// (2.0.49) at least 100 m off, in their own car: they drive up, park and get out, then go about their day
	id, how, err := knownArrives(n, s)
	if err != nil {
		docWrite("cameo", n.Name+": not brought ("+err.Error()+")")
		return false
	}
	inDirNote(n.Name + " (persistent) is around: their usual part of town (" + how + ")")
	return id != ""
}

// knownArrives (2.0.49): someone you've met turns up around you by chance (a cameo, the Director's run-in):
// never put closer than 100 m, and - you outdoors - in their own car: they drive up, park on the street off to
// the side of you, get out and go about their day (ambientScene), not over to you. Someone already out there
// is never moved: driving, they're sent over; on foot far off, they get into their car where they are. Inside a
// building: on foot, 100 m+ off.
func knownArrives(n NPC, s *Snapshot) (string, string, error) {
	const minD = 100.0
	if n.ID != "" {
		if e, ok := entityInfo(n.ID); ok && e.Exists && sameModel(e.MK, n.ModelKey) {
			d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y)
			id := n.ID
			switch {
			case e.Veh:
				notePlacedNear(id)
				go arriveByCar(n.Key, id)
				return id, fmt.Sprintf("already driving, %.0f m off", d), nil
			case d < minD:
				notePlacedNear(id)
				go ambientScene(n.Key, id, e.X, e.Y)
				return id, fmt.Sprintf("already around, %.0f m off", d), nil
			case s.Player.Interior == 0:
				if veh, _ := ownCarNearAt(n, Ped{ID: id, X: e.X, Y: e.Y, Z: e.Z}, s); veh != "" {
					sendCmd("ACT", "take_car", id, veh, "")
					notePlacedNear(id)
					go func() {
						for t0 := time.Now(); time.Since(t0) < 90*time.Second; time.Sleep(2 * time.Second) {
							if e, ok := entityInfo(id); !ok || !e.Exists {
								return
							} else if e.Veh {
								arriveByCar(n.Key, id)
								return
							}
						}
					}()
					return id, fmt.Sprintf("gets in their car %.0f m off", d), nil
				}
			}
			return "", "", fmt.Errorf("already out there on foot %.0f m off, no car by them", d)
		}
	}
	if s.Player.Interior != 0 {
		a := rand.Float64() * 2 * math.Pi
		d := minD + rand.Float64()*30
		x, y := s.Player.X+d*math.Cos(a), s.Player.Y+d*math.Sin(a)
		id, err := spawnPersonAt(n, x, y, s.Player.Z, 0)
		if err != nil {
			return "", "", err
		}
		knownLinked(n, id)
		go ambientScene(n.Key, id, x, y)
		return id, fmt.Sprintf("on foot, %.0f m off (you're inside)", d), nil
	}
	id, how, err := spawnInCarMin(n, s, false, minD)
	if err != nil {
		return "", "", err
	}
	knownLinked(n, id)
	go arriveByCar(n.Key, id)
	return id, how, nil
}

func knownLinked(n NPC, id string) {
	linkEntity(n.Key, id)
	keepAlive(id)
	withNPC(n.Key, func(x *NPC) { x.Respawns++; x.Despawned = false })
	notePlacedNear(id)
}

// arriveByCar (2.0.49): at the wheel, they drive to a spot about 30 m from the player (on their side), park,
// get out, then their ambient scene. Gives up if they're gone, in a fight, or it takes over 5 minutes.
func arriveByCar(key, id string) {
	s := currentWorld()
	if s == nil {
		return
	}
	n := npcSnapshot(key)
	ex, ey := s.Player.X+1, s.Player.Y
	if e, ok := entityInfo(id); ok && e.Exists {
		ex, ey = e.X, e.Y
	}
	a := math.Atan2(ey-s.Player.Y, ex-s.Player.X)
	tx, ty := s.Player.X+30*math.Cos(a), s.Player.Y+30*math.Sin(a)
	driveParkWalk(n, tx, ty, s.Player.Z, "", true)
	for t0 := time.Now(); time.Since(t0) < 5*time.Minute; time.Sleep(time.Second) {
		w := currentWorld()
		if w == nil {
			continue
		}
		p, ok := w.ped(id)
		if !ok {
			continue // still out of range, driving over
		}
		if p.Dead || p.Combat {
			return
		}
		if !p.Veh {
			if _, driving := drivingTo(key); !driving {
				time.Sleep(2 * time.Second)
				notePlacedNear(id)
				ambientScene(key, id, p.X, p.Y)
				return
			}
		}
	}
}

// nearHomeOrWork (2.0.38): within r of their home or a work spot of their day.
func nearHomeOrWork(n NPC, x, y, r float64) bool {
	if h := homeOf(n); h != nil && (h.X != 0 || h.Y != 0) && math.Hypot(h.X-x, h.Y-y) <= r {
		return true
	}
	for _, it := range scheduleOf(n) {
		if it.Category == "work" && it.LocationCoords[0] != 0 && math.Hypot(it.LocationCoords[0]-x, it.LocationCoords[1]-y) <= r {
			return true
		}
	}
	return false
}

// placed near the player (a cameo, a run-in): for 4 minutes nothing sends them over to the player to talk
// (the Game Master leaves them be) unless the player walks up to them.
var (
	placedMu   sync.Mutex
	placedNear = map[string]time.Time{}
)

func notePlacedNear(id string) {
	placedMu.Lock()
	placedNear[id] = time.Now()
	placedMu.Unlock()
}

func justPlacedNear(id string) bool {
	placedMu.Lock()
	defer placedMu.Unlock()
	return time.Since(placedNear[id]) < 4*time.Minute
}

// ambientScene (2.0.12): someone out living their day near the player, NOT coming over to them. They walk to a
// spot off to the side (about 16 m from the player, never at them), then one of:
//   - they talk to themselves about something going on in their life,
//   - their phone rings and they deal with an issue on the call (two beats, sometimes),
//   - they came with a friend (spawned next to them, out of sight) and the two of them talk,
//   - someone they know is around (not right next to the player): they go over to them and talk.
//
// Then they wander on. If the player walks up, it's a chance run-in (runin.go), not a visit.
func ambientScene(key, id string, sx, sy float64) {
	time.Sleep(1500 * time.Millisecond)
	s := currentWorld()
	if s == nil {
		return
	}
	n := npcSnapshot(key)
	// a spot off to the side of the player: the direction they came from, turned 70-110 degrees, 14-18 m out
	ang := math.Atan2(sy-s.Player.Y, sx-s.Player.X) + (70+rand.Float64()*40)*math.Pi/180*float64(1-2*rand.Intn(2))
	r := 14 + rand.Float64()*4
	px, py := s.Player.X+r*math.Cos(ang), s.Player.Y+r*math.Sin(ang)
	// someone they know, a fair way from the player
	var partner Ped
	for _, q := range storyPeds(s, nearbyR()+30) {
		if q.ID == id || s.distToPlayer(q) < 10 {
			continue
		}
		if getRelation(n.Key, npcSnapshot(q.ID).Key).Familiarity > 0 {
			partner = q
			break
		}
	}
	kind := rand.Intn(3) // 0 self-talk, 1 phone, 2 friend
	if partner.ID != "" && rand.Intn(2) == 0 {
		kind = 3
	}
	why := "their day"
	if it, ok := scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); ok && it.LocationName != "" {
		why = strings.ToLower(firstNonEmpty(it.Category, "errands")) + " at " + it.LocationName
	}
	var friend string
	if kind == 2 {
		if name := pickFriendModel(firstNonEmpty(n.ModelName, modelNameFor(n.ModelKey)), ""); name != "" {
			if fid, err := spawnPedAt(modelKeyOf(name), sx+1.5, sy+1.0, s.Player.Z, 0); err == nil {
				keepAlive(fid)
				friend = fid
				time.Sleep(time.Second)
				sendCmd("ACT", "tail", fid, id, "")
			}
		}
		if friend == "" {
			kind = rand.Intn(2)
		}
	}
	if kind == 3 {
		sendCmd("ACT", "approach", id, partner.ID, "")
	} else {
		sendCmd("ACT", "goto", id, noID, fmt.Sprintf("%.1f,%.1f,%.1f", px, py, s.Player.Z))
	}
	// wait until they're there (or 25 s)
	for t0 := time.Now(); time.Since(t0) < 25*time.Second; time.Sleep(time.Second) {
		w := currentWorld()
		if w == nil {
			continue
		}
		p, ok := w.ped(id)
		if !ok || p.Dead {
			return
		}
		tx, ty := px, py
		if kind == 3 {
			if q, ok := w.ped(partner.ID); ok {
				tx, ty = q.X, q.Y
			}
		}
		if math.Hypot(p.X-tx, p.Y-ty) < 4 {
			break
		}
	}
	switch kind {
	case 0:
		inDirNote(n.Name + " is around, talking to themselves")
		trig := "(You're out for " + why + ". Nobody's with you. Mutter something to yourself about what's on your mind right now: something going on in your own life.)"
		requestSpeak(P4Continuation, "ambient-self", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "self", trig, 1, t) })
	case 1:
		who := []string{"their partner", "their mom", "a friend", "their boss", "someone who owes them money", "their sister", "their landlord", "a coworker", "their ex"}[rand.Intn(9)]
		inDirNote(n.Name + " is around, on a call with " + who)
		trig := fmt.Sprintf("(You're out for %s. Your phone rings: it's %s, about a problem in your life. Say your side of the call.)", why, who)
		requestSpeak(P4Continuation, "ambient-phone", trig, 0, func(t *SpeechTurn) {
			npcRespondT(id, "phone", trig, 1, t)
			if rand.Intn(2) == 0 {
				time.Sleep(5 * time.Second)
				npcRespondT(id, "phone", "(Still on the same call. They said something back; answer, then maybe wrap it up.)", 1, nil)
			}
		})
	case 2:
		inDirNote(n.Name + " is around with a friend")
		triggerGameMasterTopic(n.Name+" is out with a friend for "+why+"; the two of them talk about something from their own lives (not about anyone around them)", id, friend)
		go func() { // the friend goes on their way after a while
			time.Sleep(3 * time.Minute)
			sendCmd("ACT", "wander", friend, noID, "")
			sendCmd("ACT", "release", friend, noID, "")
		}()
	case 3:
		inDirNote(n.Name + " runs into " + npcName(partner.ID))
		triggerGameMasterTopic(fmt.Sprintf("%s runs into %s in their usual part of town; they talk about something from their own life", n.Name, npcName(partner.ID)), id, partner.ID)
	}
	time.Sleep(50 * time.Second)
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(id); ok && !p.Follower && !p.Guard && !hasPackage(id, TalkPackage) {
			sendCmd("ACT", "wander", id, noID, "")
		}
	}
}
