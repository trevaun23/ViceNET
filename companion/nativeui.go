package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// The game's own UI (1.16, plan phase 5, route A), with ViceNet's overlay as the fallback:
//   - a "TALK" world prompt on the person the player faces (pressing the game's interact button opens the text
//     box addressed to them);
//   - the F3 menu's rows in the game's list menu (the pad's menu buttons work; keyboard arrows still do);
//   - map blips for contacts' homes and an upcoming meeting (experimental: off by default).
// VISE's text labels and prompt text are reported by ViceNet.asi at start ({"t":"ui"}).

var (
	nuiMu        sync.Mutex
	nuiLabels    bool // VISE::_SET_TEXT_LABEL is there (list menu rows need it)
	nuiPrompt    bool // VISE::_SET_INTERACTION_PROMPT_TEXT is there
	nuiReported  bool
	promptOn     string // ped with the TALK prompt
	promptLbl    string
	lmenuSig     string
	blipSigs     = map[int]string{}
	decorWorks   *bool
	nuiLastCheck time.Time
)

func nativeUIReport(labels, promptText bool) {
	nuiMu.Lock()
	nuiLabels, nuiPrompt, nuiReported = labels, promptText, true
	promptOn, lmenuSig = "", ""
	blipSigs = map[int]string{}
	nuiMu.Unlock()
	logf("native UI: text labels %v, prompt text %v", labels, promptText)
}

func decorReport(ok bool) {
	nuiMu.Lock()
	decorWorks = &ok
	nuiMu.Unlock()
	logf("game decorators on entities: %v", ok)
}

// nativeMenuOn: the F3 menu's rows go to the game's list menu instead of the overlay.
func nativeMenuOn() bool {
	nuiMu.Lock()
	defer nuiMu.Unlock()
	return C().NativeMenu && nuiLabels
}

func nativeUIStatus() map[string]any {
	nuiMu.Lock()
	defer nuiMu.Unlock()
	m := map[string]any{"reported": nuiReported, "text_labels": nuiLabels, "prompt_text": nuiPrompt, "prompt_on": promptOn}
	if decorWorks != nil {
		m["entity_decorators"] = *decorWorks
	}
	return m
}

// promptPressed: the player pressed the game's interact button on our TALK prompt.
func promptPressed(id string) {
	if id == "" || id == noID {
		return
	}
	// (2.0.21) a press that lands while the text box is open, or right after a message was sent, is the typing
	// itself (an E or F in the message, the Enter that sent it), not a new talk press.
	uiMu.Lock()
	busy := menuOpen || time.Since(lastTypedSend) < 1500*time.Millisecond
	uiMu.Unlock()
	if busy {
		return
	}
	if w := currentWorld(); w != nil && w.Player.Phone { // (2.1.18) the game's phone is out: that F wasn't TALK
		return
	}
	// (2.0.92) what TALK (F) does is a setting: "textbox" (default, as before 2.0.91): the text box opens with
	// them picked; "voice": they're picked as who you talk to by voice (and what you type next), no text box
	if C().TalkPromptMode != "voice" {
		openMenu(pgType)
		startTyping(id)
	} else {
		uiMu.Lock()
		typeTarget = id
		uiMu.Unlock()
		pickForVoice(id)
		c := C()
		hint := " (hold " + keyName(c.KeyPTT) + " and speak)"
		if c.AutoSpeech {
			hint = " (speak, then pause to send)"
		}
		uiTip("talkpick", "Voice chat: talking to "+npcName(id)+hint, 4)
	}
	docWrite("ui", "TALK prompt pressed on "+npcName(id))
}

// listMenuKey: a pad button on the game's list menu, as the key ViceNet's menu already understands.
func listMenuKey(k string, hi int) {
	vk := map[string]int{"up": vkUp, "down": vkDown, "accept": vkReturn, "back": vkBack}[k]
	if vk == 0 {
		return
	}
	uiKey(vk, true, 0)
	uiKey(vk, false, 0)
}

// listMenuRows: the rows of the open F3 page and the selected one (nil = no list page open).
func listMenuRows() ([]string, int) {
	c := C()
	uiMu.Lock()
	defer uiMu.Unlock()
	if !menuOpen {
		return nil, 0
	}
	switch cur() {
	case pgSettings, pgMain, pgHelp:
		var rows []string
		rows = append(rows, menuActions...)
		for _, sr := range settingRows {
			rows = append(rows, sr.label+": "+sr.get(&c))
		}
		return rows, cursor[pgSettings]
	case pgNPCs:
		var rows []string
		s := currentWorld()
		for _, p := range npcRows {
			d := 0.0
			if s != nil {
				d = s.distToPlayer(p)
			}
			rows = append(rows, fmt.Sprintf("%s (%.0f m)", npcName(p.ID), d))
		}
		return rows, cursor[pgNPCs]
	}
	return nil, 0
}

