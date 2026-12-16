package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Senses (1.16, plan phases 1-2): what people are doing, driving and carrying, where they stand, and what the
// player looks at, as words for prompts. The game reads come from ViceNet.asi's snapshot.

var (
	rtExtraOnce sync.Once
	rtRadio     = map[uint32]string{}
	rtThings    []rtSpot // positioned things you can look at (drive-thru speakers, pool tables, chargers...)
	learnMu     sync.Mutex
	learnedObj  map[string]string // model key -> name (from the vision role)
)

func loadRuntimeExtras() {
	rtExtraOnce.Do(func() {
		dir := runtimeDataDir()
		if dir == "" {
			return
		}
		hex := func(s string) (uint32, bool) {
			v, err := strconv.ParseUint(strings.TrimSpace(s), 16, 32)
			return uint32(v), err == nil
		}
		readTSV(filepath.Join(dir, "radio.tsv"), func(c []string) {
			if len(c) >= 2 {
				if h, ok := hex(c[0]); ok {
					rtRadio[h] = c[1]
				}
			}
		})
		readTSV(filepath.Join(dir, "label_tables", "radio_stations.tsv"), func(c []string) {
			if len(c) >= 4 {
				if h, ok := hex(c[2]); ok {
					rtRadio[h] = c[3]
				}
			}
		})
		for file, kind := range map[string]string{"interactables": "", "pool_tables": "pool table", "pickups": "pickup", "ev_chargers": "EV charger"} {
			readTSV(filepath.Join(dir, "locations", file+".tsv"), func(c []string) {
				if len(c) < 4 {
					return
				}
				x, e1 := strconv.ParseFloat(c[1], 64)
				y, e2 := strconv.ParseFloat(c[2], 64)
				z, _ := strconv.ParseFloat(c[3], 64)
				if e1 != nil || e2 != nil {
					return
				}
				n := enName(c[0])
				if kind != "" && !strings.Contains(strings.ToLower(n), strings.ToLower(kind)) {
					n = kind
				}
				rtThings = append(rtThings, rtSpot{Name: n, Kind: kind, X: x, Y: y, Z: z})
			})
		}
	})
}

func radioName(h int64) string {
	if h == 0 {
		return ""
	}
	loadRuntimeExtras()
	return rtRadio[uint32(h)]
}

func learnedFile() string { return filepath.Join(baseDir, "gamedata", "learned_objects.json") }

func learnedName(mk string) string {
	learnMu.Lock()
	defer learnMu.Unlock()
	if learnedObj == nil {
		learnedObj = map[string]string{}
		if b, err := os.ReadFile(learnedFile()); err == nil {
			_ = json.Unmarshal(b, &learnedObj)
		}
	}
	return learnedObj[strings.ToUpper(mk)]
}

// learnObject: the vision role named what the player was looking at.
func learnObject(mk, name string) {
	name = strings.TrimSpace(strings.Trim(name, `."'`))
	if mk == "" || name == "" || len(name) > 60 || strings.EqualFold(name, "unknown") {
		return
	}
	learnedName(mk) // loads
	learnMu.Lock()
	learnedObj[strings.ToUpper(mk)] = name
	b, _ := json.MarshalIndent(learnedObj, "", " ")
	learnMu.Unlock()
	_ = os.MkdirAll(filepath.Dir(learnedFile()), 0o755)
	_ = os.WriteFile(learnedFile(), b, 0o644)
}

func moveText(mv string) string {
	return map[string]string{"walk": "walking", "run": "running", "sprint": "sprinting", "still": "standing still",
		"swim": "swimming", "underwater": "swimming under water", "climb": "climbing", "ladder": "climbing a ladder",
		"fall": "falling", "jump": "jumping", "getin": "getting into a vehicle", "jumpout": "jumping out of a vehicle",
		"boat": "on a boat"}[mv]
}

func footText(f string) string {
	return map[string]string{"road": "in the road", "sidewalk": "on the sidewalk", "offroad": "away from the road"}[f]
}

// weaponText: "a pistol" from a weapon hash ("a weapon" when the name isn't known).
func weaponText(h int64) string {
	if h == 0 {
		return ""
	}
	if n := weaponName(uint32(h)); n != "" {
		return n
	}
	return "a weapon"
}

// vehStateText: what a vehicle's state looks like from outside.
func vehStateText(v VehInfo) string {
	var p []string
	if v.Siren {
		p = append(p, "siren on")
	}
	if v.Park {
		p = append(p, "parked")
	} else if v.Lights {
		p = append(p, "waiting at the lights")
	}
	if v.Eng != nil && !*v.Eng && v.Speed < 0.5 {
		p = append(p, "engine off")
	}
	if v.Pax > 1 {
		p = append(p, fmt.Sprintf("%d people inside", v.Pax))
	}
	if v.HP != nil {
		h := *v.HP
		if h > 1.5 {
			h /= 100
		}
		if h < 0.4 {
			p = append(p, "badly damaged")
		} else if h < 0.75 {
			p = append(p, "dented")
		}
	}
	if v.Lock != nil && *v.Lock >= 2 && v.Driver == "" {
		p = append(p, "locked")
	}
	return strings.Join(p, ", ")
}

// lookText: what the player is looking at, in words ("" = nothing in particular).
func lookText(s *Snapshot) string {
	l := s.Player.Look
	if l == nil || l.D > 30 {
		return ""
	}
	switch l.T {
	case 1:
		if p, ok := s.ped(l.ID); ok {
			return fmt.Sprintf("%s, %.0f m away", lookOf(p), l.D)
		}
	case 2:
		if v := vehicleInfo(l.MK); v != "" {
			return fmt.Sprintf("a %s, %.0f m away", v, l.D)
		}
		return fmt.Sprintf("a vehicle, %.0f m away", l.D)
	case 3:
		if n := thingAt(l.X, l.Y, l.Z, 3); n != "" {
			return fmt.Sprintf("%s, %.0f m away", n, l.D)
		}
		if n := learnedName(l.MK); n != "" {
			return fmt.Sprintf("a %s, %.0f m away", n, l.D)
		}
		return fmt.Sprintf("an object, %.0f m away", l.D)
	}
	return ""
}

// thingAt: a positioned thing from the runtime data within r metres.
func thingAt(x, y, z, r float64) string {
	loadRuntimeExtras()
	best, bd := "", r
	for _, t := range rtThings {
		if d := math.Hypot(t.X-x, t.Y-y); d < bd && math.Abs(t.Z-z) < 4 {
			best, bd = t.Name, d
		}
	}
	return best
}

// unknownLook: the model key of an unnamed object the player looks at closely (for the vision role to name).
func unknownLook(s *Snapshot) string {
	if s == nil || s.Player.Look == nil {
		return ""
	}
	l := s.Player.Look
	if l.T != 3 || l.MK == "" || l.D > 12 || learnedName(l.MK) != "" || thingAt(l.X, l.Y, l.Z, 3) != "" {
		return ""
	}
	return l.MK
}
