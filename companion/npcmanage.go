package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Per-person options in the game's own interaction menu (2.0.26, moved to the corner menu in 2.0.27). While you
// face someone:
//   - PERSIST, while they aren't persistent: picking it makes them persistent at once (a game notice says so);
//   - MANAGE, once they are: picking it opens the game's interaction group (vise.gameui.group) with what applies
//     to them right now: Set Companion / Remove Companion, Wait Here / Follow (companions only), Get Contact /
//     Remove Contact. Each runs the same action an NPC would run for it.
// The options come up the next time you face them and pick MANAGE (after PERSIST the prompt changes to MANAGE).

// (2.0.27) The options are an interaction group in the game's own corner menu (bottom right, where GREET / TAUNT /
// LOCALS show for the person you face): one choice, "Persist" or "Manage", while you face someone.
var (
	ctxFor      string // the person the group is up for
	ctxLabel    string
	ctxSuppress string // after a pick: not again for this person until you've faced someone else
)

const ctxTag = "tag:vnctx"

var ctxOptsFor string // the MANAGE options are up for this person (closed when you turn away)

// (2.0.88) Only your companions get the corner option now, and only when you stand right next to them
// (C().NPCManageRange, 2.5 m by default): it was offered on everyone you faced (PERSIST), and in a crowd the
// game's interaction group was torn down and rebuilt as you turned from one person to the next, which made the
// game stutter. PERSIST is gone: people become persistent by talking with them, or from the dashboard.

// isCompanionNow: following you or guarding you.
func isCompanionNow(s *Snapshot, id string) bool {
	if s == nil || id == "" {
		return false
	}
	p, ok := s.ped(id)
	if !ok {
		return false
	}
	n := npcSnapshot(id)
	return n.Following || n.Guard || p.Follower || p.Guard
}

func manageRange() float64 {
	if r := C().NPCManageRange; r >= 1 && r <= 8 {
		return r
	}
	return 2.5
}

// prompt2Label: MANAGE for a companion of yours ("" = none).
func prompt2Label(id string) string {
	if id == "" || pedProtected(id) || !isCompanionNow(currentWorld(), id) {
		return ""
	}
	return "MANAGE"
}

// showCtxGroup: the game's interaction group, replacing ViceNet's previous one; onAnswer gets 1..n (0 = none).
func showCtxGroup(heading string, choices []string, onAnswer func(int)) {
	guiMu.Lock()
	guiSeq++
	req := fmt.Sprintf("r%d", guiSeq)
	guiWaiting[req] = onAnswer
	guiMu.Unlock()
	sendCmd("UI", UIGroup, uiText(heading), "", "600", strings.Join(choices, "|"), "", ctxTag+"/"+req)
}

func closeCtxGroup() {
	sendCmd("UI", "cancel", "", "", "0", "", "", ctxTag)
}

func shortName(id string) string {
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil && n.Name != "" {
		return n.Name
	}
	return "Local"
}

// ctxTarget (2.0.29): who the corner options are for. The TALK prompt's person when there is one; otherwise the
// person you're turned to within the range the game's own corner menu (GREET, TAUNT) uses, which reaches further
// than TALK (2.6 m): the options showed only once you stood right in front of someone.
func ctxTarget(s *Snapshot, talk string) string {
	if s == nil || s.Player.Veh || s.Player.Shooting || s.Player.Speed > 3.5 {
		return ""
	}
	rng := manageRange()
	if talk != "" {
		if p, ok := s.ped(talk); ok && isCompanionNow(s, talk) && s.distToPlayer(p) < rng+0.5 {
			return talk
		}
		talk = ""
	}
	uiMu.Lock()
	open := menuOpen
	uiMu.Unlock()
	if open {
		return ""
	}
	nuiMu.Lock()
	cur := ctxFor
	if cur == "" {
		cur = ctxSuppress
	}
	nuiMu.Unlock()
	if p, ok := s.ped(cur); ok && cur != "" && !p.Dead && !p.Veh && s.distToPlayer(p) < rng+1.5 && playerFacing(s, p) < 75 {
		return cur // sticky, like TALK: no flicker between people
	}
	best, bestD := "", rng
	for _, p := range s.Peds {
		if p.Dead || p.Veh || !p.Human || p.PC != 0 {
			continue
		}
		d := s.distToPlayer(p)
		if d >= bestD || playerFacing(s, p) > 50 {
			continue
		}
		if !p.Follower && !p.Guard && !isCompanionNow(s, p.ID) {
			continue // only your companions
		}
		best, bestD = p.ID, d
	}
	return best
}

