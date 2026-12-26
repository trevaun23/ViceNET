package main

// (2.2.5) Quest objectives: each type has a handler that checks its params when the quest is made, and is ticked
// against the game's snapshot while it's the current step. A handler reports a result; only the quest manager
// moves the quest on. Phase 1 ships the steps that need nothing but the snapshot (where you are, who's near you,
// game time). The rest are listed with the phase that brings them, and a quest that uses one is refused.

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

type objResult struct {
	Done, Failed bool
	Reason       string
	Progress     string
}

type objParam struct {
	Name, Type, Desc string
	Required         bool
}

type objHandler struct {
	Name     string
	Desc     string
	Params   []objParam
	Phase    int  // the phase that brings it (1 = now)
	Hangout  bool // (2.2.41) a hangout step: offered only for hangouts
	Validate func(q *Quest, o *QuestObjective) error
	Start    func(q *Quest, o *QuestObjective, s *Snapshot)
	Tick     func(q *Quest, o *QuestObjective, s *Snapshot, gameMin int64) objResult
}

func (h *objHandler) supported() bool { return h.Phase <= 5 && h.Tick != nil } // (2.2.10) phases 1-5

var objHandlers = map[string]*objHandler{}

func regObj(h *objHandler) { objHandlers[h.Name] = h }

func pStr(o *QuestObjective, k string) string {
	if o.Params == nil {
		return ""
	}
	if v, ok := o.Params[k]; ok {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func pNum(o *QuestObjective, k string, def float64) float64 {
	if o.Params == nil {
		return def
	}
	switch v := o.Params[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return def
}

func questLoc(q *Quest, o *QuestObjective) (*QuestLocation, error) {
	k := pStr(o, "locationKey")
	if k == "" {
		return nil, errors.New("locationKey is needed")
	}
	l := q.Locations[k]
	if l == nil {
		return nil, fmt.Errorf("no location %q in the quest", k)
	}
	if !l.Resolved {
		return nil, fmt.Errorf("location %q isn't a real place ViceNet can find", k)
	}
	return l, nil
}

// questActor: a participant by ViceNet ID; must be someone ViceNet keeps (persistent), alive.
func questActor(id string) (NPC, error) {
	if id == "" {
		return NPC{}, errors.New("actorId is needed")
	}
	n, ok := apiPerson(id)
	if !ok || n.VNID == "" {
		return NPC{}, fmt.Errorf("%s isn't a person ViceNet keeps", id)
	}
	if n.Deceased {
		return NPC{}, fmt.Errorf("%s is dead", n.Name)
	}
	return n, nil
}

func init() {
	regObj(&objHandler{Name: "GoToLocation", Phase: 1, Desc: "Get to a place (within its radius).",
		Params:   []objParam{{"locationKey", "string", "a key of the quest's locations", true}, {"radius", "number", "metres (default 25)", false}},
		Validate: func(q *Quest, o *QuestObjective) error { _, err := questLoc(q, o); return err },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)
			r := placeR(o, 25)
			if d <= r {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("%s: %s away", l.Label, distWords(d))}
		}})
	regObj(&objHandler{Name: "VisitLocation", Phase: 1, Desc: "Go to a place (an establishment's area, 40 m unless set).",
		Params:   []objParam{{"locationKey", "string", "a key of the quest's locations", true}, {"radius", "number", "metres (default 40)", false}},
		Validate: func(q *Quest, o *QuestObjective) error { _, err := questLoc(q, o); return err },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)
			if d <= placeR(o, 40) {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("%s: %s away", l.Label, distWords(d))}
		}})
	regObj(&objHandler{Name: "MeetNPC", Phase: 1, Desc: "Meet someone in person: they're there, alive, and you get within the radius of them.",
		Params:   []objParam{{"actorId", "string", "their ViceNet ID", true}, {"radius", "number", "metres (default 6)", false}},
		Validate: func(q *Quest, o *QuestObjective) error { _, err := questActor(pStr(o, "actorId")); return err },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			n, ok := apiPerson(pStr(o, "actorId"))
			if !ok {
				return objResult{Progress: "they aren't around"}
			}
			if n.Deceased {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			p, ok := s.ped(n.ID)
			if !ok || n.ID == "" {
				if l := q.Locations[pStr(o, "locationKey")]; l != nil && l.Resolved { // (2.2.7) where to meet them
					return objResult{Progress: fmt.Sprintf("meet %s at %s (%s away)", n.Name, l.Label, distWords(math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)))}
				}
				return objResult{Progress: n.Name + " isn't near you yet"}
			}
			if p.Dead {
				return objResult{Failed: true, Reason: n.Name + " died"}
			}
			d := math.Hypot(s.Player.X-p.X, s.Player.Y-p.Y)
			if q.Hangout != nil && (d <= 15 || (n.Following && d <= 60)) { // (2.2.46) on an outing: with you already
				return objResult{Done: true}
			}
			if d <= pNum(o, "radius", 6) {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("%s: %s away", n.Name, distWords(d))}
		}})
	regObj(&objHandler{Name: "WaitForDuration", Phase: 1, Desc: "Let game time pass.",
		Params: []objParam{{"minutes", "number", "game minutes", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if m := pNum(o, "minutes", 0); m <= 0 || m > 7*24*60 {
				return errors.New("minutes must be between 1 and a week of game time")
			}
			return nil
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			left := int64(pNum(o, "minutes", 0)) - (gm - o.StartedGame)
			if left <= 0 {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("%d game minutes to go", left)}
		}})
	regObj(&objHandler{Name: "RemainInArea", Phase: 1, Desc: "Stay at a place for a while (leaving starts the count again).",
		Params: []objParam{{"locationKey", "string", "a key of the quest's locations", true}, {"radius", "number", "metres (default 30)", false}, {"minutes", "number", "game minutes", true}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questLoc(q, o); err != nil {
				return err
			}
			if m := pNum(o, "minutes", 0); m <= 0 || m > 24*60 {
				return errors.New("minutes must be between 1 and a day of game time")
			}
			return nil
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)
			if d > placeR(o, 30) {
				o.InSince = 0
				return objResult{Progress: fmt.Sprintf("get to %s (%s away)", l.Label, distWords(d))}
			}
			if o.InSince == 0 {
				o.InSince = gm
			}
			left := int64(pNum(o, "minutes", 0)) - (gm - o.InSince)
			if left <= 0 {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("stay at %s: %d game minutes to go", l.Label, left)}
		}})
	// later phases (listed so mods can see what's coming; a quest that uses one is refused for now)
	for _, p := range []struct {
		n     string
		phase int
		d     string
	}{
		{"FollowNPC", 6, "Follow someone without losing them."},
		{"FollowVehicle", 6, "Tail a car."},
		{"TakePhoto", 6, "Take a picture."},
		{"RaceToLocation", 6, "Race somewhere."},
		{"ReachCheckpoint", 6, "Hit a checkpoint."},
		{"CompleteRace", 6, "Finish a race."},
		{"CompleteDrivingChallenge", 6, "Pull off a driving challenge."},
	} {
		regObj(&objHandler{Name: p.n, Phase: p.phase, Desc: p.d})
	}
}

func distWords(m float64) string {
	if m >= 1000 {
		return fmt.Sprintf("%.1f mi", m/1609.34)
	}
	return fmt.Sprintf("%.0f ft", m*3.281)
}
