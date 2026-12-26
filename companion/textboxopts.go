package main

import (
	"fmt"
	"strings"
	"time"
)

// Text box options (2.0.32): with someone picked in the F3 text box (Left/Right), Down shows a row of options
// for them under the text box (the text box moves up a little): Set/Remove Companion, Persist, Follow In Car /
// Follow On Foot, Wait In Car, Get/Remove Contact - whatever applies to them right now. Left/Right choose
// (the chosen one is blue, the others pink), Enter does it, Up hides the row.

type tbOpt struct {
	label string
	run   func() string
	stay  bool // (2.1.5) Enter keeps the row open (Pace / Formation: each Enter picks the next one)
}

var (
	optsOn  bool // uiMu
	optsIdx int
)

// textBoxOptions: what can be done for this person right now.
func textBoxOptions(id string) []tbOpt {
	if id == groupTarget {
		return groupOptions()
	}
	n := npcSnapshot(id)
	s := currentWorld()
	if id == "" || n.Key == "" || s == nil {
		return nil
	}
	p, _ := s.ped(id)
	runAct := func(name string) func() string {
		return func() string {
			a := actionByName(name)
			w := currentWorld()
			if a == nil || a.run == nil || w == nil {
				return ""
			}
			return runActionQuiet(a, w, npcSnapshot(id), map[string]string{"_forced": "1"}) // (2.0.76) you picked it from the menu: the AI's conversation checks don't apply
		}
	}
	var out []tbOpt
	companion := n.Following || n.Guard || p.Follower || p.Guard
	if companion {
		out = append(out, tbOpt{label: "Remove Companion", run: runAct("StopFollowing")})
	} else {
		out = append(out, tbOpt{label: "Set Companion", run: runAct("FollowPlayer")})
	}
	if !isPersisted(id) {
		out = append(out, tbOpt{label: "Persist", run: func() string {
			name := npcFull(id)
			if _, err := persistNPC(id, playerName()+" chose to keep them"); err != nil {
				return "Couldn't make " + name + " persistent: " + err.Error()
			}
			return name + " is being made persistent"
		}})
	}
	if companion {
		out = append(out, tbOpt{label: "Calm Down", run: func() string { // (2.1.32)
			calmOne(id)
			return n.Name + " calms down"
		}})
		if carFollowing(n.Key) {
			out = append(out, tbOpt{label: "Follow On Foot", run: runAct("FollowOnFoot")})
		} else {
			out = append(out, tbOpt{label: "Follow In Car", run: runAct("FollowInCar")})
		}
		if n.Waiting {
			out = append(out, tbOpt{label: "Come Along", run: runAct("ComeAlong")})
		} else {
			out = append(out, tbOpt{label: "Wait In Car", run: runAct("WaitInCar")})
		}
	}
	if hasContact(id) {
		out = append(out, tbOpt{label: "Remove Contact", run: func() string {
			if err := removeContact(n.Key); err != nil {
				return "Couldn't remove " + n.Name + ": " + err.Error()
			}
			return n.Name + " is off your phone"
		}})
	} else {
		out = append(out, tbOpt{label: "Get Contact", run: runAct("GiveContactToPlayer")})
	}
	// (2.2.4) next to the contact: hire them, or change the job of someone who works for you (the same forms the
	// HireNPC action and the employee menu open)
	if isEmployee(id) {
		out = append(out, tbOpt{label: "Edit NPC Job", run: func() string {
			go roleForm(npcSnapshot(id))
			return ""
		}})
	} else if !n.Police {
		out = append(out, tbOpt{label: "Hire NPC", run: func() string {
			go hireForm(npcSnapshot(id), "", "", 0)
			return ""
		}})
	}
	return out
}

// runTextBoxOption: the option under the cursor, for the picked person (uiMu NOT held).
func runTextBoxOption(id string, i int) {
	opts := textBoxOptions(id)
	if i < 0 || i >= len(opts) {
		return
	}
	label := opts[i].label
	go func() {
		t0 := time.Now()
		msg := opts[i].run()
		if msg == "" {
			msg = label + ": " + npcName(id)
		}
		// (2.1.10) no status line as well: a status line is a notice card too, so every option (Teleport All,
		// Dismiss All...) showed its result twice
		if !noticeShownSince(t0) { // (2.0.89) the option's action already put up a notice: not a second one
			uiNote("people", "ViceNet", msg)
		}
		uiDirty()
	}()
}