// syncNativeUI: runs with every snapshot and every menu change.
func syncNativeUI() {
	c := C()
	s := currentWorld()
	if s == nil || !isConnected() {
		return
	}
	nuiMu.Lock()
	reported, labels := nuiReported, nuiLabels
	nuiMu.Unlock()
	if !reported {
		return
	}
	// TALK prompt on the person faced, close, on foot, not fighting, text box closed
	want := ""
	if c.NativePrompt && !s.Player.Veh && !s.Player.Shooting && !playerReallyFighting(s) {
		uiMu.Lock()
		open := menuOpen
		uiMu.Unlock()
		if id := lookingAt(s); id != "" && !open {
			// (1.18) only when the player is really turned to them, close: the game shows one interaction at a
			// time, and a TALK prompt on someone standing by an elevator, a door or a shop counter took that
			// slot from the game's own prompt (calling the elevator stopped working)
			// (2.2.15) someone doing an idle animation ViceNet gave them (a job's person waiting with a smoke or their
			// phone), or anyone ViceNet keeps, gets TALK too: the F went missing on them. A stale "in a fight" flag
			// from the game (nobody to fight) doesn't hide it either.
			if p, ok := s.ped(id); ok && !p.Dead && !(p.Combat && inRealFight(s, p)) && !p.Flee && !p.Veh && p.Human && s.distToPlayer(p) < 2.6 && p.PC == 0 &&
				playerFacing(s, p) < 40 && s.Player.Speed < 2.5 && time.Since(promptBackoff()) > 20*time.Second &&
				(!p.Scen || promptThroughScenario(id)) && !seatsAround(s) {
				want = id
			}
		}
	}
	// (2.0.9) sticky: once the prompt is on someone it stays while you're still roughly with them (a little
	// further, a little more turned away), instead of dropping and re-registering on every small turn - a press
	// landing in that gap was lost, so talking could take two presses. Same person: same label too (a name
	// arriving mid-way used to re-register it as well).
	nuiMu.Lock()
	curOn, curLbl := promptOn, promptLbl
	nuiMu.Unlock()
	if curOn != "" && want != curOn && c.NativePrompt && !s.Player.Veh && !s.Player.Shooting && !playerReallyFighting(s) {
		uiMu.Lock()
		open := menuOpen
		uiMu.Unlock()
		if p, ok := s.ped(curOn); ok && !open && !p.Dead && !(p.Combat && inRealFight(s, p)) && !p.Flee && !p.Veh && s.distToPlayer(p) < 3.4 &&
			playerFacing(s, p) < 70 && s.Player.Speed < 3.5 {
			want = curOn
		}
	}
	lbl := ""
	if want != "" {
		lbl = promptLabel(want)
		if want == curOn && curLbl != "" {
			lbl = curLbl
		}
	}
	nuiMu.Lock()
	changed := want != promptOn || lbl != promptLbl
	promptOn, promptLbl = want, lbl
	nuiMu.Unlock()
	if changed {
		if want == "" {
			sendCmd("PROMPT", noID, "")
		} else {
			sendCmd("PROMPT", want, lbl)
		}
	}
	syncPrompt2(ctxTarget(s, want)) // (2.0.27) Persist / Manage in the game's corner menu for the person you face
	syncCompanionMenu(s)            // "Companion" beside the game's Greet / Taunt
	syncBags(s)                     // who holds the player's bag
	// the F3 menu in the game's list menu
	if c.NativeMenu && labels {
		rows, sel := listMenuRows()
		sig := ""
		if rows != nil {
			start := 0
			if sel > 6 {
				start = sel - 6
			}
			end := start + 12
			if end > len(rows) {
				end = len(rows)
			}
			if end-start < 12 && end-12 >= 0 {
				start = end - 12
			}
			vis := make([]string, 0, 12)
			for _, r := range rows[start:end] {
				vis = append(vis, strings.Map(func(r rune) rune {
					if r < 0x20 || r == 0x7F {
						return ' '
					}
					return r
				}, truncate(r, 60)))
			}
			sig = fmt.Sprintf("%d\t%s", sel-start, strings.Join(vis, "\x1f"))
		}
		nuiMu.Lock()
		old := lmenuSig
		lmenuSig = sig
		nuiMu.Unlock()
		if sig != old {
			if sig == "" {
				sendCmd("LMENU_CLOSE")
			} else {
				i := strings.IndexByte(sig, '\t')
				sendCmd("LMENU", sig[:i], sig[i+1:])
			}
		}
	}
	// map blips (experimental): contacts' homes, then the next meeting
	if time.Since(nuiLastCheck) > 5*time.Second {
		nuiLastCheck = time.Now()
		syncBlips(c.NativeBlips)
	}
}

