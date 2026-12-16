package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Map icons (2.0.21).
//   - Companions: an icon that moves with each one (not a waypoint, no route), named after them (ViceNet.asi,
//     compBlips; the look is chosen here: COMPBLIP).
//   - Planned meetups: an icon on the meeting place for every meetup the player has coming, one per place and time
//     (a group meetup is one icon with everyone's names), named with who, when, where and what it's for. Each icon
//     goes away on its own one game hour after the meetup's time: the list is rebuilt every few seconds from the
//     plans, so a plan past its hour (or cancelled, or expired) simply isn't in it any more and its icon is removed.

// blip types and styles (joaat of the game's BLIP_STYLE_ names)
var blipTypes = map[string]uint32{
	"location":  0xE4229E31, // BLIP_STYLE_LOCATION: a plain map icon
	"objective": 0x1857A152, // BLIP_STYLE_OBJECTIVE
	"dot":       0x9A7FB0BF, // BLIP_STYLE_DEBUG_PINK: the old small dot
}
var blipColours = map[string]uint32{
	"friendly": 0xFAAB68A9, // BLIP_STYLE_FRIENDLY
	"yellow":   0xA0F3C9B8, // BLIP_STYLE_DEBUG_YELLOW
	"blue":     0x29BD62ED,
	"green":    0xA68C5F42,
	"none":     0,
}

var lastCompBlip string

func sendCompBlipLook() {
	c := C()
	t, ok := blipTypes[c.CompanionIcon]
	if !ok {
		t = blipTypes["location"]
	}
	col, ok := blipColours[c.CompanionIconColour]
	if !ok {
		col = blipColours["friendly"]
	}
	sig := fmt.Sprintf("%08x %08x", t, col)
	if sig == lastCompBlip {
		return
	}
	lastCompBlip = sig
	sendCmd("COMPBLIP", fmt.Sprintf("%08x", t), fmt.Sprintf("%08x", col))
}

type meetupIcon struct {
	X, Y, Z float64
	Label   string
}

// meetupIcons: the player's planned meetups to show, grouped by place and time.
func meetupIcons() []meetupIcon {
	now, okNow := gameNowT()
	phoneMu.Lock()
	type grp struct {
		x, y, z float64
		at      time.Time
		names   []string
		place   string
		plan    string
		kind    string
		state   string
	}
	var gs []*grp
	for _, m := range phoneData.Meetings {
		switch m.State {
		case "scheduled", "pending", "traveling", "waiting", "met":
		default:
			continue
		}
		if m.Kind == "ride" || (m.X == 0 && m.Y == 0) {
			continue // a pick-up comes to the player: no place to mark
		}
		end := m.At
		if end.IsZero() {
			if m.State == "met" {
				continue // an immediate meeting that has happened: nothing to come back to
			}
		} else if okNow && now.After(end.Add(time.Hour)) {
			continue // an hour past the meetup: gone
		}
		var g *grp
		for _, x := range gs {
			if math.Hypot(x.x-m.X, x.y-m.Y) < 40 && (x.at.Equal(m.At) || math.Abs(x.at.Sub(m.At).Minutes()) <= 30) {
				g = x
				break
			}
		}
		if g == nil {
			g = &grp{x: m.X, y: m.Y, z: m.Z, at: m.At, place: m.Place, kind: m.Kind, state: m.State}
			gs = append(gs, g)
		}
		g.names = append(g.names, m.Name)
		if g.plan == "" && m.Plan != "" {
			g.plan = m.Plan
		}
	}
	phoneMu.Unlock()
	sort.Slice(gs, func(i, j int) bool { return gs[i].at.Before(gs[j].at) })
	var out []meetupIcon
	for _, g := range gs {
		who := strings.Join(g.names, ", ")
		if len(g.names) > 3 {
			who = strings.Join(g.names[:3], ", ") + fmt.Sprintf(" +%d", len(g.names)-3)
		}
		when := "now"
		if !g.at.IsZero() {
			when = whenText(g.at)
			if okNow && now.After(g.at) {
				when = "since " + clock12(g.at)
			}
		}
		lbl := "Meetup: " + who + " · " + when
		if g.kind == "visit" {
			lbl = "Visit: " + who + " · " + when
		}
		if p := strings.TrimSpace(g.place); p != "" && p != "here" {
			lbl += " · " + p
		}
		if p := strings.TrimSpace(g.plan); p != "" {
			lbl += " · " + p
		}
		if len(lbl) > 118 {
			lbl = lbl[:115] + "..."
		}
		out = append(out, meetupIcon{X: g.x, Y: g.y, Z: g.z, Label: lbl})
	}
	return out
}

// mapMemStatus: what ViceNet.asi found for blip names and the face rig ({"t":"mmem"}).
var (
	mapMemMu sync.Mutex
	mapMemV  = map[string]any{}
)

func onMapMem(line []byte) {
	var m map[string]any
	if json.Unmarshal(line, &m) == nil {
		delete(m, "t")
		mapMemMu.Lock()
		for k, v := range m {
			mapMemV[k] = v
		}
		mapMemMu.Unlock()
		logf("game memory features (map icon names, face rig): %v", m)
	}
}

func mapMem() map[string]any {
	mapMemMu.Lock()
	defer mapMemMu.Unlock()
	out := map[string]any{}
	for k, v := range mapMemV {
		out[k] = v
	}
	return out
}
