package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The ViceNet phone as an app inside the game phone (2.0.28), on VISE 0.4's phone app shell
// (scripts\lib\phone_app.luau). It is the F2 phone itself: the same pages (messages, a conversation, group
// settings, add by number), the same keys and the same actions, all still worked here in ViceNet.exe. Only the
// drawing moves: each time the phone's screen changes, its content goes to ViceNet.asi (APPPHONE) and
// scripts\vicenet_apps.luau draws it inside the game phone's screen rectangle. Without the shell (VISE before
// 0.4, or VISE's overlay drawing turned off) the F2 phone is ViceNet's own overlay as before.

var (
	appMu       sync.Mutex
	appKit      bool // the UI kit's Mods page has ViceNet's settings page
	appPhone    bool // the phone app shell is there and drawing
	appSeen     bool // the apps script answered at all
	phoneView   string
	phoneSent   = "\x00"
	gsNextCheck time.Time
)

// gameSettingsPageOn: the settings page is on the UI kit's Mods page (Up in the text box opens it).
func gameSettingsPageOn() bool {
	appMu.Lock()
	defer appMu.Unlock()
	return appKit
}

// gamePhoneOn: draw the F2 phone inside the game phone (setting on, and the Luau side able to).
// hudInGame (2.0.77): scripts\vicenet_apps.luau draws ViceNet's HUD in the game's own frame (VISE's HUD layer),
// so the overlay window draws nothing.
var hudInGame atomic.Bool

func gamePhoneOn() bool {
	appMu.Lock()
	ok := appPhone
	appMu.Unlock()
	return ok && C().GamePhone
}