// groupOptions (2.0.89): Down on "My Group": Dismiss All, Teleport All, for every companion of yours in the world.
func groupOptions() []tbOpt {
	ids := func() []string {
		s := currentWorld()
		if s == nil {
			return nil
		}
		var out []string
		for _, p := range s.Peds {
			if p.Dead || !p.Human {
				continue
			}
			if p.Follower || p.Guard || isCompanionNPC(npcSnapshot(p.ID)) {
				out = append(out, p.ID)
			}
		}
		return out
	}
	return []tbOpt{
		{label: "Dismiss All", run: func() string {
			a := actionByName("StopFollowing")
			n := 0
			for _, id := range ids() {
				w := currentWorld()
				if a == nil || a.run == nil || w == nil {
					break
				}
				a.run(w, npcSnapshot(id), map[string]string{"_forced": "1"})
				n++
			}
			if n == 0 {
				return "No companions to dismiss"
			}
			return fmt.Sprintf("Dismissed %d companion%s", n, plural(n))
		}},
		{label: "Calm Down", run: func() string { // (2.1.32) every companion stops fighting
			n := calmCompanions(0)
			if n == 0 {
				return "No companions to calm down"
			}
			return fmt.Sprintf("%d companion%s calm down", n, plural(n))
		}},
		{label: "Fix Follow", run: func() string { // (2.1.5) every companion: their follow restarted (Manage's Fix Follow, for all)
			n := 0
			for _, id := range ids() {
				x := npcSnapshot(id) // the same as Manage's Fix Follow: out of waiting and car-following, follow restarted
				if x.Key != "" {
					stopCarFollow(x.Key)
					withNPC(x.Key, func(v *NPC) { v.Waiting = false })
				}
				unregisterPackage(id, WaitPackage)
				sendCmd("ACT", "comp_fix", id, noID, "follow")
				n++
			}
			if n == 0 {
				return "No companions to fix"
			}
			return fmt.Sprintf("Follow fixed for %d companion%s", n, plural(n))
		}},
		{label: "Pace: " + paceLabel(C().CompanionPace), stay: true, run: func() string { // (2.1.5)
			next := cycleNext([]string{"auto", "walk", "run", "sprint"}, strings.ToLower(firstNonEmpty(C().CompanionPace, "auto")))
			setFormation("", -1, next)
			return "Companions' pace: " + paceLabel(next)
		}},
		{label: "Formation: " + formLabel(C().Formation), stay: true, run: func() string { // (2.1.5)
			next := cycleNext([]string{"loose", "line", "column", "wedge", "circle"}, strings.ToLower(firstNonEmpty(C().Formation, "loose")))
			setFormation(next, -1, "")
			return "Companions' formation: " + formLabel(next)
		}},
		{label: "Give All Gun", run: func() string { // (2.1.88) the gun in your hand, one for each companion
			return giveAllGun(ids())
		}},
		{label: "Teleport All", run: func() string {
			n := 0
			for _, id := range ids() {
				x := npcSnapshot(id)
				if x.Key != "" {
					withNPC(x.Key, func(v *NPC) { v.Waiting = false })
				}
				unregisterPackage(id, WaitPackage)
				sendCmd("ACT", "comp_bring", id, noID, "")
				n++
			}
			if n == 0 {
				return "No companions to bring"
			}
			return fmt.Sprintf("Brought %d companion%s to you", n, plural(n))
		}},
	}
}

// (2.1.5) the Pace and Formation options under My Group
func cycleNext(l []string, cur string) string {
	for i, v := range l {
		if v == cur {
			return l[(i+1)%len(l)]
		}
	}
	return l[0]
}

func paceLabel(p string) string {
	if l := map[string]string{"walk": "Walk", "run": "Run", "sprint": "Sprint"}[strings.ToLower(p)]; l != "" {
		return l
	}
	return "Your pace"
}

func formLabel(f string) string {
	if l := map[string]string{"line": "Line", "column": "Column", "wedge": "Wedge", "circle": "Circle"}[strings.ToLower(f)]; l != "" {
		return l
	}
	return "Loose"
}
