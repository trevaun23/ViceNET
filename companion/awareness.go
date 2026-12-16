package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// Awareness (1.23): what people can see happening around them, beyond who is standing where.
//   - cars that pull up, park or drive off nearby, and who gets out of (or into) them;
//   - animals with people (a dog on a leash: the owner knows they're walking their dog);
//   - what everyone close is doing (their emote / the game's scenario, holding, sitting, on the phone);
//   - indoors / in a car: the weather outside is known but doesn't touch them.
// Each snapshot is compared with the last; the changes go into a short log of happenings with a place and a time,
// and every NPC's prompt gets the ones within sight of them from the last two minutes.

type happening struct {
	at   time.Time
	x, y float64
	text string
	who  string // ped id involved (to leave out lines about the reader themself)
}

var (
	awMu      sync.Mutex
	awPrev    *Snapshot
	awLog     []happening
	awVehSeen = map[string]time.Time{}
)

func awAdd(x, y float64, who, text string) {
	awLog = append(awLog, happening{at: time.Now(), x: x, y: y, text: text, who: who})
	if len(awLog) > 80 {
		awLog = awLog[len(awLog)-80:]
	}
}

var (
	awNamesAt time.Time
	awNumbers = map[string]bool{}
)

// awOnSnapshot: called for every world snapshot.
func awOnSnapshot(s *Snapshot) {
	if s == nil {
		return
	}
	// (1.23) followers' names for their map blips
	if time.Since(awNamesAt) > 10*time.Second {
		awNamesAt = time.Now()
		for _, p := range s.Peds {
			if p.Follower || p.Guard {
				sendCmd("COMPNAME", p.ID, npcName(p.ID))
			}
			// (1.23) people out together have each other's numbers
			if p.Human && !p.Dead {
				for _, q := range companionsOf(s, p.ID) {
					k := p.ID + "|" + q.ID
					if p.ID < q.ID && !awNumbers[k] {
						awNumbers[k] = true
						go learnNumbers(p.ID, q.ID)
					}
				}
			}
		}
	}
	awMu.Lock()
	defer awMu.Unlock()
	prev := awPrev
	awPrev = s
	if prev == nil {
		for _, v := range s.Vehs {
			awVehSeen[v.ID] = time.Now()
		}
		return
	}
	pp := map[string]Ped{}
	for _, p := range prev.Peds {
		pp[p.ID] = p
	}
	vehName := func(mk string) string {
		if v := vehicleInfo(mk); v != "" {
			return "a " + v
		}
		return "a car"
	}
	for _, p := range s.Peds {
		if !p.Human || p.Dead {
			continue
		}
		o, ok := pp[p.ID]
		if !ok {
			continue
		}
		if s.distToPlayer(p) > 70 {
			continue
		}
		name := npcName(p.ID)
		switch {
		case o.Veh && !p.Veh:
			awAdd(p.X, p.Y, p.ID, fmt.Sprintf("%s got out of %s", name, vehName(o.Vmk)))
		case !o.Veh && p.Veh:
			awAdd(p.X, p.Y, p.ID, fmt.Sprintf("%s got into %s", name, vehName(p.Vmk)))
		}
		if o.Scnt != p.Scnt && p.Scnt != 0 {
			if sc := scenarioName(p.Scnt); sc != "" {
				awAdd(p.X, p.Y, p.ID, fmt.Sprintf("%s started %s", name, strings.ToLower(sc)))
			}
		}
	}
	pv := map[string]VehInfo{}
	for _, v := range prev.Vehs {
		pv[v.ID] = v
	}
	for _, v := range s.Vehs {
		d := math.Hypot(v.X-s.Player.X, v.Y-s.Player.Y)
		o, was := pv[v.ID]
		if v.Mine {
			continue
		}
		switch {
		case !was && d < 45 && v.Speed > 1:
			if t, ok := awVehSeen[v.ID]; !ok || time.Since(t) > 2*time.Minute {
				awAdd(v.X, v.Y, "", fmt.Sprintf("%s drove up", vehName(v.MK)))
			}
		case was && o.Speed > 2 && v.Speed < 0.3 && d < 40:
			awAdd(v.X, v.Y, "", fmt.Sprintf("%s pulled up and stopped", vehName(v.MK)))
		case was && o.Speed < 0.3 && v.Speed > 3 && d < 40:
			awAdd(v.X, v.Y, "", fmt.Sprintf("%s pulled away", vehName(v.MK)))
		}
		if v.Siren && !(was && o.Siren) && d < 80 {
			awAdd(v.X, v.Y, "", fmt.Sprintf("%s came by with its siren on", vehName(v.MK)))
		}
		awVehSeen[v.ID] = time.Now()
	}
	for id, t := range awVehSeen {
		if time.Since(t) > 10*time.Minute {
			delete(awVehSeen, id)
		}
	}
}

// happeningsFor: what someone (a ped id) saw happen near them lately, oldest first.
func happeningsFor(id string, within time.Duration) []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	x, y := s.Player.X, s.Player.Y
	if p, ok := s.ped(id); ok {
		x, y = p.X, p.Y
	}
	awMu.Lock()
	defer awMu.Unlock()
	var out []string
	for _, h := range awLog {
		if time.Since(h.at) > within || h.who == id || math.Hypot(h.x-x, h.y-y) > 45 {
			continue
		}
		out = append(out, fmt.Sprintf("%s (%s ago)", h.text, humanAgo(h.at)))
	}
	if len(out) > 10 {
		out = out[len(out)-10:]
	}
	return out
}

// animalWith: an animal right next to this person (a dog on a leash), as text; "" none.
func animalWith(s *Snapshot, p Ped) string {
	if s == nil || !p.Human {
		return ""
	}
	for _, a := range s.Peds {
		if a.Human || a.Dead || a.ID == p.ID {
			continue
		}
		if math.Hypot(a.X-p.X, a.Y-p.Y) > 2.6 {
			continue
		}
		kind := "a dog"
		m := strings.ToLower(modelNameFor(a.MK))
		switch {
		case strings.Contains(m, "cat"):
			kind = "a cat"
		case strings.Contains(m, "snake") || strings.Contains(m, "python"):
			kind = "a snake"
		case strings.Contains(m, "iguana"):
			kind = "an iguana"
		case m != "" && !strings.Contains(m, "dog") && !strings.Contains(m, "k9") && !strings.Contains(m, "_c_"):
			kind = "an animal"
		}
		if p.Mv == "walk" || p.Mv == "run" {
			return "walking " + kind + " on a leash"
		}
		return "with " + kind + " (yours, on a leash)"
	}
	return ""
}

// weatherShelter: for someone indoors or in a car: they know the weather outside but it doesn't touch them.
func weatherShelter(p Ped) string {
	switch {
	case p.Veh || p.Inpv:
		return "You're inside a vehicle: the heat, sun or rain outside doesn't reach you right now (you can still see what it's like outside). Don't complain about being hot or wet."
	case p.Int != nil && *p.Int > 0:
		return "You're indoors: the heat, sun or rain outside doesn't touch you here (you know what it's like out there). Don't complain about being hot or wet."
	}
	return ""
}

// isAnimalModel: a model name the game uses for animals (a_c_*, cr*_*).
func isAnimalModel(m string) bool {
	m = strings.ToLower(m)
	return strings.HasPrefix(m, "a_c_") || (len(m) > 4 && m[0] == 'c' && m[1] == 'r' && m[3] == '_' && strings.Contains("abcfmrd", string(m[2])))
}
