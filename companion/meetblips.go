package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// (2.0.86) Temporary map blips for meet-ups (VISE 0.5: blips with words). Every meet someone set up with you
// somewhere else (one person, or a group chat's meet-up) gets a blip at the place, labelled with who, where and
// when, plus a card with the details when it first goes up. It goes away by itself when the meet is over (you met,
// it was cancelled or it expired). People meeting at the same place share one blip. This replaces setting your GPS
// waypoint; with an older VISE (no blips) the waypoint is set as before.

type meetBlipShown struct {
	label string
	at    time.Time
}

var (
	mbMu     sync.Mutex
	mbShown  = map[string]meetBlipShown{} // place key -> what's on the map
	mbFailed = map[string]bool{}          // place key -> the game refused: waypoint instead
)

func meetBlipsOn() bool { return C().MeetBlips && guiOK() && gameConnected() }

type meetSpot struct {
	key, place, when, plan string
	names                  []string
	x, y, z                float64
	now                    bool
}

// wantedMeetBlips: the meets that should be on the map, one per place.
func wantedMeetBlips() map[string]*meetSpot {
	out := map[string]*meetSpot{}
	phoneMu.Lock()
	defer phoneMu.Unlock()
	for _, m := range phoneData.Meetings {
		switch m.State {
		case "scheduled", "pending", "traveling", "waiting":
		default:
			continue
		}
		if m.Kind == "visit" || m.Kind == "ride" || (m.X == 0 && m.Y == 0) || time.Since(m.Created) > 12*time.Hour {
			continue
		}
		key := fmt.Sprintf("meet@%d,%d", int(math.Round(m.X/25)), int(math.Round(m.Y/25)))
		sp := out[key]
		if sp == nil {
			sp = &meetSpot{key: key, place: firstNonEmpty(m.Place, "the meet-up"), x: m.X, y: m.Y, z: m.Z}
			out[key] = sp
		}
		sp.names = append(sp.names, strings.Fields(m.Name + " ?")[0])
		if m.At.IsZero() || m.State != "scheduled" {
			sp.now = true
		} else if sp.when == "" {
			sp.when = m.At.Format("Mon 3:04 PM")
		}
		if sp.plan == "" && m.Plan != "" {
			sp.plan = m.Plan
		}
	}
	for _, sp := range out {
		sort.Strings(sp.names)
		if sp.now {
			sp.when = "now"
		}
	}
	return out
}

func (sp *meetSpot) label() string {
	// plain ASCII separators (the map's font), at most ~100 characters (VISE allows 255 bytes)
	l := "Meet " + joinNames(sp.names) + " - " + sp.place
	if sp.when != "" && sp.when != "now" {
		l += " - " + sp.when
	}
	if r := []rune(l); len(r) > 100 {
		l = strings.TrimSpace(string(r[:97])) + "..."
	}
	for len(l) > 250 { // multi-byte names
		r := []rune(l)
		l = string(r[:len(r)-10]) + "..."
	}
	return l
}

// runMeetBlips keeps the map in step with the meets (every 4 s).
func runMeetBlips() {
	for {
		time.Sleep(4 * time.Second)
		if !gameConnected() {
			continue
		}
		on := meetBlipsOn()
		want := map[string]*meetSpot{}
		if on {
			want = wantedMeetBlips()
		}
		mbMu.Lock()
		for key := range mbShown {
			if _, ok := want[key]; !ok {
				sendCmd("UI", "unblip", key, "-", "0", "", "", "")
				delete(mbShown, key)
				delete(mbFailed, key)
			}
		}
		var add []*meetSpot
		for key, sp := range want {
			if mbFailed[key] {
				continue
			}
			if cur, ok := mbShown[key]; !ok || cur.label != sp.label() {
				add = append(add, sp)
			}
		}
		mbMu.Unlock()
		for _, sp := range add {
			placeMeetBlip(sp)
		}
	}
}

func placeMeetBlip(sp *meetSpot) {
	label := sp.label()
	mbMu.Lock()
	_, had := mbShown[sp.key]
	mbShown[sp.key] = meetBlipShown{label: label, at: time.Now()}
	mbMu.Unlock()
	guiMu.Lock()
	guiSeq++
	req := fmt.Sprintf("r%d", guiSeq)
	guiWaiting[req] = func(a int) {
		if a >= 1 {
			return
		}
		// refused (no blips in this VISE, or the game said no): the waypoint, as before, for a meet that's on now
		mbMu.Lock()
		mbFailed[sp.key] = true
		mbMu.Unlock()
		if sp.now && C().MeetingWaypoint {
			_ = setWaypoint(sp.x, sp.y, sp.z)
		}
	}
	guiMu.Unlock()
	sendCmd("UI", "blip", label, fmt.Sprintf("%s|%.2f,%.2f,%.2f", sp.key, sp.x, sp.y, sp.z), "0", "", "", req)
	if !had {
		lines := []string{"Where: " + sp.place, "Who: " + joinNames(sp.names), "When: " + sp.when}
		if sp.plan != "" {
			lines = append(lines, "Plan: "+truncate(sp.plan, 120))
		}
		lines = append(lines, "It's on your map.")
		gameUI(UICard, "Meet-up: "+sp.place, strings.Join(lines, "\n"), 9, nil, uiIcon("pin"), nil)
	}
}

// resetMeetBlips: a fresh game start has no blips of ours on the map: place them again.
func resetMeetBlips() {
	mbMu.Lock()
	mbShown = map[string]meetBlipShown{}
	mbFailed = map[string]bool{}
	mbMu.Unlock()
}

// viseMeetBlipsWorking: VISE's meet blips are on and none was refused (the older map icons stand down).
func viseMeetBlipsWorking() bool {
	if !meetBlipsOn() {
		return false
	}
	mbMu.Lock()
	defer mbMu.Unlock()
	return len(mbFailed) == 0
}