// syncPrompt2: the corner group follows the person you face (the same person the TALK prompt is on).
func syncPrompt2(want string) {
	if !C().NPCManage || !guiOK() {
		want = ""
	}
	nuiMu.Lock()
	if ctxOptsFor != "" && want != ctxOptsFor { // walked away from the open MANAGE options
		ctxOptsFor = ""
		nuiMu.Unlock()
		closeCtxGroup()
		nuiMu.Lock()
	}
	if want != ctxSuppress {
		ctxSuppress = ""
	}
	if want == ctxSuppress {
		want = ""
	}
	lbl := ""
	if want != "" {
		lbl = prompt2Label(want)
		if lbl == "" {
			want = ""
		}
	}
	changed := want != ctxFor || lbl != ctxLabel
	ctxFor, ctxLabel = want, lbl
	nuiMu.Unlock()
	if !changed {
		return
	}
	if want == "" {
		closeCtxGroup()
		return
	}
	id := want
	choice := "Manage"
	showCtxGroup(shortName(id), []string{choice}, func(a int) {
		if a < 0 && !errorRepeat("ctx group refused") {
			logf("Persist/Manage: VISE refused the game's interaction group (vise.gameui.group); the reason is in VISE's vise.log")
		}
		if a != 1 {
			return
		}
		nuiMu.Lock()
		ctxSuppress, ctxFor, ctxLabel = id, "", ""
		nuiMu.Unlock()
		go npcManage(id)
	})
}

func onPrompt2(line []byte) {
	var pr struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	if json.Unmarshal(line, &pr) != nil || pr.ID == "" {
		return
	}
	go npcManage(pr.ID)
}

func npcFull(id string) string {
	npcMu.Lock()
	defer npcMu.Unlock()
	if n := lookup(id); n != nil {
		if f := n.fullName(); f != "" {
			return f
		}
		return n.Name
	}
	return "They"
}

func npcManage(id string) { npcManagePage(id, 1) }

// npcManagePage (2.0.88): the companion options, two pages of four (the game's interaction group holds four).
//
//	page 1: Fix Follow, Fix Combat, Wait Here / Follow, More
//	page 2: Follow in Car, Follow on Foot, Give Gun, Remove Companion
func npcManagePage(id string, page int) {
	s := currentWorld()
	if s == nil || !isCompanionNow(s, id) {
		return
	}
	p, ok := s.ped(id)
	if !ok {
		return
	}
	n := npcSnapshot(id)
	if n.Key == "" {
		return
	}
	type opt struct {
		label string
		run   func() string
	}
	runAct := func(name string) func() string {
		return func() string {
			a := actionByName(name)
			if a == nil || a.run == nil {
				return ""
			}
			w := currentWorld()
			if w == nil {
				return ""
			}
			return runActionQuiet(a, w, npcSnapshot(id), map[string]string{"_forced": "1"}) // (2.0.76) you picked it from the menu: the AI's conversation checks don't apply
		}
	}
	var opts []opt
	if page == 1 {
		opts = append(opts, opt{"Fix Follow", func() string {
			stopCarFollow(n.Key)
			withNPC(n.Key, func(x *NPC) { x.Waiting = false })
			unregisterPackage(id, WaitPackage)
			sendCmd("ACT", "comp_fix", id, noID, "follow")
			return n.Name + ": follow restarted"
		}})
		opts = append(opts, opt{"Fix Combat", func() string {
			sendCmd("ACT", "comp_fix", id, noID, "combat")
			return n.Name + ": combat reset"
		}})
		if n.Waiting {
			opts = append(opts, opt{"Follow", runAct("ComeAlong")})
		} else {
			opts = append(opts, opt{"Wait Here", runAct("WaitHere")})
		}
		opts = append(opts, opt{"More", func() string { go npcManagePage(id, 2); return "" }})
	} else {
		opts = append(opts, opt{"Follow in Car", runAct("FollowInCar")})
		opts = append(opts, opt{"Follow on Foot", runAct("FollowOnFoot")})
		if !p.Veh {
			opts = append(opts, opt{"Give Gun", func() string {
				sendCmd("ACT", "give_gun", id, noID, "")
				addMemory(n.Key, playerName()+" gave you a gun (a police-issue loadout) to have their back.")
				return ""
			}})
		}
		opts = append(opts, opt{"Remove Companion", runAct("StopFollowing")})
	}
	labels := make([]string, len(opts))
	for i, o := range opts {
		labels[i] = o.label
	}
	docWrite("ui", "MANAGE on "+n.Name+": "+strings.Join(labels, ", "))
	nuiMu.Lock()
	ctxOptsFor = id
	nuiMu.Unlock()
	showCtxGroup(npcFull(id), labels, func(a int) {
		nuiMu.Lock()
		if ctxOptsFor == id {
			ctxOptsFor = ""
		}
		nuiMu.Unlock()
		if a < 1 || a > len(opts) {
			if a < 0 {
				uiNote("alert", "ViceNet", "The game's interaction menu isn't available (needs VISE's game UI bridge)")
			}
			return
		}
		docWrite("ui", "MANAGE "+n.Name+": "+opts[a-1].label)
		if msg := opts[a-1].run(); msg != "" {
			uiToast(msg)
		}
	})
}

// onGaveGun: ViceNet.asi's answer to Give Gun.
func onGaveGun(line []byte) {
	var g struct {
		ID    string `json:"id"`
		OK    bool   `json:"ok"`
		Armed bool   `json:"armed"`
	}
	if json.Unmarshal(line, &g) != nil {
		return
	}
	name := shortName(g.ID)
	switch {
	case !g.OK:
		uiNote("alert", "ViceNet", "Couldn't give "+name+" a gun: the game's loadout call isn't available in this build")
	default:
		uiToast(name + " got a gun")
		logf("Give Gun: %s given the police-officer loadout (armed right away: %v)", name, g.Armed)
	}
}
