package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Formations and pace (2.0.19). Everyone following you keeps a formation (loose, line abreast, single-file
// column, a wedge behind you, a circle around you) at a spacing, at a pace: your own (walk when you walk, run
// when you run, sprint when you sprint) or a fixed walk / run / sprint. Set on the dashboard (Settings →
// Companions), by text-box command (/formation wedge 2.5, /pace walk), or by asking them in plain words ("line
// up behind me", "keep up", "slow down"): the SetFormation and SetPace actions. ViceNet.asi runs it with the
// game's follow-at-an-offset task.

var formKinds = map[string]int{"loose": 0, "line": 1, "column": 2, "wedge": 3, "circle": 4}
var paceKinds = map[string]int{"auto": 0, "walk": 1, "run": 2, "sprint": 3}

func formationWords(f string) string {
	return map[string]string{"loose": "loosely around you", "line": "in a line abreast of you", "column": "single file behind you",
		"wedge": "in a V behind you", "circle": "in a circle around you"}[f]
}

// sendFormation: the current formation to ViceNet.asi.
func sendFormation() {
	c := C()
	k, ok := formKinds[strings.ToLower(c.Formation)]
	if !ok {
		k = 0
	}
	sp := c.FormationSpacing
	if sp <= 0 {
		sp = 2
	}
	g := paceKinds[strings.ToLower(c.CompanionPace)]
	fight := "0"
	if c.CompanionsFight {
		fight = "1" // (2.0.72) every companion joins your fights
	}
	seat := "0"
	if c.KeepPassengerSeat {
		seat = "1" // (2.0.72) you stay in the passenger seat when you lose the struggle for the wheel
	}
	// (2.0.75) catch-up distance in metres (0 = never)
	warp := c.CompanionCatchUpM
	if warp < 0 {
		warp = 0
	}
	draw := "0"
	if c.CompanionsDrawGuns {
		draw = "1" // (2.1) they draw their guns when you do
	}
	carShoot := "0"
	if c.CompanionsCarShoot {
		carShoot = "1" // (2.1.28) passengers shoot out of your car at whoever's fighting you
	}
	expRel := "0"
	if c.ExpPlayerRelGroup {
		expRel = "1" // (2.1.28 experimental) companions in your relationship group while they're yours
	}
	cops := "0"
	if c.CopsTargetComps {
		cops = "1" // (2.1.38) the police fight your companions too
	}
	nav := "0"
	if c.CompanionCombatNav {
		nav = "1" // (2.1.38) combat positioning
	}
	sendCmd("APPRSTOP", fmt.Sprint(int(math.Round(c.ApproachPlayerStopM*10)))) // (2.2.51)
	sendCmd("SEATS", map[bool]string{true: "1", false: "0"}[c.OutsideSeats])   // (2.1.81)
	sendCmd("BACKGUN", map[bool]string{true: "1", false: "0"}[c.BackGuns])
	for m, r := range c.PartnerRels { // (2.1.39) bodyguards go into the partner's group from the start
		sendCmd("PREL", m, fmt.Sprint(r))
	}
	sendCmd("FORM", fmt.Sprint(k), fmt.Sprint(int(math.Round(sp*10))), fmt.Sprint(g), fight, seat, fmt.Sprint(warp), draw, carShoot, expRel, nav, fmt.Sprint(c.CombatLeashM), fmt.Sprint(c.CombatBackM), cops)
}

func setFormation(kind string, spacing float64, pace string) {
	updateConfig(func(c *Config) {
		if _, ok := formKinds[kind]; ok {
			c.Formation = kind
		}
		if spacing >= 0.5 && spacing <= 10 {
			c.FormationSpacing = spacing
		}
		if _, ok := paceKinds[pace]; ok {
			c.CompanionPace = pace
		}
	})
	sendFormation()
}

// formationNote: for a companion's prompt.
func formationNote(n NPC) []string {
	if !(n.Following || n.Guard) {
		return nil
	}
	c := C()
	f := strings.ToLower(firstNonEmpty(c.Formation, "loose"))
	pace := strings.ToLower(firstNonEmpty(c.CompanionPace, "auto"))
	t := "You're keeping " + formationWords(f)
	if pace == "auto" {
		t += ", at " + playerName() + "'s pace."
	} else {
		t += ", at a " + pace + "."
	}
	return []string{t + " If " + playerName() + " tells you how to walk (\"line up\", \"get behind me\", \"spread out\", \"keep up\", \"slow down\"), use SetFormation."}
}

// formationCommand: /formation <kind> [spacing], /pace <walk|run|sprint|auto>.
func formationCommand(text string) bool {
	f := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "/formation":
		if len(f) < 2 {
			uiHintMsg("Formation: " + firstNonEmpty(C().Formation, "loose") + " (/formation loose|line|column|wedge|circle [spacing m])")
			return true
		}
		sp := 0.0
		if len(f) >= 3 {
			fmt.Sscanf(f[2], "%g", &sp)
		}
		if _, ok := formKinds[f[1]]; !ok {
			uiHintMsg("Formations: loose, line, column, wedge, circle")
			return true
		}
		setFormation(f[1], sp, "")
		uiHintMsg("Companions: " + formationWords(f[1]))
		return true
	case "/pace":
		if len(f) < 2 || paceKinds[f[1]] == 0 && f[1] != "auto" {
			uiHintMsg("Pace: walk, run, sprint or auto (your pace)")
			return true
		}
		setFormation("", 0, f[1])
		uiHintMsg("Companions' pace: " + f[1])
		return true
	}
	return false
}

func formationActions() []*ActionDef {
	following := func(p Ped, n NPC, s *Snapshot) bool { return n.Following || n.Guard || p.Follower || p.Guard }
	return []*ActionDef{
		{Name: "SetFormation", Category: "Companion", DefaultOn: true, Params: `{"formation": "loose | line (abreast) | column (single file behind) | wedge (a V behind) | circle (around)", "spacing": "optional: metres apart (1-6)"}`,
			Description: "The player told the group how to walk with them (\"line up behind me\", \"spread out\", \"single file\", \"stay close\", \"surround me\"). Everyone following them changes formation.",
			Effect:      "every companion follows in that formation", When: "following the player", eligible: following,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				k := strings.ToLower(strings.TrimSpace(prm["formation"]))
				if _, ok := formKinds[k]; !ok {
					return ""
				}
				sp := 0.0
				fmt.Sscanf(prm["spacing"], "%g", &sp)
				setFormation(k, sp, "")
				return "Companions: " + formationWords(k)
			}},
		// (2.2.10) no SetPace action: the AI kept changing the group's pace on its own ("Valerie Reed → SetPace run").
		// The pace is set only by what you type (the companion text box) and the menus.
	}
}

func init() {
	actionDefs = append(actionDefs, formationActions()...)
	go func() {
		for range time.Tick(30 * time.Second) {
			if isConnected() {
				sendFormation() // (re)sent now and then, so a restarted plugin has it
			}
		}
	}()
}
