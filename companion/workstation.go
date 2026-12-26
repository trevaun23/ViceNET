package main

// (2.2.55) Where at a workplace the staff are stationed: outside only, inside only, or both (per place, on the
// Employees page's Locations tab), and its height: a spot two floors up or down isn't "at work".
//
// Inside / outside is the game's own interior at the spot (GET_INTERIOR_FROM_ENTITY for a person,
// GET_INTERIOR_AT_COORDS for a point; 0 is outside). For "inside only", ViceNet finds a walkable spot inside the
// building near the work spot (the game's ped navmesh, PEDSAFE, in an interior): that's where they stand and
// wander, and the plugin walks anyone who ends up outside back in. A building the game has no interior for (a
// facade) can't have anyone inside: the page says so, and they stay outside.

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

const (
	stationBoth     = "both"
	stationExterior = "exterior"
	stationInterior = "interior"
)

// stationOf: the place's setting (both when it's not set).
func stationOf(place string) string {
	staffMu.Lock()
	defer staffMu.Unlock()
	if v := staff.Station[strings.ToLower(strings.TrimSpace(place))]; v == stationExterior || v == stationInterior {
		return v
	}
	return stationBoth
}

func setStation(place, mode string) error {
	switch mode {
	case stationBoth, stationExterior, stationInterior:
	default:
		return fmt.Errorf("station is both, exterior or interior")
	}
	k := strings.ToLower(strings.TrimSpace(place))
	staffMu.Lock()
	if staff.Station == nil {
		staff.Station = map[string]string{}
	}
	if mode == stationBoth {
		delete(staff.Station, k)
	} else {
		staff.Station[k] = mode
	}
	saveStaffLocked()
	staffMu.Unlock()
	wpInnerMu.Lock()
	delete(wpInnerTry, k) // looked for again
	wpInnerMu.Unlock()
	_ = mode
	return nil
}

// stationCode: what the plugin's STAFF command takes (0 both, 1 outside, 2 inside).
func stationCode(mode string) int {
	switch mode {
	case stationExterior:
		return 1
	case stationInterior:
		return 2
	}
	return 0
}

// workMaxDz: how far above or below the work spot still counts as at work (Settings; 8 m, about two floors).
func workMaxDz() float64 {
	if v := C().WorkMaxHeightM; v >= 2 && v <= 60 {
		return v
	}
	return 8
}

// atWorkHeight: z is on the workplace's floors.
func atWorkHeight(z, workZ float64) bool {
	if workZ == 0 || z == 0 {
		return true // a height that isn't known isn't held against them
	}
	return math.Abs(z-workZ) <= workMaxDz()
}

// innerSpot: an inside spot for a place, once found.
type innerSpot struct {
	X, Y, Z  float64
	Interior int
	At       time.Time
}

var (
	wpInnerMu  sync.Mutex
	wpInnerTry = map[string]time.Time{} // place -> last search
)

func innerOf(place string) (innerSpot, bool) {
	staffMu.Lock()
	defer staffMu.Unlock()
	v, ok := staff.Inner[strings.ToLower(strings.TrimSpace(place))]
	if !ok || v == nil {
		return innerSpot{}, false
	}
	return *v, true
}

// findInner: a walkable spot inside the building at (x,y,z): points around it, nearest first, on the game's
// ped navmesh and in an interior, on the work spot's floors. ok=false: none (no interior here, or not loaded).
func findInner(x, y, z float64) (innerSpot, bool) {
	if !gameActive() {
		return innerSpot{}, false
	}
	dirs := [8][2]float64{{1, 0}, {0.707, 0.707}, {0, 1}, {-0.707, 0.707}, {-1, 0}, {-0.707, -0.707}, {0, -1}, {0.707, -0.707}}
	tries := 0
	for _, r := range []float64{0, 4, 8, 12, 17, 23, 30} {
		for i, d := range dirs {
			if r == 0 && i > 0 {
				break
			}
			for _, dz := range []float64{0.5, 3.5} {
				tries++
				px, py, pz := x+d[0]*r, y+d[1]*r, z+dz
				req, ch := newReq()
				sendCmd("PEDSAFE", req, fmt.Sprintf("%.2f,%.2f,%.2f", px, py, pz), "8") // not in water
				b, err := awaitReply(req, ch, 3*time.Second)
				if err != nil {
					return innerSpot{}, false
				}
				var rr struct {
					OK      bool `json:"ok"`
					X, Y, Z float64
					Int     float64 `json:"int"`
				}
				_ = json.Unmarshal(b, &rr)
				if rr.OK && rr.Int > 0 && math.Hypot(rr.X-x, rr.Y-y) <= 35 && atWorkHeight(rr.Z, z) {
					return innerSpot{rr.X, rr.Y, rr.Z, int(rr.Int), time.Now()}, true
				}
			}
		}
	}
	_ = tries
	return innerSpot{}, false
}