func onAppBridge(line []byte) {
	var v struct {
		Kit   bool `json:"kit"`
		Phone bool `json:"phone"`
		HUD   bool `json:"hud"`
		Aud   bool `json:"aud"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	appMu.Lock()
	changed := !appSeen || v.Kit != appKit || v.Phone != appPhone
	appKit, appPhone, appSeen = v.Kit, v.Phone, true
	appMu.Unlock()
	if visAudio.Swap(v.Aud) != v.Aud {
		logf("NPC voices: %s", map[bool]string{true: "VISE's spatial audio in the game (from the speaker)", false: "ViceNet.exe's own playback"}[v.Aud && C().VISESpatialVoices])
	}
	if hudInGame.Swap(v.HUD) != v.HUD {
		logf("ViceNet's HUD (subtitles, text box, phone, notices): %s", map[bool]string{true: "drawn inside the game's frame (screenshots and streams have it)", false: "ViceNet's own overlay window"}[v.HUD])
		uiResend()
	}
	if changed {
		logf("in-game apps: settings page %s, phone app %s", map[bool]string{true: "on the Mods page", false: "not available (needs VISE 0.4's UI kit)"}[v.Kit],
			map[bool]string{true: "ready", false: "not available (needs VISE 0.4's phone_app and its overlay)"}[v.Phone])
		uiResend()
	}
}

// onAppEvent: something the player did on the game side; "s=key=value" is a setting changed on the page.
func onAppEvent(line []byte) {
	var v struct {
		E string `json:"e"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	logf("in-game page event: %s", v.E)       // (2.1.29) every one that arrives, to find settings that don't stick
	if strings.HasSuffix(v.E, "phone_open") { // (2.1.50) the ViceNet tile on the game phone's home grid
		go openPhoneFrom(true) // (2.1.59) no phone animation over the game's own phone
		return
	}
	if v.E == "phone_gone" { // put away with ViceNet on its display
		go phoneGone()
		return
	}
	if strings.HasPrefix(v.E, "s=") {
		kv := strings.SplitN(v.E[2:], "=", 2)
		if len(kv) == 2 {
			gameSettingChanged(strings.TrimSpace(kv[0]), strings.TrimSpace(kv[1]))
		}
	}
}

// onAppHello: a fresh ViceNet.asi has empty app blocks: send both again.
func onAppHello() {
	appMu.Lock()
	phoneSent = "\x00"
	appKit, appPhone, appSeen = false, false, false
	appMu.Unlock()
	sendGameSettingsPage(true)
}

// syncGameApps (from the UI loop): the phone's screen when it changed, and the settings rows now and then.
func syncGameApps() {
	uiMu.Lock()
	pv := phoneView
	uiMu.Unlock()
	appMu.Lock()
	send := pv != phoneSent
	phoneSent = pv
	appMu.Unlock()
	if send {
		sendCmd("APPPHONE", pv)
	}
	if time.Now().After(gsNextCheck) {
		gsNextCheck = time.Now().Add(time.Second)
		sendGameSettingsPage(false)
	}
}

func appStatus() map[string]any {
	appMu.Lock()
	defer appMu.Unlock()
	return map[string]any{"seen": appSeen, "kit": appKit, "phone": appPhone}
}

// ---- the phone's screen as rows: head "title, subtitle, hint, status", then one item per row (fields 0x1F,
// rows 0x1D). Items: c/C contact (C: the cursor's), r/R row, b/B button, f field, n note, m< m> message,
// e in-person note, t typing, i the text bar, @ / @! mention list.

func pvClean(s string) string {
	s = phoneAscii.Replace(emojiText(s)) // emoji and punctuation the phone's font does not have
	return strings.Map(func(c rune) rune {
		switch c {
		case 0x1D, 0x1E, 0x1F, '\t', '\n', '\r':
			return ' '
		}
		return c
	}, s)
}

func pvItem(f ...string) string {
	for i := range f {
		f[i] = pvClean(f[i])
	}
	return strings.Join(f, "\x1F")
}

func pvSel(on bool, k string) string {
	if on {
		return strings.ToUpper(k)
	}
	return k
}

// phoneViewLocked: the current phone page (uiMu held, like drawPhone).
func phoneViewLocked(now time.Time) string {
	var title, sub, hint string
	var items []string
	var hRole string // (2.1.61) the open thread's person's job for the player, and the manager mark
	var hMgr bool
	switch cur() {
	case pgPhone:
		title = "Messages"
		if phoneArchived {
			title = "Archived"
		}
		sub = "" // (2.0.65) the time is in the header (once)
		if len(phoneRows) == 0 {
			items = append(items, pvItem("n", "No contacts yet. Ask someone you get on with for their number. They show up here.", "dim"))
		}
		for i, c := range phoneRows {
			s := c.Last
			if c.Typing {
				s = "typing..."
			} else if s == "" {
				s = c.Label + " - " + c.Level
			}
			// (2.2.11) the list shows who has a mission out with you (the small tag), not their job: their role is
			// in the open thread's header only
			tag := ""
			if questFromKey(c.Key) {
				tag = "Mission"
			}
			items = append(items, pvItem(pvSel(i == cursor[pgPhone], "c"), c.Name, phoneText(s), fmt.Sprint(c.Unread), tag, "0"))
		}
		hint = "Up/Down choose · Enter open · Del remove · Backspace close"
	case pgGroup:
		title = "New group"
		if grpEditID != "" {
			title = "Group settings"
		}
		c := cursor[pgGroup]
		name := string(grpEditName)
		if name == "" {
			name = "(type a name)"
		}
		items = append(items, pvItem(pvSel(c == 0, "r"), "Name: "+name, ""))
		for i, r := range grpEditRows {
			box := "[  ]"
			if grpEditSel[r.Key] {
				box = "[x]"
			}
			items = append(items, pvItem(pvSel(c == i+1, "r"), box+" "+r.Name, ""))
		}
		btn := "Save"
		if grpEditID == "" {
			btn = "Create group"
		}
		items = append(items, pvItem(pvSel(c == len(grpEditRows)+1, "b"), btn))
		hint = "Enter: add/remove - type the name - Backspace: back"
	case pgAddNum:
		title = "Add contact"
		d := string(addNum)
		if len(d) == 10 {
			d = formatPhone(d)
		}
		items = append(items, pvItem("f", d, "Phone number"))
		if addNumMsg != "" && now.Before(addNumMsgUntil) {
			col := "good"
			if addNumMsg == "Save failed" {
				col = "warn"
			}
			items = append(items, pvItem("n", addNumMsg, col))
		}
		hint = "Numbers only - Enter: save - Backspace: back"
	case pgThread:
		grp := groupByKey(phoneKey)
		if grp != nil {
			title = grp.Name
			sub = "You, " + strings.Join(memberNames(grp.Members), ", ")
			hint = "Enter send · @ mention · Tab members · /l location · Backspace back"
		} else {
			n, _ := personaByKey(phoneKey)
			title = n.Name
			sub = phoneOf(phoneKey) + " - " + relationLevel(getRelation(phoneKey, "player"))
			if n.Deceased {
				sub = "Died " + n.DiedAt.Format("Jan 2") + " - archived"
			} else {
				hRole, hMgr = staffTag(phoneKey)
			}
			hint = "Enter send · Up/Down scroll · /l your location · Backspace back"
			if _, _, live := liveOfferIn(phoneKey); live && len(phoneTyped) == 0 {
				hint = "Left/Right: Accept / Deny / Deny (Silent) · Enter choose" // (2.2.5)
			}
		}
		if phoneScroll > 0 {
			items = append(items, pvItem("n", fmt.Sprintf("(%d newer below)", phoneScroll), "dim"))
		}
		msgs := stamped(forPlayer(thread(phoneKey))) // (2.2.23)
		if phoneFromTile {
			msgs = phoneParts(msgs)
		}
		end := len(msgs) - phoneScroll
		if end < 0 {
			end = 0
		}
		start := end - 40
		if start < 0 {
			start = 0
		}
		var ms []string
		size := 0
		for i := end - 1; i >= start; i-- { // newest first, so the cap drops the oldest
			m := msgs[i]
			txt := phoneText(m.Text)
			if grp != nil && m.From == "npc" {
				txt = strings.Fields(hrtName(m.Who) + " x")[0] + ": " + txt
			}
			k := "m<"
			switch m.From {
			case "player":
				k = "m>"
			case "event":
				k = "e"
			}
			stamp := ""
			if m.From != "event" && m.Stamp != "" && (i == 0 || msgs[i-1].From != m.From || msgs[i-1].Stamp != m.Stamp) {
				stamp = m.Stamp
			}
			act := ""
			if m.Action != "" {
				act = strings.ReplaceAll(m.Action, "MeetPlayer: ", "Meeting at ")
			}
			it := pvItem(k, txt, stamp, act)
			if size+len(it) > 12000 {
				break
			}
			size += len(it) + 1
			// (2.2.5) a text that offers a quest: the job under it, and the three buttons while it waits on you
			// (kept in reverse here: the list is turned the right way round below)
			if m.Quest != "" {
				if ql, live := questCardLines(m.Quest); len(ql) > 0 {
					sel := questSel
					if sel < 0 && live {
						sel = 0 // (2.2.7) one button is always shown selected: Accept until you move
					}
					ms = append(ms, pvItem("q", strings.Join(ql, " · "), b01(live), fmt.Sprint(sel)))
				}
			}
			ms = append(ms, it)
		}
		for i := len(ms) - 1; i >= 0; i-- {
			items = append(items, ms[i])
		}
		phoneMu.Lock()
		typing := phoneTyping[phoneKey]
		phoneMu.Unlock()
		if typing && phoneScroll == 0 {
			items = append(items, pvItem("t", "", ""))
		}
		items = append(items, pvItem("i", string(phoneTyped), "Text message"))
		if mentionOn && grp != nil {
			for i, k := range grp.Members {
				items = append(items, pvItem(map[bool]string{true: "@!", false: "@"}[i == mentionIdx], hrtName(k)))
			}
		}
	}
	st := ""
	if status != "" && now.Before(statusTill) {
		st = status
	}
	// (2.0.76) the chosen language: the screen's title, hint and status, and its buttons and notes (not names,
	// contacts or messages)
	for i, it := range items {
		f := strings.Split(it, "\x1F")
		if len(f) >= 2 && (f[0] == "b" || f[0] == "B" || f[0] == "n") {
			f[1] = tr(f[1])
			items[i] = strings.Join(f, "\x1F")
		}
	}
	title, hint, st = tr(title), tr(hint), tr(st)
	// (2.1.51) where the phone's glass is (0..1 of the window: "x y w h"), when set by hand in Settings; empty: the
	// measured places (on foot, at a wheel, Jason or Lucia) in the script
	c := C()
	items = append(items, pvItem("g", c.PhoneGlassFoot, c.PhoneGlassCar, c.PhoneGlassFP))
	return strings.Join(append([]string{pvItem(title, sub, hint, st, gameClock(), asciiOnly(hRole), b01(hMgr), b01(phoneFromTile))}, items...), "\x1D") // (2.0.65) + the time; (2.1.61) + role, manager
}
