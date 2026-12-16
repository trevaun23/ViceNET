package main

import (
	"fmt"
	"sync"
	"time"
)

// (2.0.90) Gas stops, repairs and resprays, as events everyone around (companions first) knows about. ViceNet.asi
// sends the player's car's fuel level, engine and body health (0..1) and its paint item (the PAINT1_COLOUR slot)
// for the car they're in, or the last one while they're within 25 m of it (out at the pump). A car's numbers
// going up between two looks at it is the stop:
//   - fuel up by 8% of the tank or more: they stopped for gas;
//   - engine or body health up by 0.12 or more: the car was repaired;
//   - the paint item changed: it was resprayed (with a repair at the same time, or the wanted level dropping
//     while it happened: a respray shop job).

type VehCare struct {
	ID    string   `json:"id"`
	In    bool     `json:"in"`
	Fuel  *float64 `json:"fuel"`
	EH    *float64 `json:"eh"`
	BH    *float64 `json:"bh"`
	Paint int64    `json:"paint"`
}

type carCareSeen struct {
	fuel, eh, bh float64
	hasF, hasE   bool
	hasB         bool
	paint        int64
	name         string
	wanted       int
	at           time.Time
}

var (
	carCareMu sync.Mutex
	carCare   = map[string]*carCareSeen{}
)

func detectCarStops(cur *Snapshot) {
	if cur == nil || cur.Player.VCare == nil || cur.Player.VCare.ID == "" || !C().CarStopEvents {
		return
	}
	pl := cur.Player
	vc := pl.VCare
	carCareMu.Lock()
	st := carCare[vc.ID]
	if st == nil {
		st = &carCareSeen{}
		carCare[vc.ID] = st
	}
	if vc.In && pl.Vmk != "" {
		st.name = vehicleName(pl.Vmk)
	}
	name := st.name
	if name == "" {
		name = "their car"
	} else {
		name = "their " + name
	}
	fresh := !st.at.IsZero() && time.Since(st.at) < 30*time.Minute
	var refuel, repair, respray bool
	var fFrom, fTo float64
	if fresh {
		if vc.Fuel != nil && st.hasF && *vc.Fuel-st.fuel >= 0.08 {
			refuel, fFrom, fTo = true, st.fuel, *vc.Fuel
		}
		if (vc.EH != nil && st.hasE && *vc.EH-st.eh >= 0.12) || (vc.BH != nil && st.hasB && *vc.BH-st.bh >= 0.12) {
			repair = true
		}
		if vc.Paint != 0 && st.paint != 0 && vc.Paint != st.paint {
			respray = true
		}
	}
	wantedDrop := st.wanted > 0 && pl.Wanted == 0
	if vc.Fuel != nil {
		st.fuel, st.hasF = *vc.Fuel, true
	}
	if vc.EH != nil {
		st.eh, st.hasE = *vc.EH, true
	}
	if vc.BH != nil {
		st.bh, st.hasB = *vc.BH, true
	}
	if vc.Paint != 0 {
		st.paint = vc.Paint
	}
	st.wanted, st.at = pl.Wanted, time.Now()
	if len(carCare) > 40 {
		for k, v := range carCare {
			if time.Since(v.at) > time.Hour {
				delete(carCare, k)
			}
		}
	}
	carCareMu.Unlock()
	who := playerName()
	switch {
	case respray:
		text := fmt.Sprintf("%s just got %s resprayed: it's a new colour now", who, name)
		if repair {
			text = fmt.Sprintf("%s just had %s repaired and resprayed at a body shop: fixed up and a new colour", who, name)
		}
		if wantedDrop {
			text += ", and the respray shook off the cops"
		}
		addEventData(cur, "car_resprayed", "car-respray", 2*time.Minute, 2, text, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"repaired": repair, "lost_cops": wantedDrop})
	case repair:
		addEventData(cur, "car_repaired", "car-repair", 2*time.Minute, 2, fmt.Sprintf("%s just had %s repaired: the damage is fixed", who, name), pl.X, pl.Y, pl.Z, []string{"player"}, false, nil)
	}
	if refuel {
		addEventData(cur, "car_refueled", "car-fuel", 2*time.Minute, 1, fmt.Sprintf("%s just stopped for gas and filled up %s (the tank went from %.0f%% to %.0f%%)", who, name, fFrom*100, fTo*100), pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"from": fFrom, "to": fTo})
	}
}
