package main

import (
	"math"
	"strings"
	"sync"
	"time"
)

// Phase 3 (1.16): the new senses as decorators (prompts, action rules, triggers) and as events triggers fire on.

func init() {
	m := time.Minute
	schema("weapon_drawn", "Weapon drawn", "Someone nearby took out a weapon.", true, 5*m, "{{ text }}", sf("weapon", "string", "the weapon"))
	schema("weapon_holstered", "Weapon put away", "Someone nearby put their weapon away.", true, 3*m, "{{ text }}")
	schema("entered_vehicle", "Got in a vehicle", "Someone nearby got into a vehicle (seat: driver or passenger; player_vehicle: the player's car).", true, 2*m, "{{ text }}", sf("seat", "string", "driver or passenger"), sf("driver", "bool", ""), sf("player_vehicle", "bool", ""))
	schema("player_entered_vehicle", "Player got in a vehicle", "The player got into a vehicle (seat: driver or passenger).", true, 2*m, "{{ text }}", sf("seat", "string", "driver or passenger"))
	schema("player_left_vehicle", "Player got out of a vehicle", "The player got out of a vehicle (seat: driver or passenger).", true, 2*m, "{{ text }}", sf("seat", "string", "driver or passenger"))
	schema("left_vehicle", "Got out of a vehicle", "Someone nearby got out of a vehicle (seat: driver or passenger; player_vehicle: it was the player's).", true, 2*m, "{{ text }}", sf("seat", "string", "driver or passenger"), sf("driver", "bool", ""), sf("player_vehicle", "bool", ""))
	schema("started_running", "Started running", "Someone nearby broke into a run.", true, 2*m, "{{ text }}")
	schema("fell", "Fell", "Someone nearby fell.", true, 3*m, "{{ text }}")
	schema("went_swimming", "In the water", "Someone nearby went into the water.", true, 3*m, "{{ text }}")
	schema("siren_passing", "Siren", "A vehicle with its siren on is near.", true, 3*m, "{{ text }}")
	schema("walked_inside", "Went inside", "The player went into a building.", true, 3*m, "{{ text }}", sf("place", "string", "where"))
	schema("walked_outside", "Went outside", "The player came out of a building.", true, 3*m, "{{ text }}")
	schema("ran_red_light", "Ran a red light", "The player drove through while traffic waited at the lights.", true, 4*m, "{{ text }}")

	exampleTriggers = append(exampleTriggers,
		Trigger{Name: "vicenet_armed_nearby_nervous", Description: "People near someone who pulls a weapon get nervous and say so.",
			RawCriteria: map[string]any{"eventType": "weapon_drawn"},
			Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ event.text }}, right near you.*", TargetScope: "nearby", NearbyRadius: 15},
			Audience:    "nearby_npcs", Enabled: true, Probability: pf(0.35), CooldownSeconds: 120, Priority: 2},
		Trigger{Name: "vicenet_aimed_at_reacts", Description: "Someone the player points a gun at reacts before the player says anything.",
			RawCriteria: map[string]any{"eventType": "weapon_threat"},
			Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ player.name }} is pointing a gun at you.*", TargetScope: "target"},
			Audience:    "target", Enabled: true, Probability: pf(0.8), CooldownSeconds: 30, Priority: 3},
		Trigger{Name: "vicenet_passenger_red_light", Description: "A passenger comments when the player runs a red light.",
			RawCriteria: map[string]any{"eventType": "ran_red_light"},
			Response:    TriggerResponse{Type: "npc_dialogue", Content: "*{{ player.name }} just blew through a red light with you in the car.*", TargetScope: "followers"},
			Audience:    "followers", Enabled: true, Probability: pf(0.6), CooldownSeconds: 120, Priority: 2},
		Trigger{Name: "vicenet_siren_comment", Description: "People near a passing siren sometimes remark on it.",
			RawCriteria: map[string]any{"eventType": "siren_passing"},
			Response:    TriggerResponse{Type: "npc_thought", Content: "{{ event.text }}.", TargetScope: "nearby", NearbyRadius: 30},
			Audience:    "nearby_npcs", Enabled: true, Probability: pf(0.3), CooldownSeconds: 180, Priority: 1},
	)

	str := func(name, desc string, f func(id string, s *Snapshot) string) {
		deco("Senses", name, "actor", "string", desc, "", func(a []any) (any, error) {
			s := currentWorld()
			if s == nil {
				return "", nil
			}
			return f(actorID(argOr(a, 0)), s), nil
		})
	}
	pedOf := func(id string, s *Snapshot) (Ped, bool) {
		if id == "player" {
			return Ped{}, false
		}
		p, _, ok := resolveActor(id)
		return p, ok
	}
	str("movement_state", "How they're moving: walking, running, sprinting, standing still, swimming, climbing, falling, in a vehicle.", func(id string, s *Snapshot) string {
		mv := s.Player.Mv
		veh := s.Player.Veh
		if p, ok := pedOf(id, s); ok {
			mv, veh = p.Mv, p.Veh
		}
		if veh && mv != "boat" {
			return "in a vehicle"
		}
		return firstNonEmpty(moveText(mv), "unknown")
	})
	str("footing", "Where they stand: in the road, on the sidewalk, away from the road, in the water, inside.", func(id string, s *Snapshot) string {
		f, wat, in := s.Player.Foot, false, s.Player.Interior != 0
		if p, ok := pedOf(id, s); ok {
			f, wat, in = p.Foot, p.Wat, p.Int != nil && *p.Int > 0
		}
		switch {
		case wat:
			return "in the water"
		case in:
			return "inside"
		}
		return firstNonEmpty(footText(f), "unknown")
	})
	str("interior_name", "The shop or venue they're inside, or empty.", func(id string, s *Snapshot) string {
		x, y, in := s.Player.X, s.Player.Y, s.Player.Interior != 0
		if p, ok := pedOf(id, s); ok {
			x, y, in = p.X, p.Y, p.Int != nil && *p.Int > 0
		}
		if !in {
			return ""
		}
		if sp := spotsNear(x, y, 40, 1, nil); len(sp) > 0 {
			return sp[0].Name
		}
		return "a building"
	})
	str("weapon_in_hand", "The weapon they hold, or empty.", func(id string, s *Snapshot) string {
		if id == "player" {
			return weaponText(s.Player.Wpn)
		}
		if p, ok := pedOf(id, s); ok {
			if w := weaponText(p.Wpn); w != "" {
				return w
			}
			if p.Armed {
				return "a weapon"
			}
		}
		return ""
	})
	str("vehicle_class", "What kind of vehicle they're in (from the game's vehicle data), or empty.", func(id string, s *Snapshot) string {
		mk := s.Player.Vmk
		if p, ok := pedOf(id, s); ok {
			mk = p.Vmk
		}
		loadRuntimeData()
		if v, ok := rtVehicles[normKey(mk)]; ok {
			return strings.ToLower(v.Class)
		}
		return ""
	})
	str("companions_of", "The people they're out with (names or looks), comma separated.", func(id string, s *Snapshot) string {
		var out []string
		for _, c := range companionsOf(s, id) {
			out = append(out, otherFor(id, c))
		}
		return strings.Join(out, ", ")
	})
	deco("Senses", "is_armed", "actor", "bool", "Holding a weapon right now.", "", func(a []any) (any, error) {
		s := currentWorld()
		id := actorID(argOr(a, 0))
		if s == nil {
			return false, nil
		}
		if id == "player" {
			return s.Player.Armed, nil
		}
		p, ok := pedOf(id, s)
		return ok && p.Armed, nil
	})
	deco("Senses", "player_aiming_at", "actor", "bool", "The player is aiming at them.", "", func(a []any) (any, error) {
		s := currentWorld()
		if s == nil {
			return false, nil
		}
		p, ok := pedOf(actorID(argOr(a, 0)), s)
		return ok && s.Player.Aim == p.ID, nil
	})
	deco("Senses", "vehicle_passengers", "actor", "number", "How many people are in the vehicle they're in (0 = not in one).", "", func(a []any) (any, error) {
		s := currentWorld()
		if s == nil {
			return int64(0), nil
		}
		id := actorID(argOr(a, 0))
		if id == "player" {
			if s.Player.VInfo != nil {
				return int64(s.Player.VInfo.Pax), nil
			}
			return int64(0), nil
		}
		p, ok := pedOf(id, s)
		if !ok || !p.Veh {
			return int64(0), nil
		}
		n := int64(0)
		for _, q := range s.Peds {
			if q.Veh && q.Vmk == p.Vmk && math.Hypot(q.X-p.X, q.Y-p.Y) < 4 {
				n++
			}
		}
		return n, nil
	})
	deco("Senses", "is_with", "actor, other", "bool", "The two are out together (a couple, friends, family; or riding together).", "", func(a []any) (any, error) {
		x, y := actorID(argOr(a, 0)), actorID(argOr(a, 1))
		px, _, ok1 := resolveActor(x)
		py, _, ok2 := resolveActor(y)
		return ok1 && ok2 && isTogether(px.ID, py.ID), nil
	})
	deco("Senses", "siren_near", "radius", "bool", "A vehicle with its siren on is within this many metres of the player.", "", func(a []any) (any, error) {
		s := currentWorld()
		r := jFloat(argOr(a, 0))
		if r <= 0 {
			r = 50
		}
		if s == nil {
			return false, nil
		}
		for _, v := range s.Vehs {
			if v.Siren && math.Hypot(v.X-s.Player.X, v.Y-s.Player.Y) <= r {
				return true, nil
			}
		}
		return false, nil
	})
	deco("Senses", "player_looking_at", "", "string", "What the player's camera points at, in words, or empty.", "", func(a []any) (any, error) {
		if s := currentWorld(); s != nil {
			return lookText(s), nil
		}
		return "", nil
	})
	deco("Senses", "radio_station", "", "string", "The radio station on in the player's vehicle, or empty.", "", func(a []any) (any, error) {
		if s := currentWorld(); s != nil && s.Player.Veh {
			return radioName(s.Player.Radio), nil
		}
		return "", nil
	})
}

