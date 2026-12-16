package main

import (
	"fmt"
	"strings"
	"time"
)

// (2.1) The police chase as companions live it:
//   - lost the cops: the stars go to zero without you being arrested or killed -> the "wanted_lost" event, and a
//     companion with you says something about it (relief, a laugh, a jab), once per chase;
//   - laying low: still wanted, but no cop within 90 m and nobody of theirs on you for 12 s -> the cops are
//     searching the area and you're hiding from them inside it: the "laying_low" event once per chase, and while
//     it lasts companions are told so (they keep their voice down, notice who drives by).
var (
	llSince   time.Time // when the cops stopped being close
	llActive  bool
	llSaid    bool // the laying-low event for this chase
	llStars   int
	wantedMax int // the most stars this chase
)

func copsClose(s *Snapshot, r float64) bool {
	for _, p := range s.Peds {
		if p.Dead || !isCopGroup(p.Grp) {
			continue
		}
		if s.distToPlayer(p) < r || p.Tgt == "player" {
			return true
		}
	}
	return false
}

// watchWanted runs with every snapshot pair (events.go).
func watchWanted(prev, cur *Snapshot) {
	pl, pp := cur.Player, prev.Player
	if pl.Wanted > wantedMax {
		wantedMax = pl.Wanted
	}
	// lost them
	if pp.Wanted > 0 && pl.Wanted == 0 {
		stars := wantedMax
		wantedMax, llActive, llSaid, llSince = 0, false, false, time.Time{}
		if pl.Arr || pl.PDead || pl.HP <= 0 {
			return // busted or wasted: not getting away
		}
		text := fmt.Sprintf("%s lost the cops: the %d-star chase is over and nobody's after them now", playerName(), stars)
		addEventData(cur, "wanted_lost", "wanted-lost-ev", 30*time.Second, 3, text, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"stars": stars})
		companionsReact(cur, fmt.Sprintf("(You and %s just shook off the police: the %d-star chase is over, nobody's after you any more. React to it right now, the way you would: relief, a laugh, adrenaline, a jab at their driving.)", playerName(), stars))
		return
	}
	if pl.Wanted == 0 {
		llActive, llSince = false, time.Time{}
		return
	}
	// laying low inside the search
	if copsClose(cur, 90) {
		llSince = time.Time{}
		if llActive {
			llActive = false
			docWrite("wanted", "the cops are close again: no longer laying low")
		}
		return
	}
	if llSince.IsZero() {
		llSince = time.Now()
		return
	}
	if !llActive && time.Since(llSince) > 12*time.Second {
		llActive, llStars = true, pl.Wanted
		docWrite("wanted", fmt.Sprintf("laying low: %d stars, no cop close for 12 s", pl.Wanted))
		if !llSaid {
			llSaid = true
			text := fmt.Sprintf("%s is laying low: still wanted (%d star%s), the police are searching the area, but they've lost sight of them for now", playerName(), pl.Wanted, plural(pl.Wanted))
			addEventData(cur, "laying_low", "laying-low", 2*time.Minute, 2, text, pl.X, pl.Y, pl.Z, []string{"player"}, false, map[string]any{"stars": pl.Wanted})
		}
	}
}

// layingLowNote: for a companion's prompt while you're hiding from a search.
func layingLowNote(n NPC) []string {
	if !llActive || !isCompanionNPC(n) {
		return nil
	}
	return []string{strings.TrimSpace(fmt.Sprintf("You're laying low with %s: the cops (%d star%s) are searching the area right now but have lost sight of you. Keep your voice down, keep an eye out for patrol cars and helicopters, don't draw attention; the stars go away if you stay out of sight.", playerName(), llStars, plural(llStars)))}
}