func syncBlips(on bool) {
	want := map[int]string{}
	sendCompBlipLook() // (2.0.21)
	slot := 0
	if C().MeetupBlips && !viseMeetBlipsWorking() { // (2.0.21) every planned meetup, named, gone an hour after; (2.0.86) not when VISE's blips show them
		t := blipTypes[C().MeetupIcon]
		if t == 0 {
			t = blipTypes["location"]
		}
		for _, m := range meetupIcons() {
			if slot >= 10 {
				break
			}
			want[slot] = fmt.Sprintf("%.1f,%.1f,%.1f,%08x,%08x", m.X, m.Y, m.Z, t, blipColours["yellow"]) + "\t" + m.Label
			slot++
		}
	}
	for _, b := range bizBlips() { // (2.1.60) an IntelEngine event at one of your places
		if slot >= 12 {
			break
		}
		want[slot] = fmt.Sprintf("%s,%s,%s,%08x,%08x", b[0], b[1], b[2], blipTypes["objective"], blipColours["yellow"]) + "\t" + b[3]
		slot++
	}
	if b := livePinBlip(); b != nil && slot < 13 { // (2.1.61) someone's live location
		want[slot] = fmt.Sprintf("%s,%s,%s,%08x,%08x", b[0], b[1], b[2], blipTypes["objective"], blipColours["green"]) + "\t" + b[3]
		slot++
	}
	if on {
		for _, n := range allNPCs() {
			if slot >= 16 {
				break
			}
			if n.Bio != nil && n.Bio.Address != nil && !n.Bio.Address.Homeless && hasContact(n.Key) {
				a := n.Bio.Address
				want[slot] = fmt.Sprintf("%.1f,%.1f,%.1f", a.X, a.Y, a.Z)
				slot++
			}
		}
	}
	nuiMu.Lock()
	defer nuiMu.Unlock()
	for i := 0; i < 16; i++ {
		if want[i] != blipSigs[i] {
			if want[i] == "" {
				sendCmd("BLIP", fmt.Sprint(i), "off")
			} else {
				coords, name, _ := strings.Cut(want[i], "\t")
				sendCmd("BLIP", fmt.Sprint(i), coords, name)
			}
			if want[i] == "" {
				delete(blipSigs, i)
			} else {
				blipSigs[i] = want[i]
			}
		}
	}
}

// nativeMenuReady: VISE's text labels are there (no locking of uiMu: render() calls it).
func nativeMenuReady() bool {
	nuiMu.Lock()
	defer nuiMu.Unlock()
	return nuiLabels
}

// promptLabel (1.16.2): "TALK - MATEO" (the name ViceNet gave them).
func promptLabel(id string) string {
	name := npcName(id)
	if name == "" || name == "someone" {
		return "TALK"
	}
	l := "TALK - " + strings.ToUpper(asciiOnly(name))
	if len(l) > 60 {
		l = l[:60]
	}
	return l
}

// promptShowing: the game's TALK prompt is on someone (the overlay's name tag then stays off).
func promptShowing() bool {
	nuiMu.Lock()
	defer nuiMu.Unlock()
	return promptOn != ""
}

// playerFacing: the angle (degrees) between where the player's body faces and the ped.
func playerFacing(s *Snapshot, p Ped) float64 {
	h := s.Player.H * math.Pi / 180
	fx, fy := -math.Sin(h), math.Cos(h)
	dx, dy := p.X-s.Player.X, p.Y-s.Player.Y
	l := math.Hypot(dx, dy)
	if l < 0.01 {
		return 0
	}
	c := (dx*fx + dy*fy) / l
	return math.Acos(math.Max(-1, math.Min(1, c))) * 180 / math.Pi
}