var senseMu sync.Mutex

// detectSenseEvents: changes of state between two snapshots, as events.
func detectSenseEvents(prev, cur *Snapshot) {
	senseMu.Lock()
	defer senseMu.Unlock()
	old := map[string]Ped{}
	for _, p := range prev.Peds {
		old[p.ID] = p
	}
	pl, pp := cur.Player, prev.Player
	for _, p := range cur.Peds {
		o, seen := old[p.ID]
		if !seen || !p.Human || p.Dead || s2d(cur, p) > 40 {
			continue
		}
		who := pedLabel(p)
		switch {
		case p.Armed && !o.Armed && !p.Follower:
			w := firstNonEmpty(weaponText(p.Wpn), "a weapon")
			addEventData(cur, "weapon_drawn", "wd-"+p.ID, time.Minute, 3, who+" pulled out "+w, p.X, p.Y, p.Z, []string{p.ID}, false, map[string]any{"weapon": w})
		case !p.Armed && o.Armed:
			addEvent(cur, "weapon_holstered", "wh-"+p.ID, time.Minute, 1, who+" put their weapon away", p.X, p.Y, p.Z, []string{p.ID}, false)
		}
		// (1.21) the game's own AI started reacting to a threat (IS_PED_RESPONDING_TO_THREAT, opt-in): a native
		// event the people around react to as well
		if p.Thr != nil && *p.Thr && (o.Thr == nil || !*o.Thr) && !p.Follower && !p.Guard {
			addEvent(cur, "threat_response", "thr-"+p.ID, 45*time.Second, 3, who+" is reacting to a threat (the game's own reaction)", p.X, p.Y, p.Z, []string{p.ID}, false)
		}
		if s2d(cur, p) < 25 {
			switch {
			case p.Veh && !o.Veh:
				// (2.0.10) which car, and whether they just took it from someone who got out of it
				seat, whose := seatOf(p.Drv), map[bool]string{true: " (" + playerName() + "'s car)", false: ""}[p.Inpv]
				car := carDesc(p.Vmk)
				extra := ""
				if p.Drv && !p.Inpv {
					if from := csEnteredDriver(p.ID, p.Vmk, p.X, p.Y); from != "" {
						extra = ", right after " + whoName(from) + " got out of it: it doesn't look like theirs"
					}
				}
				addEventData(cur, "entered_vehicle", "ev-"+p.ID, 30*time.Second, 1, who+" got into "+car+" as the "+seat+whose+extra, p.X, p.Y, p.Z, []string{p.ID}, false,
					map[string]any{"seat": seat, "driver": p.Drv, "player_vehicle": p.Inpv, "vehicle": car, "taken": extra != ""})
			case !p.Veh && o.Veh:
				seat, whose := seatOf(o.Drv), map[bool]string{true: " (" + playerName() + "'s car)", false: ""}[o.Inpv]
				car := carDesc(o.Vmk)
				owner := false
				extra := ""
				if o.Inpv && !p.Follower && !p.Guard {
					go afterLeftPlayersCar(p.ID) // (2.0.10) not left standing frozen where they got out
				}
				if o.Drv && !o.Inpv {
					csNoteExit(p.ID, o.Vmk, p.X, p.Y, false)
					if owner = csLeftDriver(p.ID); owner {
						extra = "; nothing suggests it was stolen, so it's probably their car"
					}
				}
				addEventData(cur, "left_vehicle", "lv-"+p.ID, 30*time.Second, 1, who+" got out of "+car+" (they were the "+seat+")"+whose+extra, p.X, p.Y, p.Z, []string{p.ID}, false,
					map[string]any{"seat": seat, "driver": o.Drv, "player_vehicle": o.Inpv, "vehicle": car, "owner_assumed": owner})
			}
			if (p.Mv == "run" || p.Mv == "sprint") && (o.Mv == "walk" || o.Mv == "still") && !p.Flee && !p.Follower {
				addEvent(cur, "started_running", "run-"+p.ID, time.Minute, 1, who+" started running", p.X, p.Y, p.Z, []string{p.ID}, false)
			}
			if p.Mv == "fall" && o.Mv != "fall" {
				addEvent(cur, "fell", "fall-"+p.ID, time.Minute, 2, who+" fell", p.X, p.Y, p.Z, []string{p.ID}, false)
			}
			if (p.Mv == "swim" || p.Wat) && !(o.Mv == "swim" || o.Wat) {
				addEvent(cur, "went_swimming", "swim-"+p.ID, 2*time.Minute, 1, who+" went into the water", p.X, p.Y, p.Z, []string{p.ID}, false)
			}
		}
	}
	// sirens
	for _, v := range cur.Vehs {
		if v.Siren && math.Hypot(v.X-pl.X, v.Y-pl.Y) < 40 {
			addEvent(cur, "siren_passing", "siren", time.Minute, 2, "A siren wails past", v.X, v.Y, v.Z, nil, false)
			break
		}
	}
	// the player going in and out of buildings
	if pl.Interior != pp.Interior && !pl.Veh {
		if pl.Interior != 0 && pp.Interior == 0 {
			place := "a building"
			if sp := spotsNear(pl.X, pl.Y, 40, 1, nil); len(sp) > 0 {
				place = sp[0].Name
			}
			addEventData(cur, "walked_inside", "in", 20*time.Second, 1, playerName()+" walked into "+place, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"place": place})
		} else if pl.Interior == 0 && pp.Interior != 0 {
			addEvent(cur, "walked_outside", "out", 20*time.Second, 1, playerName()+" walked back outside", pl.X, pl.Y, pl.Z, []string{"player"}, false)
		}
	}
	// a red light: traffic close by waits at the lights while the player drives through fast
	if pl.Veh && pl.Speed > 12 {
		for _, v := range cur.Vehs {
			if v.Lights && !v.Mine && math.Hypot(v.X-pl.X, v.Y-pl.Y) < 15 {
				addEvent(cur, "ran_red_light", "redlight", 2*time.Minute, 2, playerName()+" ran a red light", pl.X, pl.Y, pl.Z, []string{"player"}, false)
				break
			}
		}
	}
}

func seatOf(driver bool) string {
	if driver {
		return "driver"
	}
	return "passenger"
}
