package main

// (2.2.29) Vehicle spawn placement: one place that decides where a parked (stationary) ViceNet car goes.
//
// What the game gives ViceNet in this build, checked: the closest road node and its heading (NODE, used since
// 1.19). What it doesn't (not found or not verified in this build, so not used): parking-space data,
// GET_POSITION_BY_SIDE_OF_ROAD, GET_MODEL_DIMENSIONS, IS_POSITION_OCCUPIED, highway flags on nodes. So:
//   - a road node is never taken as a parking space: the car goes beside the road, moved off the node sideways
//     (4.6 to 7.4 m, the side nearer the destination first), facing along the road
//   - the spot is checked against the game's road nodes again: if a node (another lane) is within 3.4 m of it,
//     the car would stand in a lane, so the next offset or the next node is tried
//   - not within 6 m of a vehicle the game reports around the player, nor of another ViceNet spot reserved in the
//     last 3 minutes (two ViceNet cars never land on each other)
//   - the spot is checked again right before the car is made
//   - nothing found: the search widens; still nothing: the caller is told (no car dropped in traffic)

import (
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type vehSpot struct {
	X, Y, Z, H float64
	KX, KY     float64   // unit direction from the road toward the kerb (where people get out to)
	Purpose    string    `json:"purpose"`
	At         time.Time `json:"at"`
	Why        string    `json:"why"`
}

var (
	vsMu       sync.Mutex
	vsReserved []vehSpot
	vsLog      []string
)

func vsNote(s string) {
	vsMu.Lock()
	vsLog = append(vsLog, time.Now().Format("15:04:05")+" "+s)
	if len(vsLog) > 60 {
		vsLog = vsLog[len(vsLog)-60:]
	}
	vsMu.Unlock()
	docWrite("spawn", s)
}

// vsFree: no reserved ViceNet spot and no vehicle the game reports within 6 m.
func vsFree(x, y float64) bool {
	vsMu.Lock()
	keep := vsReserved[:0]
	free := true
	for _, r := range vsReserved {
		if time.Since(r.At) > 3*time.Minute {
			continue
		}
		keep = append(keep, r)
		if math.Hypot(r.X-x, r.Y-y) < 6 {
			free = false
		}
	}
	vsReserved = keep
	vsMu.Unlock()
	if !free {
		return false
	}
	if s := currentWorld(); s != nil {
		for _, v := range s.Vehs {
			if math.Hypot(v.X-x, v.Y-y) < 6 {
				return false
			}
		}
	}
	return true
}

func vsReserve(sp vehSpot) {
	vsMu.Lock()
	vsReserved = append(vsReserved, sp)
	vsMu.Unlock()
}

// vsInLane: a road node (a lane) within 3.4 m of the spot.
func vsInLane(x, y, z float64) bool {
	nx, ny, _, _, ok := roadNode(x, y, z)
	return ok && math.Hypot(nx-x, ny-y) < 3.4
}

// vehParkSpot: a roadside spot for a parked car near (x,y,z), minD..maxD from there, judged by keep (out of the
// player's sight, say; nil: any). ok=false: nowhere safe found.
func vehParkSpot(x, y, z, minD, maxD float64, purpose string, keep func(px, py float64) bool) (vehSpot, bool) {
	for round := 0; round < 3; round++ {
		lo, hi := minD, maxD*(1+0.5*float64(round)) // widening
		for try := 0; try < 10; try++ {
			d := lo + rand64()*(hi-lo)
			a := rand64() * 2 * math.Pi
			rx, ry, rz, rh, ok := roadNode(x+d*math.Cos(a), y+d*math.Sin(a), z)
			if !ok {
				continue
			}
			hr := rh * math.Pi / 180
			px, py := math.Cos(hr), math.Sin(hr) // the road's sideways direction
			sides := []float64{1, -1}
			if math.Hypot(rx+px*5-x, ry+py*5-y) > math.Hypot(rx-px*5-x, ry-py*5-y) {
				sides = []float64{-1, 1} // the side nearer the destination first
			}
			// (2.2.48) the game's own kerb first: a fixed 4.6-7.4 m from the node was still in a lane on a wide road
			// (business visitors parked in the middle of the road)
			if sx, sy, sz, ok := roadSide(rx+px*5*sides[0], ry+py*5*sides[0], rz); ok {
				ox, oy := sx-rx, sy-ry
				od := math.Hypot(ox, oy)
				if od >= 2.5 && od <= 16 && math.Abs(sz-rz) < 3 {
					ux, uy := ox/od, oy/od
					cx, cy := sx+ux*0.4, sy+uy*0.4 // a little more onto the kerb side
					dd := math.Hypot(cx-x, cy-y)
					if dd >= minD*0.7 && dd <= hi*1.2 && (keep == nil || keep(cx, cy)) && vsFree(cx, cy) && !vsInLane(cx, cy, sz) {
						sd := 1.0
						if ux*px+uy*py < 0 {
							sd = -1
						}
						h := rh
						if sd < 0 {
							h = math.Mod(rh+180, 360)
						}
						sp := vehSpot{X: cx, Y: cy, Z: sz, H: h, KX: ux, KY: uy, Purpose: purpose, At: time.Now(), Why: fmt.Sprintf("at the game's roadside point, %.1f m off the node", od)}
						vsReserve(sp)
						return sp, true
					}
				}
			}
			for _, sd := range sides {
				for _, off := range []float64{4.6, 5.8, 7.4} {
					cx, cy := rx+px*off*sd, ry+py*off*sd
					dd := math.Hypot(cx-x, cy-y)
					if dd < minD*0.7 || dd > hi*1.2 {
						continue
					}
					if keep != nil && !keep(cx, cy) {
						continue
					}
					if !vsFree(cx, cy) || vsInLane(cx, cy, rz) {
						continue
					}
					h := rh
					if sd < 0 { // the far side of the road faces the other way (traffic on its own side)
						h = math.Mod(rh+180, 360)
					}
					sp := vehSpot{X: cx, Y: cy, Z: rz, H: h, KX: px * sd, KY: py * sd, Purpose: purpose, At: time.Now(), Why: fmt.Sprintf("beside the road, %.1f m off the node", off)}
					vsReserve(sp)
					return sp, true
				}
			}
		}
	}
	vsNote(fmt.Sprintf("no safe roadside spot for a %s near %.0f,%.0f (searched %.0f-%.0f m): no car placed", purpose, x, y, minD, maxD*2))
	return vehSpot{}, false
}

// spawnParked: a parked car of model mk at sp, after checking the spot again.
func spawnParked(mk string, sp vehSpot) (string, error) {
	vsMu.Lock()
	for i := range vsReserved { // our own reservation doesn't block us
		if vsReserved[i].X == sp.X && vsReserved[i].Y == sp.Y {
			vsReserved[i].At = time.Time{}
		}
	}
	vsMu.Unlock()
	if !vsFree(sp.X, sp.Y) {
		return "", fmt.Errorf("the spot was taken before the car was made")
	}
	sp.At = time.Now()
	vsReserve(sp)
	id, err := spawnVehAt(mk, sp.X, sp.Y, sp.Z+0.3, sp.H)
	if err == nil {
		vsNote(fmt.Sprintf("parked %s for %s at %.0f,%.0f (%s)", id, sp.Purpose, sp.X, sp.Y, sp.Why))
	}
	return id, err
}

func rand64() float64 { return rand.Float64() }

func webVehSpawn(mux *http.ServeMux) {
	// a safe parked-car spot near x,y,z (it's reserved for 3 minutes)
	mux.HandleFunc("GET /api/v1/vehicles/spawn-spot", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		x, _ := strconv.ParseFloat(q.Get("x"), 64)
		y, _ := strconv.ParseFloat(q.Get("y"), 64)
		z, _ := strconv.ParseFloat(q.Get("z"), 64)
		minD, _ := strconv.ParseFloat(q.Get("min"), 64)
		maxD, _ := strconv.ParseFloat(q.Get("max"), 64)
		if maxD <= 0 {
			maxD = 60
		}
		sp, ok := vehParkSpot(x, y, z, minD, maxD, firstNonEmpty(q.Get("purpose"), "api"), nil)
		writeJSON(w, map[string]any{"ok": ok, "spot": sp})
	})
	mux.HandleFunc("GET /api/v1/vehicles/reservations", func(w http.ResponseWriter, r *http.Request) {
		vsMu.Lock()
		out := append([]vehSpot(nil), vsReserved...)
		lg := append([]string(nil), vsLog...)
		vsMu.Unlock()
		writeJSON(w, map[string]any{"reserved": out, "log": lg})
	})
}