// The interact key pressed while our TALK prompt was up but it didn't fire (the game's own interaction took the
// press: an elevator, a door, a vendor): no TALK prompt for 20 s, so the game's prompt is free.
var (
	promptBackMu sync.Mutex
	promptBackAt time.Time
)

func promptBackoff() time.Time {
	promptBackMu.Lock()
	defer promptBackMu.Unlock()
	return promptBackAt
}

func promptYield() {
	promptBackMu.Lock()
	promptBackAt = time.Now()
	promptBackMu.Unlock()
	nuiMu.Lock()
	had := promptOn != ""
	promptOn = ""
	nuiMu.Unlock()
	if had {
		sendCmd("PROMPT", noID, "")
	}
}

// seatsAround (1.27): someone within 3 m of the player is using a scenario (sitting, leaning, at a counter):
// there are chairs or other things to use here, and the game shows one interaction at a time, so ViceNet's
// TALK prompt would take the slot the game's "sit" needs. No TALK prompt there (F3 still talks).
func seatsAround(s *Snapshot) bool {
	for _, q := range s.Peds {
		if q.Scen && !q.Dead && s.distToPlayer(q) < 3 {
			return true
		}
	}
	return false
}

// (2.0.92) TALK (F) in "voice chat" mode: who your spoken lines go to.
var (
	voicePickMu sync.Mutex
	voicePickID string
	voicePickAt time.Time
)

func pickForVoice(id string) {
	voicePickMu.Lock()
	voicePickID, voicePickAt = id, time.Now()
	voicePickMu.Unlock()
}

// voicePicked: the person TALK picked for voice chat, while they're within talking range and it was picked or
// used in the last 2 minutes ("" = ViceNet decides from what you said).
func voicePicked() string {
	voicePickMu.Lock()
	defer voicePickMu.Unlock()
	if voicePickID == "" || time.Since(voicePickAt) > 2*time.Minute {
		return ""
	}
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(voicePickID)
	if !ok || p.Dead || s.distToPlayer(p) > nearbyR() {
		voicePickID = ""
		return ""
	}
	voicePickAt = time.Now() // talking keeps the pick
	return voicePickID
}

// promptThroughScenario (2.2.15): TALK shows on this person even while they're in an animation: ViceNet's own
// people (kept, staff, a job's person) and anyone ViceNet put in that animation.
func promptThroughScenario(id string) bool {
	n := npcSnapshot(id)
	if n.VNID != "" || n.Persistent {
		return true
	}
	return emotedRecently(id)
}

// playerReallyFighting (2.2.45): the game's combat flag on the player is often left on with nothing going on (it was
// set as he arrived at his gas station for a visit, "Jason is in a fight", with nobody fighting), and it hid TALK on
// everyone. It counts only with someone near really fighting (shooting, in a melee, or in combat with a threat).
func playerReallyFighting(s *Snapshot) bool {
	if s == nil || !s.Player.Combat {
		return false
	}
	for _, p := range s.Peds {
		if p.Dead || !p.Human || s.distToPlayer(p) > 60 || p.Follower || p.Guard {
			continue
		}
		// (2.2.57) never through the player's own flag: inRealFight counts "in combat with the player, the player
		// in combat" as a threat, so a stale flag on someone near kept the player's stale flag "real" and the other
		// way round, and everyone around went on as if a fight was on
		if p.Shoot || p.Mel || attackingPlayer(s, p) {
			return true
		}
	}
	return false
}

// staleCombatFilter (2.2.46): the game can leave the player's combat flag on long after a fight (or set it with
// nobody fighting at all). Driving around afterwards, every place you passed became "Jason is in a fight at …"
// (122 times in one minute), the narrator wrote of "his fight", and Tanya wouldn't get in the car "after you just
// threw hands". After 6 s of the flag with nobody near really fighting (nobody shooting, in a fist fight or in a
// real fight, you not shooting) it's off for everything in ViceNet; the moment someone fights, it's on again.
var staleCombatSince time.Time

func staleCombatFilter(s *Snapshot) {
	if s == nil || !s.Player.Combat || s.Player.Shooting || playerReallyFighting(s) {
		staleCombatSince = time.Time{}
		return
	}
	if staleCombatSince.IsZero() {
		staleCombatSince = s.At
	}
	if s.At.Sub(staleCombatSince) >= 6*time.Second {
		s.Player.Combat, s.Player.CombatGM = false, true
	}
}