// ensureInner: every workplace near you (the game has it loaded) is checked once for an inside: an inside-only
// place needs one to put the staff in, and the dashboard warns about a place the game has no interior for. Looked
// for once a minute until found; "none" is only recorded when you're close (100 m), so the game had it loaded.
func ensureInner(place string, x, y, z float64, s *Snapshot) {
	if _, ok := innerOf(place); ok {
		return
	}
	if s == nil {
		return
	}
	d := math.Hypot(s.Player.X-x, s.Player.Y-y)
	if d > 150 {
		return
	}
	k := strings.ToLower(strings.TrimSpace(place))
	staffMu.Lock()
	_, none := staff.NoInner[k]
	staffMu.Unlock()
	wait := time.Minute
	if none {
		wait = 30 * time.Minute // checked again now and then (a door the game opens later)
	}
	wpInnerMu.Lock()
	if time.Since(wpInnerTry[k]) < wait {
		wpInnerMu.Unlock()
		return
	}
	wpInnerTry[k] = time.Now()
	wpInnerMu.Unlock()
	go func() {
		sp, ok := findInner(x, y, z)
		staffMu.Lock()
		defer staffMu.Unlock()
		if !ok {
			if d <= 100 && gameActive() {
				if staff.NoInner == nil {
					staff.NoInner = map[string]time.Time{}
				}
				if _, had := staff.NoInner[k]; !had {
					staff.NoInner[k] = time.Now()
					saveStaffLocked()
					go func() {
						wplMu.Lock()
						wpNote(place + ": no inside found near the work spot: the game may have no interior for this building")
						wplMu.Unlock()
					}()
				}
			}
			return
		}
		if staff.Inner == nil {
			staff.Inner = map[string]*innerSpot{}
		}
		staff.Inner[k] = &sp
		delete(staff.NoInner, k)
		saveStaffLocked()
		go func() {
			wplMu.Lock()
			wpNote(fmt.Sprintf("%s: inside spot found (%.0f, %.0f, %.0f), interior %d", place, sp.X, sp.Y, sp.Z, sp.Interior))
			wplMu.Unlock()
		}()
	}()
}

// stationArgs: the extra STAFF fields: station code, the floors (m) and the inside spot ("-" when none).
func stationArgs(place string) (string, string, string) {
	mode := stationOf(place)
	in := "-"
	if mode == stationInterior {
		if sp, ok := innerOf(place); ok {
			in = fmt.Sprintf("%.1f,%.1f,%.1f", sp.X, sp.Y, sp.Z)
		} else {
			mode = stationBoth // no inside (yet): they're left where they can be, not sent looking for a door
		}
	}
	return fmt.Sprint(stationCode(mode)), fmt.Sprintf("%.0f", workMaxDz()), in
}

// spotFits: a learned activity spot suits the place's station and floors.
func spotFits(pt *scenPoint, workZ float64, mode string) bool {
	if !atWorkHeight(pt.Z, workZ) {
		return false
	}
	switch mode {
	case stationInterior:
		return pt.Inside != nil && *pt.Inside
	case stationExterior:
		return pt.Inside != nil && !*pt.Inside
	}
	return true
}

// stationStatus: for the dashboard: the setting and, for inside, whether an inside spot was found.
func stationStatus(place string) map[string]any {
	m := map[string]any{"station": stationOf(place)}
	if sp, ok := innerOf(place); ok {
		m["inside"] = map[string]any{"x": math.Round(sp.X), "y": math.Round(sp.Y), "z": math.Round(sp.Z), "interior": sp.Interior}
	} else {
		staffMu.Lock()
		_, none := staff.NoInner[strings.ToLower(strings.TrimSpace(place))]
		staffMu.Unlock()
		m["no_interior"] = none
	}
	return m
}
