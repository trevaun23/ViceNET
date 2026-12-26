package main

import (
	"fmt"
	"hash/fnv"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The in-game UI. ViceNet.asi draws whatever list of rectangles and text this sends (FRAME ... END);
// it forwards keys, and every key while the menu is open (then the game doesn't get them).

const (
	// GTA VI's HUD look (1.5): charcoal-navy panels with a thin light border, white text with a soft shadow,
	// the HUD's teal as the accent (health/energy bar), BuckMe purple for money.
	colHeader = 0x161A22F4
	colBody   = 0x0F1218E6
	colSel    = 0x2B3644F2
	colText   = 0xECEEF2FF
	colDim    = 0x9CA3AFFF
	colAccent = 0x5DE0C9FF
	colBorder = 0x454B58C8
	colBuck   = 0x6A3FC8FF
	colWarn   = 0xFF8A8AFF
	colGood   = 0x8CF0A8FF
	vkBack    = 0x08
	vkTab     = 0x09
	vkReturn  = 0x0D
	vkEscape  = 0x1B
	vkLeft    = 0x25
	vkUp      = 0x26
	vkRight   = 0x27
	vkDown    = 0x28
	vkDelete  = 0x2E
)

var (
	phoneDelArm string // (1.31) the row a first Delete armed
	phoneDelAt  time.Time
)

type page int

const (
	pgMain page = iota
	pgNPCs
	pgType
	pgSettings
	pgHelp
	pgPhone  // the ViceNet phone: contacts
	pgThread // a text conversation
	pgAsk    // 1.23: a yes/no question in the text box (a follower asking permission)
	pgGroup  // 1.23: a group chat's settings (name, members) / a new group
	pgAddNum // 1.23: add a contact by typing their number
	pgForm   // 2.1.60: a form (hire, fire, role, raise)
)

type subtitle struct {
	vol       string // 1.17: shout (name in orange, ends with !), whisper (dim), self (muttering)
	id        string // the speaking NPC (overhead subtitles)
	who, text string
	color     uint32
	until     time.Time
	start     time.Time // 1.31: when it went up (long overhead lines page through as they're spoken)
}

var (
	uiMu           sync.Mutex
	menuOpen       bool
	stack          []page
	cursor         = map[page]int{}
	typed          []rune
	typeTarget     string
	npcRows        []Ped
	subs           []subtitle
	status         string
	statusTill     time.Time
	dirtyCh        = make(chan struct{}, 1)
	lastFrame      uint64
	lastNPCRefresh time.Time
	pttHeld        bool
	phoneKey       string // the open conversation
	phoneTyped     []rune
	phoneScroll    int
	phoneRows      []Contact
)

// phoneViewing: the player has this conversation open on the ViceNet phone right now.
func phoneViewing(key string) bool {
	uiMu.Lock()
	defer uiMu.Unlock()
	return menuOpen && cur() == pgThread && phoneKey == key
}

func openPhone() { openPhoneFrom(false) }

// openPhoneFrom (2.1.59): fromGamePhone = opened from the ViceNet tile on the game's own phone. The "hold a
// phone" animation (phone_anim) is never started then: it's a scenario task, and starting it took the game's
// phone task away, so the handset (and ViceNet's app on it) vanished the moment the tile was tapped (seen in the
// VISE log: "phone_open", then "the handset isn't held up"). Closing it cleared the player's tasks the same way.
func openPhoneFrom(fromGamePhone bool) {
	go devBridgePhoneCheck() // (2.1.51) a picture of where the app sits, once a session (DevBridge on)
	rows := phoneList()
	uiMu.Lock()
	if !fromGamePhone && !phoneAnimOn && C().PhoneAnim {
		// off by default since 1.6: the animation brings up the game's own phone, which ViceNet can't fill
		phoneAnimOn = true
		sendCmd("PHONEANIM", "1", fmt.Sprint(bestPhoneScenario()))
	}
	menuOpen = true
	phoneFromTile = fromGamePhone
	stack = []page{pgPhone}
	phoneRows = rows
	if cursor[pgPhone] >= len(rows) {
		cursor[pgPhone] = 0
	}
	uiMu.Unlock()
	sendCmd("CAPTURE", "1")
	uiDirty()
}

func openThread(key string) {
	uiMu.Lock()
	phoneKey, phoneTyped, phoneScroll = key, nil, 0
	if len(stack) == 0 || stack[len(stack)-1] != pgThread {
		stack = append(stack, pgThread)
	}
	uiMu.Unlock()
	markRead(key)
	uiDirty()
}

// isPhonePage: the phone and its sub-pages (1.25: group settings and add-by-number were missing, so Enter
// on them fell through to the text box).
func isPhonePage(p page) bool { return p == pgPhone || p == pgThread || p == pgGroup || p == pgAddNum }

func keyPhone(p page, vk int, ch rune) {
	switch p {
	case pgPhone:
		rows := phoneList()
		uiMu.Lock()
		phoneRows = rows
		uiMu.Unlock()
		switch vk {
		case vkBack, vkEscape:
			if phoneArchived && vk == vkBack {
				phoneArchived = false // (2.0.5) out of the archived chats
				rows = phoneList()
				uiMu.Lock()
				phoneRows, cursor[pgPhone] = rows, 0
				uiMu.Unlock()
				uiDirty()
				return
			}
			phoneArchived = false
			closeMenu()
			return
		case vkDelete:
			// (1.31) Delete twice: remove the contact / delete the group chat under the cursor
			uiMu.Lock()
			i := cursor[pgPhone]
			uiMu.Unlock()
			if i < 0 || i >= len(rows) || rows[i].Key == "newgroup" || rows[i].Key == "addnum" || rows[i].Key == "archived" || rows[i].Key == "archback" {
				return
			}
			k := rows[i].Key
			if phoneDelArm != k || time.Since(phoneDelAt) > 4*time.Second {
				phoneDelArm, phoneDelAt = k, time.Now()
				what := "remove " + rows[i].Name + " from contacts"
				if isGroupKey(k) {
					what = "delete the group \"" + rows[i].Name + "\""
				}
				setStatus("Press Delete again to "+what, 4*time.Second)
				uiDirty()
				return
			}
			phoneDelArm = ""
			var err error
			if isGroupKey(k) {
				err = deleteGroup(k)
			} else {
				err = removeContact(k)
			}
			if err != nil {
				setStatus(err.Error(), 4*time.Second)
			}
			rows = phoneList()
			uiMu.Lock()
			phoneRows = rows
			if cursor[pgPhone] >= len(rows) {
				cursor[pgPhone] = len(rows) - 1
			}
			uiMu.Unlock()
			uiDirty()
			return
		}
		keyList(pgPhone, len(rows), vk, func(i int) {
			if rows[i].Key == "archived" || rows[i].Key == "archback" {
				phoneArchived = rows[i].Key == "archived"
				nr := phoneList()
				uiMu.Lock()
				phoneRows, cursor[pgPhone] = nr, 0
				uiMu.Unlock()
				uiDirty()
				return
			}
			if rows[i].Key == "newgroup" {
				openGroupEdit("")
				return
			}
			if rows[i].Key == "addnum" {
				uiMu.Lock()
				addNum, addNumMsg = nil, ""
				stack = append(stack, pgAddNum)
				uiMu.Unlock()
				uiDirty()
				return
			}
			openThread(rows[i].Key)
		})
	case pgGroup:
		keyGroupEdit(vk, ch)
	case pgAddNum:
		keyAddNum(vk, ch)
	case pgThread:
		uiMu.Lock()
		// (1.23) the @ picker in a group chat
		if mentionOn {
			g := groupByKey(phoneKey)
			n := 0
			if g != nil {
				n = len(g.Members)
			}
			switch {
			case vk == vkUp && mentionIdx > 0:
				mentionIdx--
			case vk == vkDown && mentionIdx < n-1:
				mentionIdx++
			case vk == vkReturn || vk == vkTab:
				if g != nil && mentionIdx < n {
					name := strings.Fields(hrtName(g.Members[mentionIdx]))
					if len(name) > 0 {
						phoneTyped = append(phoneTyped, []rune(name[0]+" ")...)
					}
				}
				mentionOn = false
			case vk == vkBack || vk == vkEscape:
				mentionOn = false
				if len(phoneTyped) > 0 && phoneTyped[len(phoneTyped)-1] == '@' {
					phoneTyped = phoneTyped[:len(phoneTyped)-1]
				}
			}
			uiMu.Unlock()
			uiDirty()
			return
		}
		if vk == vkTab && isGroupKey(phoneKey) {
			id := strings.TrimPrefix(phoneKey, groupPrefix)
			uiMu.Unlock()
			openGroupEdit(id)
			return
		}
		if (vk == vkLeft || vk == vkRight || vk == vkReturn) && questKey(vk) { // (2.2.5) a quest offer's buttons
			uiMu.Unlock()
			uiDirty()
			return
		}
		// (2.2.45) editing keys in the phone's text box too (a Backspace with nothing typed still goes back)
		if ctrlHeld() || vk == vkHome || vk == vkEnd || vk == vkDelete || (shiftHeld() && (vk == vkLeft || vk == vkRight || vk == vkInsert)) || (vk == vkBack && len(phoneTyped) > 0) {
			if editKey(&phoneTyped, &phoneEdit, vk, ch, 300) {
				uiMu.Unlock()
				uiDirty()
				return
			}
		}
		switch {
		case vk == vkEscape || (vk == vkBack && len(phoneTyped) == 0):
			stack = []page{pgPhone}
			uiMu.Unlock()
			rows := phoneList()
			uiMu.Lock()
			phoneRows = rows
		case vk == vkBack:
			phoneTyped = phoneTyped[:len(phoneTyped)-1]
		case vk == vkUp:
			phoneScroll++
		case vk == vkDown:
			if phoneScroll > 0 {
				phoneScroll--
			}
		case vk == vkReturn:
			text, key := strings.TrimSpace(string(phoneTyped)), phoneKey
			text = fillLocation(text) // (2.0.64) "/l": your location
			phoneTyped, phoneScroll = nil, 0
			uiMu.Unlock()
			if text != "" {
				go func() {
					var err error
					if isGroupKey(key) && (strings.HasPrefix(strings.ToLower(text), "/name ") || strings.HasPrefix(strings.ToLower(text), "/rename ")) {
						// (1.27) rename the group from its thread
						renameGroup(strings.TrimPrefix(key, groupPrefix), strings.TrimSpace(text[strings.Index(text, " ")+1:]))
						uiDirty()
					} else if isGroupKey(key) {
						err = playerTextsGroup(key, text)
					} else {
						err = playerTexts(key, text, "phone", false)
					}
					if err != nil {
						setStatus(err.Error(), 4*time.Second)
					}
				}()
			}
			uiDirty()
			return
		case ch >= 0x20 && len(phoneTyped) < 300:
			questSel = -1
			phoneEdit.insert(&phoneTyped, []rune{ch}, 300) // (2.2.45) at the cursor, replacing the selection
			if ch == ' ' {
				phoneTyped = fillLocationTyped(phoneTyped) // (2.0.64) "/l " becomes your location
			}
			if ch == '@' && isGroupKey(phoneKey) {
				mentionOn, mentionIdx = true, 0
			}
		}
		uiMu.Unlock()
		uiDirty()
	}
}

func uiDirty() {
	select {
	case dirtyCh <- struct{}{}:
	default:
	}
}

func cur() page {
	if len(stack) == 0 {
		return pgMain
	}
	return stack[len(stack)-1]
}

// setStatus (1.22): a tip in the game's own HUD (listening, transcribing); "" takes it down.
func setStatus(s string, d time.Duration) {
	if strings.Contains(s, errAIOff.Error()) || strings.Contains(s, errGameIdle.Error()) {
		return // (2.2.29) nothing on screen about the AI being off
	}
	uiTip("status", strings.TrimLeft(s, "● "), d.Seconds())
}

func showSubtitle(who, text string, color uint32) { showSubtitleFor("", who, text, color) }

// showSubtitleFor: a subtitle for a line an NPC (id) says: above their head when they're on screen and
// overhead subtitles are on, else at the bottom.
func showSubtitleFor(id, who, text string, color uint32) { showSubtitleV(id, who, text, color, "") }

const colShout = 0xFF8A1EFF // orange: the name of someone shouting

func showSubtitleV(id, who, text string, color uint32, vol string) {
	if c := C(); c.SubtitleMode == "off" || (c.SubtitleMode == "npc" && who == "You") || (!c.Subtitles && who != "You") {
		return // (1.23) subtitles off altogether / only NPC lines
	}
	if color == 0 {
		color = colText
	}
	text = normalizeRP(text)
	d := time.Duration(2500+60*len([]rune(text))) * time.Millisecond
	// (2.0.23) an NPC close by and on screen keeps their line above their head; the game's own subtitles are for
	// everyone else (and the player)
	// (2.0.41) your own lines are always drawn by ViceNet at the bottom of the screen: in the game's subtitle
	// queue they were pushed out at once by the game's own lines (the voice sampling, the person answering)
	mine := id == "" && (who == "You" || strings.HasPrefix(who, playerName()))
	if ws := currentWorld(); id != "" && nearSpeaker(ws, id) {
		// falls through to the overhead line
	} else if w := who; !mine && nativeSubtitle(func() string {
		switch vol {
		case "whisper":
			return w + " (whispering)"
		case "self":
			return w + " (to themselves)"
		case "phone":
			return w + " (on the phone)"
		}
		return w
	}(), text, d) {
		return // (2.0.20) the game's own subtitles
	}
	uiMu.Lock()
	if id != "" {
		// (1.16.2) one line over a head at a time: the new line replaces what that person said before
		keep := subs[:0]
		for _, x := range subs {
			if x.id != id {
				keep = append(keep, x)
			}
		}
		subs = keep
	}
	switch vol {
	case "whisper":
		if color == colText {
			color = 0xB4B4B4FF
		}
		if who != "" {
			who += " (whispering)"
		}
	case "self":
		if who != "" {
			who += " (to themselves)"
		}
	case "phone":
		if who != "" {
			who += " (on the phone)"
		}
	}
	subs = append(subs, subtitle{id: id, who: who, text: text, color: color, until: time.Now().Add(d), vol: vol, start: time.Now()})
	if len(subs) > 3 {
		subs = subs[len(subs)-3:]
	}
	uiMu.Unlock()
	uiDirty()
}

// subtitleUntil keeps the newest subtitle up at least d (while its audio plays).
func subtitleUntil(d time.Duration) {
	uiMu.Lock()
	if len(subs) > 0 {
		t := time.Now().Add(d)
		if t.After(subs[len(subs)-1].until) {
			subs[len(subs)-1].until = t
		}
	}
	uiMu.Unlock()
}

// pausePageOn (2.1.81): ViceNet's settings were opened from the game's pause menu (its "ViceNet Settings" row)
var pausePageOn atomic.Bool

func openMenu(p page) {
	uiMu.Lock()
	menuOpen = true
	// The text box at the bottom is always the first thing; Up opens the menu above it, Left/Right pick who you talk to.
	if !menuOpen || len(stack) == 0 {
		typed, typeTarget = nil, ""
	}
	stack = []page{pgType}
	if p != pgType && p != pgMain {
		stack = append(stack, p)
	}
	uiMu.Unlock()
	if p == pgNPCs {
		refreshNPCRows(true)
	}
	sendCmd("CAPTURE", "1")
	uiDirty()
}

var phoneAnimOn bool

// lastTypedSend: when a message from the text box was last sent (a talk press right after it is ignored).
var lastTypedSend time.Time

func closeMenu() {
	uiMu.Lock()
	pickOn, optsOn = false, false
	if phoneAnimOn {
		phoneAnimOn = false
		sendCmd("PHONEANIM", "0")
	}
	menuOpen = false
	phoneFromTile = false
	stack = nil
	typed = nil
	uiMu.Unlock()
	sendCmd("CAPTURE", "0")
	if pausePageOn.Swap(false) { // (2.1.81) opened from the pause menu: its focus goes back to the ViceNet Settings row
		sendCmd("PAUSEPAGE", "0")
	}
	uiDirty()
}

func refreshNPCRows(selectBest bool) {
	s := currentWorld()
	var rows []Ped
	if s != nil {
		for _, p := range s.Peds {
			if p.Human && !p.Dead {
				rows = append(rows, p)
			}
		}
		sort.Slice(rows, func(i, j int) bool { return s.distToPlayer(rows[i]) < s.distToPlayer(rows[j]) })
		if len(rows) > 12 {
			rows = rows[:12]
		}
	}
	uiMu.Lock()
	prevSel := ""
	if c := cursor[pgNPCs]; c < len(npcRows) {
		prevSel = npcRows[c].ID
	}
	npcRows = rows
	cursor[pgNPCs] = 0
	if selectBest {
		if t, ok := pickTarget(s, 15); ok {
			prevSel = t.ID
		}
	}
	for i, r := range rows {
		if r.ID == prevSel {
			cursor[pgNPCs] = i
		}
	}
	uiMu.Unlock()
}

var phoneWasOut, phoneHintShown bool

func uiOnSnapshot() {
	// (1.22) the game's phone came out: the game's hint box points at ViceNet's Messages
	if s := currentWorld(); s != nil {
		// (2.0.14) once a session: the game's hint box opening with the phone slowed the phone's own UI down.
		// (2.1.65) points at the ViceNet app on the phone (the F2 key is gone)
		if s.Player.Phone && !phoneWasOut && !phoneHintShown {
			phoneHintShown = true
			t := "Your texts with ViceNet contacts are in the ViceNet app on this phone."
			if un := unreadTotal(); un > 0 {
				t = fmt.Sprintf("ViceNet app: %d unread message(s) from your contacts.", un)
			}
			uiHintMsg(t)
		}
		phoneWasOut = s.Player.Phone
	}
	uiMu.Lock()
	open, p := menuOpen, cur()
	uiMu.Unlock()
	if open && (p == pgNPCs || p == pgMain) && time.Since(lastNPCRefresh) > time.Second {
		lastNPCRefresh = time.Now()
		refreshNPCRows(false)
		uiDirty()
	}
}

// ---------------------------------------------------------------- settings rows

type setting struct {
	label string
	get   func(c *Config) string
	step  func(c *Config, dir int)
}

func onOff(b bool) string {
	if b {
		return "On"
	}
	return "Off"
}

func cycleInt(v int, opts []int, dir int) int {
	i := 0
	for k, o := range opts {
		if o == v {
			i = k
		}
	}
	i = (i + dir + len(opts)) % len(opts)
	return opts[i]
}

// npcTalkKeys (2.1.36): the choices for "talk to the person you face" (F: the game's TALK prompt)
var npcTalkKeys = []int{0x46, 0x45, 0x47, 0x48, 0x54, 0x59, 0x55, 0x4A, 0x4B, 0x42, 0x4E, 0x5A, 0x58, 0x43, 0x56}

var bindKeys = []int{0x72, 0x70, 0x71, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7A, 0x7B, 0x4E, 0x42, 0x54, 0x59, 0x55, 0x4A, 0x4B, 0x14, 0xC0, 0x24, 0x2D, 0x2E, 0x21, 0x22}

func cycleKey(v int, d int, allowNone bool) int {
	opts := bindKeys
	if allowNone {
		opts = append([]int{0}, bindKeys...)
	}
	return cycleInt(v, opts, d)
}

func keyLabelOrNone(v int) string {
	if v == 0 {
		return "none"
	}
	return keyName(v)
}

var settingRows = []setting{
	{"Key: text box & menu", func(c *Config) string { return keyName(c.KeyMenu) }, func(c *Config, d int) { c.KeyMenu = cycleKey(c.KeyMenu, d, false) }},
	{"Key: continue the scene", func(c *Config) string { return keyLabelOrNone(c.KeyContinue) }, func(c *Config, d int) { c.KeyContinue = cycleKey(c.KeyContinue, d, true) }},
	{"Key: push-to-talk (hold)", func(c *Config) string { return keyLabelOrNone(c.KeyPTT) }, func(c *Config, d int) { c.KeyPTT = cycleKey(c.KeyPTT, d, true) }},
	{"Key: extra text-box key", func(c *Config) string { return keyLabelOrNone(c.KeyTalk) }, func(c *Config, d int) { c.KeyTalk = cycleKey(c.KeyTalk, d, true) }},
	{"Key: talk to the person you face", func(c *Config) string {
		k := c.KeyNPCTalk & 0xFF
		if k == 0 {
			k = 0x46
		}
		return keyName(k)
	}, func(c *Config, d int) { // (2.1.36)
		c.KeyNPCTalk = cycleInt(c.KeyNPCTalk, npcTalkKeys, d)
	}},
	{"Mute vanilla lines of", func(c *Config) string {
		return map[string]string{"persistent": "persistent NPCs", "talked": "NPCs you talked to", "all": "everyone", "none": "nobody"}[c.VanillaMute]
	}, func(c *Config, d int) {
		opts := []string{"persistent", "talked", "all", "none"}
		i := 0
		for k, o := range opts {
			if o == c.VanillaMute {
				i = k
			}
		}
		c.VanillaMute = opts[(i+d+len(opts))%len(opts)]
		c.MuteVanillaSpeech = c.VanillaMute != "none"
	}},
	{"Mute NPC pain sounds", func(c *Config) string { return onOff(c.MutePain) }, func(c *Config, d int) { c.MutePain = !c.MutePain }},
	{"Game Master conversations", func(c *Config) string { return onOff(c.GameMaster) }, func(c *Config, d int) { c.GameMaster = !c.GameMaster }},
	{"Game Master every", func(c *Config) string { return fmt.Sprintf("~%d s", c.GMInterval) }, func(c *Config, d int) {
		c.GMInterval = cycleInt(c.GMInterval, []int{30, 60, 90, 120, 180, 300}, d)
	}},
	{"Narrate big events", func(c *Config) string { return onOff(c.Narration) }, func(c *Config, d int) { c.Narration = !c.Narration }},
	{"Speak narration aloud", func(c *Config) string { return onOff(c.NarrationSpoken) }, func(c *Config, d int) { c.NarrationSpoken = !c.NarrationSpoken }},
	{"Witnesses react to events", func(c *Config) string { return onOff(c.WitnessReactions) }, func(c *Config, d int) { c.WitnessReactions = !c.WitnessReactions }},
	{"NPC actions", func(c *Config) string { return onOff(c.ActionsEnabled) }, func(c *Config, d int) { c.ActionsEnabled = !c.ActionsEnabled }},
	{"Embedded actions (1 AI call)", func(c *Config) string { return onOff(c.EmbeddedActions) }, func(c *Config, d int) { c.EmbeddedActions = !c.EmbeddedActions }},
	{"Several actions per line", func(c *Config) string { return onOff(c.ActionScaffold) }, func(c *Config, d int) { c.ActionScaffold = !c.ActionScaffold }},
	{"Most actions per line", func(c *Config) string { return fmt.Sprint(c.ActionScaffoldMax) }, func(c *Config, d int) { c.ActionScaffoldMax = cycleInt(c.ActionScaffoldMax, []int{2, 3, 4, 5}, d) }},
	{"Subtitles", func(c *Config) string { return onOff(c.Subtitles) }, func(c *Config, d int) { c.Subtitles = !c.Subtitles }},
	{"NPC voices", func(c *Config) string { return ttsLabel(c.TTSEngine) }, func(c *Config, d int) {
		opts := []string{"windows", "piper", "openai", "elevenlabs", "inworld", "gemini", "off"}
		i := 0
		for k, o := range opts {
			if o == c.TTSEngine {
				i = k
			}
		}
		c.TTSEngine = opts[(i+d+len(opts))%len(opts)]
	}},
	{"Voice volume", func(c *Config) string { return fmt.Sprintf("%.0f%%", c.Volume*100) }, func(c *Config, d int) {
		v := int(c.Volume*100+0.5) + d*10
		if v < 10 {
			v = 10
		}
		if v > 150 {
			v = 150
		}
		c.Volume = float64(v) / 100
	}},
	{"Nearby (AI lines)", func(c *Config) string { return fmt.Sprintf("%.0f m", c.NearbyRadius) }, func(c *Config, d int) {
		c.NearbyRadius = float64(cycleInt(int(c.NearbyRadius), []int{8, 12, 16, 20, 25, 30, 40}, d))
	}},
	{"Hearing radius", func(c *Config) string { return fmt.Sprintf("%.0f m", c.HearingRadius) }, func(c *Config, d int) {
		c.HearingRadius = float64(cycleInt(int(c.HearingRadius), []int{10, 15, 20, 30, 45}, d))
	}},
	{"Temperature", func(c *Config) string {
		if c.MetricTemperature {
			return "°C"
		}
		return "°F"
	}, func(c *Config, d int) { c.MetricTemperature = !c.MetricTemperature }},
}

func ttsLabel(e string) string {
	switch e {
	case "windows":
		return "Windows voices"
	case "openai":
		return "OpenAI-compatible"
	case "elevenlabs":
		return "ElevenLabs (voice cloning)"
	case "inworld":
		return "Inworld (voice cloning)"
	case "gemini":
		return "Gemini TTS (Google)"
	case "piper":
		return "Piper (free, local)"
	case "pockettts":
		return "Pocket-TTS (free, local, CPU)"
	}
	return "Off (subtitles only)"
}

// The menu (Up from the text box): two actions, then the settings.
var menuActions = []string{"Talk to someone specific  >", "Phone: Messages  >", "Start an NPC conversation now (Game Master)", "Continue the scene (the next person speaks)"}

func menuLen() int { return len(menuActions) + len(settingRows) }

// ---------------------------------------------------------------- keys

func uiKey(vk int, down bool, ch rune) {
	c := C()
	if down {
		modKeyDown(vk) // (2.0.21) another mod's hotkey (Kidnap & Ransom, Crime Syndicate)?
	}
	uiMu.Lock()
	open, p := menuOpen, cur()
	uiMu.Unlock()
	if open && p == pgForm { // (2.1.60) a form takes every key while it's up
		if down {
			keyForm(vk, ch)
		}
		return
	}

	// (2.0.8) the car-control menu (opened from the real radio-wheel hotkey while a passenger) takes every
	// key while it's up, same as the game's own wheel would - whether or not ViceNet's own menu is open.
	if down && carMenuKey(vk) {
		return
	}

	// Push-to-talk works everywhere except while typing.
	if (keyIs(vk, c.KeyPTT) || (pttHeld && c.KeyPTT != 0 && vk == c.KeyPTT&0xFF)) && !(open && (p == pgType || p == pgThread || p == pgGroup || p == pgAddNum)) {
		if down && !pttHeld {
			pttHeld = true
			pttDown()
		} else if !down && pttHeld {
			pttHeld = false
			pttUp()
		}
		return
	}
	if !down {
		return
	}
	// (2.0.87) ViceNet's settings page in the game, on its own key (it was only on the shared Mods page, F10).
	// Pressed again it closes. Not while typing.
	if keyIs(vk, c.KeyGameMenu) && c.KeyGameMenu != 0 && !(open && (p == pgType || p == pgThread || p == pgGroup || p == pgAddNum)) {
		if gameSettingsPageOn() {
			if open {
				closeMenu()
			}
			sendCmd("APPOPEN")
		} else {
			uiNote("info", "ViceNet", "The settings page in the game needs VISE's UI kit (VISE 0.4 or later). Everything is on the dashboard too.")
		}
		return
	}
	if keyIs(vk, c.KeyContinue) && c.KeyContinue != 0 && !open {
		go continueScene()
		return
	}
	if keyIs(vk, c.KeyPhone) && c.KeyPhone != 0 && !(open && (p == pgThread || p == pgGroup || p == pgAddNum)) && !(open && p == pgType) {
		if open && isPhonePage(p) {
			closeMenu()
		} else {
			openPhone()
		}
		return
	}
	if open && p == pgAsk {
		switch vk {
		case vkReturn, 'Y':
			answerAsk(true)
		case vkBack, vkEscape, 'N':
			answerAsk(false)
		}
		return
	}
	// (2.1.37) typing: a key that types a character (a letter you bound, like N) types it; it doesn't close the
	// text box or the options row. Esc closes, Enter sends.
	if open && ch != 0 && ch >= ' ' && (p == pgType || p == pgThread || p == pgGroup || p == pgAddNum) {
		if p == pgType {
			keyTyping(vk, ch)
		} else {
			keyPhone(p, vk, ch)
		}
		return
	}
	if open && isPhonePage(p) {
		if (keyIs(vk, c.KeyMenu) || keyIs(vk, c.KeyTalk)) && p != pgGroup && p != pgAddNum {
			closeMenu()
			return
		}
		keyPhone(p, vk, ch)
		return
	}
	if keyIs(vk, c.KeyMenu) {
		if open {
			closeMenu()
		} else {
			openMenu(pgType)
		}
		return
	}
	if keyIs(vk, c.KeyTalk) {
		if !open {
			openMenu(pgType)
		} else if p != pgType {
			toTextBox()
		}
		return
	}
	if !open {
		return
	}
	switch p {
	case pgType:
		keyTyping(vk, ch)
	case pgSettings, pgMain, pgHelp:
		n := menuLen()
		uiMu.Lock()
		i := cursor[pgSettings]
		uiMu.Unlock()
		if (vk == vkLeft || vk == vkRight) && i >= len(menuActions) {
			d := 1
			if vk == vkLeft {
				d = -1
			}
			updateConfig(func(c *Config) { settingRows[i-len(menuActions)].step(c, d) })
			uiDirty()
			return
		}
		if vk == vkTab {
			toTextBox()
			return
		}
		keyList(pgSettings, n, vk, func(i int) {
			switch {
			case i == 0:
				refreshNPCRows(true)
				push(pgNPCs)
			case i == 1:
				openPhone()
			case i == 2:
				closeMenu()
				triggerGameMaster()
			case i == 3:
				closeMenu()
				go continueScene()
			default:
				updateConfig(func(c *Config) { settingRows[i-len(menuActions)].step(c, 1) })
			}
		})
	case pgNPCs:
		uiMu.Lock()
		n := len(npcRows)
		uiMu.Unlock()
		keyList(pgNPCs, n, vk, func(i int) {
			uiMu.Lock()
			id := ""
			if i < len(npcRows) {
				id = npcRows[i].ID
			}
			uiMu.Unlock()
			if id != "" {
				startTyping(id)
			}
		})
	}
}

// toTextBox goes back to the text box (from the menu or the people list), keeping what you typed.
func toTextBox() {
	uiMu.Lock()
	stack = []page{pgType}
	uiMu.Unlock()
	uiDirty()
}

func push(p page) {
	uiMu.Lock()
	stack = append(stack, p)
	uiMu.Unlock()
	uiDirty()
}

func pop() {
	uiMu.Lock()
	if len(stack) > 1 {
		stack = stack[:len(stack)-1]
		uiMu.Unlock()
		uiDirty()
		return
	}
	uiMu.Unlock()
	closeMenu()
}

func keyList(p page, n int, vk int, enter func(int)) {
	uiMu.Lock()
	i := cursor[p]
	switch vk {
	case vkUp:
		if n > 0 {
			i = (i - 1 + n) % n
		}
	case vkDown:
		if n > 0 {
			i = (i + 1) % n
		}
	}
	cursor[p] = i
	uiMu.Unlock()
	switch vk {
	case vkReturn:
		if i < n {
			enter(i)
		}
	case vkBack:
		pop()
	case vkEscape:
		closeMenu()
	}
	uiDirty()
}

func startTyping(id string) {
	uiMu.Lock()
	typeTarget = id
	stack = []page{pgType}
	uiMu.Unlock()
	uiDirty()
}

// The people strip (2.0.0): everyone nearby by name under the text box. Left/Right in the text box pick
// straight away (2.0.14; Down selects it too); Left/Right pick (teal); the message goes to the one picked, even after they walk off. "Auto" lets
// ViceNet decide.
type pickRow struct {
	ID, Name string
	D        float64
}

var (
	pickOn   bool
	pickRows []pickRow
)

// buildPickRows: Auto, then the people near you (closest first, up to 10), plus whoever is picked if they've
// walked off. Call with uiMu held.
func buildPickRows(s *Snapshot) []pickRow {
	rows := []pickRow{{ID: "", Name: "Auto"}}
	if s == nil {
		return rows
	}
	allC, nearC := 0, len(groupCompanions(s))
	for _, p := range s.Peds {
		if (p.Follower || p.Guard) && !p.Dead {
			allC++
		}
	}
	// (2.0.89) also with companions out of earshot: My Group's options (Down) can bring them to you
	if allC >= 1 || nearC >= 1 { // (2.0.94) always with a companion: Down has Dismiss All / Teleport All
		rows = append(rows, pickRow{ID: groupTarget, Name: "My Group"}) // (2.0.33) all your companions at once
	}
	var near []Ped
	for _, p := range s.Peds {
		if p.Human && !p.Dead && s.distToPlayer(p) <= math.Max(nearbyR(), 20) {
			near = append(near, p)
		}
	}
	sort.Slice(near, func(i, j int) bool { return s.distToPlayer(near[i]) < s.distToPlayer(near[j]) })
	if len(near) > 10 {
		near = near[:10]
	}
	seen := false
	for _, p := range near {
		rows = append(rows, pickRow{ID: p.ID, Name: npcName(p.ID), D: s.distToPlayer(p)})
		if p.ID == typeTarget {
			seen = true
		}
	}
	if typeTarget != "" && typeTarget != groupTarget && !seen { // (2.0.44) "My Group" is its own entry, not "someone (far)"
		d := -1.0
		if p, ok := s.ped(typeTarget); ok {
			d = s.distToPlayer(p)
		}
		rows = append(rows[:1], append([]pickRow{{ID: typeTarget, Name: npcName(typeTarget), D: d}}, rows[1:]...)...)
	}
	// (2.1.88) only the ones the strip has room for: Left/Right went on to names past its right edge, so the pick
	// could be someone you couldn't see
	fit := func() int {
		x, maxW := 0.0, 0.66
		for i, r := range rows {
			w := textW(pickLabel(r), smallS) + 0.016
			if x+w > maxW {
				return i
			}
			x += w + 0.005
		}
		return len(rows)
	}
	cut := fit()
	// whoever is picked is always among them: moved up front (after Auto and My Group) if they'd be cut off
	for k := cut; k < len(rows); k++ {
		if typeTarget != "" && rows[k].ID == typeTarget {
			t := rows[k]
			rows = append(rows[:k], rows[k+1:]...)
			at := 1
			if len(rows) > 1 && rows[1].ID == groupTarget {
				at = 2
			}
			rows = append(rows[:at], append([]pickRow{t}, rows[at:]...)...)
			cut = fit()
			break
		}
	}
	return rows[:cut]
}

// pickLabel: a name in the people strip (with how far, past earshot)
func pickLabel(r pickRow) string {
	label := r.Name
	if r.ID != "" && r.D > nearbyR()+3 {
		label += fmt.Sprintf(" (%.0f m)", r.D)
	} else if r.ID != "" && r.D < 0 {
		label += " (far)"
	}
	return label
}

func keyTyping(vk int, ch rune) {
	uiMu.Lock()
	// (2.0.64) Enter sends what's typed and closes the text box, wherever you are in it (picking someone with
	// Left/Right/Down included: no second Enter). With nothing typed and the options row open, Enter does the
	// chosen option as before.
	if vk == vkReturn && strings.TrimSpace(string(typed)) != "" {
		optsOn, pickOn = false, false
		text, target := string(typed), typeTarget
		typed = nil
		lastTypedSend = time.Now()
		uiMu.Unlock()
		closeMenu()
		playerSays(target, text, "typed")
		return
	}
	// (2.2.45) editing keys (Ctrl+A/C/X/V/Z, Shift+arrows, Home/End, Delete): wherever you are in the box
	if ctrlHeld() || vk == vkHome || vk == vkEnd || vk == vkDelete || (shiftHeld() && (vk == vkLeft || vk == vkRight || vk == vkInsert)) {
		if editKey(&typed, &mainEdit, vk, ch, 240) {
			optsOn, pickOn = false, false
			uiMu.Unlock()
			uiDirty()
			return
		}
	}
	if optsOn {
		// (2.0.32) the options row for the picked person
		id := typeTarget
		uiMu.Unlock()
		optList := textBoxOptions(id)
		n := len(optList)
		uiMu.Lock()
		switch {
		// (2.1.31) the row wraps around: Left on the first option goes to the last (My Group: Teleport All), Right on
		// the last back to the first
		case vk == vkLeft && n > 0:
			optsIdx = (optsIdx - 1 + n) % n
		case vk == vkRight && n > 0:
			optsIdx = (optsIdx + 1) % n
		case vk == vkLeft || vk == vkRight:
		case vk == vkReturn:
			i := optsIdx
			optsOn = i >= 0 && i < len(optList) && optList[i].stay // (2.1.5) Pace / Formation: the row stays for the next pick
			uiMu.Unlock()
			runTextBoxOption(id, i)
			uiDirty()
			return
		case vk == vkUp || vk == vkEscape || vk == vkBack:
			optsOn = false
		case ch >= 0x20:
			optsOn, pickOn = false, false
			mainEdit.insert(&typed, []rune{ch}, 240)
		}
		uiMu.Unlock()
		uiDirty()
		return
	}
	if pickOn {
		rows := buildPickRows(currentWorldLocked())
		i := 0
		for k, r := range rows {
			if r.ID == typeTarget {
				i = k
			}
		}
		switch {
		// (2.1.88) the strip wraps around: Left on the first name goes to the last one shown, Right on the last
		// back to the first
		case vk == vkLeft && len(rows) > 0:
			typeTarget = rows[(i-1+len(rows))%len(rows)].ID
		case vk == vkRight && len(rows) > 0:
			typeTarget = rows[(i+1)%len(rows)].ID
		case vk == vkLeft || vk == vkRight:
		case vk == vkDown && typeTarget != "": // (2.0.89) My Group too: Dismiss All, Teleport All
			optsOn, optsIdx = true, 0 // (2.0.32) the options for them
		case ch >= 0x20 && vk != vkReturn:
			pickOn = false
			mainEdit.insert(&typed, []rune{ch}, 240)
		case vk == vkReturn: // (2.0.64) nothing typed: Enter closes the text box (the pick kept)
			pickOn = false
			uiMu.Unlock()
			closeMenu()
			return
		default: // Up, Down, Backspace, Esc, Tab: back to typing, the pick kept
			pickOn = false
		}
		uiMu.Unlock()
		uiDirty()
		return
	}
	switch {
	case vk == vkDown:
		pickOn = true
		uiMu.Unlock()
		uiDirty()
		return
	case vk == vkLeft || vk == vkRight:
		// (2.0.14) Left/Right pick who you're talking to straight away (no Down first)
		rows := buildPickRows(currentWorldLocked())
		i := 0
		for k, r := range rows {
			if r.ID == typeTarget {
				i = k
			}
		}
		if n := len(rows); n > 0 && vk == vkLeft { // (2.1.88) wraps around, as in the strip
			typeTarget = rows[(i-1+n)%n].ID
		} else if n > 0 && vk == vkRight {
			typeTarget = rows[(i+1)%n].ID
		}
		pickOn = true
		uiMu.Unlock()
		uiDirty()
		return
	case vk == vkReturn:
		text, target := string(typed), typeTarget
		typed = nil
		lastTypedSend = time.Now()
		uiMu.Unlock()
		closeMenu()
		if strings.TrimSpace(text) != "" {
			playerSays(target, text, "typed")
		}
		return
	case vk == vkEscape:
		uiMu.Unlock()
		closeMenu()
		return
	// (2.1.49) Up no longer opens ViceNet's settings page from the text box (it kept opening by accident): that's
	// on its own key (Settings, keys) and in the pause menu (ViceNet Settings)
	case vk == vkUp || vk == vkTab:
		// (2.0.32) ViceNet's old overlay menu (instructions, the dashboard address, settings) is gone: the
		// settings page in the game (VISE's UI kit) replaces it, and the dashboard has everything
		uiMu.Unlock()
		return
	case vk == vkBack:
		editKey(&typed, &mainEdit, vk, ch, 240) // (2.2.45) the selection, or the letter before the cursor
	case ch >= 0x20:
		mainEdit.insert(&typed, []rune{ch}, 240) // (2.2.45) at the cursor, replacing the selection
	}
	uiMu.Unlock()
	uiDirty()
}

// ---------------------------------------------------------------- drawing

type frame struct{ b strings.Builder }

func (f *frame) rect(x, y, w, h float64, c uint32) {
	fmt.Fprintf(&f.b, "R\t%.4f\t%.4f\t%.4f\t%.4f\t%08X\n", x, y, w, h, c)
}

// textS: text with the game's soft drop shadow (HUD prompts, subtitles).
func (f *frame) textS(x, y, size float64, c uint32, align int, s string) {
	f.text(x+0.0011, y+0.0016, size, 0x000000A8, align, s)
	f.text(x, y, size, c, align, s)
}

// textB: bold-looking text (two passes a hair apart) with the shadow: names, headings.
func (f *frame) textB(x, y, size float64, c uint32, align int, s string) {
	f.text(x+0.0012, y+0.0016, size, 0x000000A8, align, s)
	f.text(x, y, size, c, align, s)
	f.text(x+0.0006, y, size, c, align, s)
}

// panel: the game's help-box look: a thin light border, a dark slightly lighter-at-the-top fill.
func (f *frame) panel(x, y, w, h float64) {
	f.rect(x-0.001, y-0.0018, w+0.002, h+0.0036, colBorder)
	f.rect(x, y, w, h, 0x12151CEC)
	f.rect(x, y, w, h*0.45, 0x1C2029B0)
}

func (f *frame) text(x, y, size float64, c uint32, align int, s string) {
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	fmt.Fprintf(&f.b, "T\t%.4f\t%.4f\t%.4f\t%08X\t%d\t%s\n", x, y, size, c, align, s)
}

// Approximate text width in screen units (16:9), to size backgrounds and wrap lines.
func textW(s string, size float64) float64 { return float64(len([]rune(s))) * size * 0.30 }

func wrap(s string, max int) []string {
	words := strings.Fields(s)
	var lines []string
	cur := ""
	for _, w := range words {
		if cur != "" && len([]rune(cur))+1+len([]rune(w)) > max {
			lines = append(lines, cur)
			cur = w
		} else if cur == "" {
			cur = w
		} else {
			cur += " " + w
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return balanceRP(lines)
}

// balanceRP (1.30): a *roleplay* part split over lines is closed at the end of one line and opened again on the
// next, so each line draws it in italics.
func balanceRP(lines []string) []string {
	open := false
	for i := range lines {
		if open {
			lines[i] = "*" + lines[i]
		}
		if strings.Count(lines[i], "*")%2 == 1 {
			lines[i] += "*"
			open = true
		} else {
			open = false
		}
	}
	return lines
}

const (
	px     = 0.03
	pw     = 0.34
	rowH   = 0.030
	txtSz  = 0.019
	smallS = 0.016
)

func render() string {
	c := C()
	uiMu.Lock()
	defer uiMu.Unlock()
	var f frame
	now := time.Now()
	phoneView = "" // (2.0.28) the phone app's screen; empty: closed

	if menuOpen && cur() == pgForm {
		drawForm(&f)
		drawNotices(&f, now)
		return f.b.String()
	}
	if menuOpen && cur() == pgAsk {
		drawAsk(&f)
		drawNotices(&f, now)
		return f.b.String()
	}
	typing := menuOpen && cur() == pgType
	bx, bw, by, bh := 0.17, 0.66, 0.905, 0.05 // the text box, bottom centre
	panelTop := 0.0                           // top of the menu panel above it (0 = none)
	phoneOpen := menuOpen && isPhonePage(cur())
	if phoneOpen && gamePhoneOn() {
		phoneView = phoneViewLocked(now) // (2.0.28) drawn inside the game phone by scripts\vicenet_apps.luau
	} else if phoneOpen {
		drawPhone(&f, now)
	}
	if menuOpen && !phoneOpen {
		// The text box: a chat bar at the bottom of the screen. It's the first thing you see; the arrow keys
		// open the menu (settings, people, instructions) right above it.
		s := currentWorldLocked()
		to := "whoever you address (ViceNet decides)"
		if typeTarget == groupTarget {
			to = "your group (all your companions)"
		} else if typeTarget != "" {
			to = npcName(typeTarget)
		}
		near := len(earshot(s, 50, ""))
		// (2.1.88) no "Up: settings" any more (Up hasn't opened them since 2.1.49)
		hint := fmt.Sprintf("To: %s  -  %d in earshot  -  Enter: say it  -  Left/Right: pick who  -  Esc: close", to, near)
		if pickOn {
			hint = "Left/Right: pick who hears it (teal)  -  Down: options for them  -  any key: back to typing"
		}
		var opts []tbOpt
		if optsOn && typeTarget != "" {
			uiMu.Unlock()
			opts = textBoxOptions(typeTarget)
			uiMu.Lock()
			hint = "Left/Right: choose  -  Enter: do it  -  Up: hide the options"
			by -= 0.036 // (2.0.32) the options row goes under the people strip: the text box moves up
		}
		if !typing {
			hint = "Up/Down: choose  -  Left/Right/Enter: change  -  Backspace or Tab: back to the text box  -  Esc: close"
		}
		f.rect(bx, by-0.032, bw, 0.03, 0x0E1117B0)
		f.text(bx+0.01, by-0.027, smallS, colDim, 0, hint)
		// (2.1.88) the game's day and time, right-hand side
		right := "ViceNet " + version
		if s != nil && s.Clock.Dow >= 0 && s.Clock.Dow < 7 {
			h12, ap := s.Clock.H%12, "AM"
			if h12 == 0 {
				h12 = 12
			}
			if s.Clock.H >= 12 {
				ap = "PM"
			}
			right = fmt.Sprintf("%s %d:%02d %s  -  ViceNet %s", dayNames[s.Clock.Dow], h12, s.Clock.M, ap, version) // (2.1.95) the version stays
		}
		f.text(bx+bw-0.01, by-0.027, smallS, 0xC9D1DEFF, 2, right)
		bg, bar := uint32(0x0E1117EE), uint32(colAccent)
		if !typing {
			bg, bar = 0x0E1117B8, 0x5A6478FF
		}
		f.rect(bx, by, bw, bh, bg)
		f.rect(bx, by, 0.004, bh, bar)
		label := "Say: "
		f.text(bx+0.012, by+0.013, txtSz, colAccent, 0, label)
		if len(typed) == 0 && !typing {
			f.text(bx+0.012+textW(label, txtSz), by+0.013, txtSz, colDim, 0, "Backspace: back to typing")
		} else {
			// (2.2.45) the selection highlighted, the cursor where it is (not always at the end)
			before, selTxt, after, _ := editView(typed, &mainEdit, 70)
			tx := bx + 0.012 + textW(label, txtSz)
			f.text(tx, by+0.013, txtSz, colText, 0, "\x02"+before) // \x02: drawn as typed (asterisks too)
			tx += textW(before, txtSz)
			if selTxt != "" {
				f.rect(tx, by+0.008, textW(selTxt, txtSz), bh-0.016, 0x3D6FD6CC)
				f.text(tx, by+0.013, txtSz, 0xFFFFFFFF, 0, "\x02"+selTxt)
				tx += textW(selTxt, txtSz)
			} else if typing && now.UnixMilli()/500%2 == 1 {
				f.rect(tx, by+0.008, 0.0012, bh-0.016, colText) // the cursor
			}
			f.text(tx, by+0.013, txtSz, colText, 0, "\x02"+after)
		}

		// (2.0.0) the people strip under the text box
		if typing || pickOn {
			rows := buildPickRows(s)
			pickRows = rows
			x, y := bx, by+bh+0.005
			if pickOn {
				f.rect(bx, y-0.002, bw, 0.032, 0x0E1117C8)
			}
			for _, r := range rows {
				label := pickLabel(r)
				w := textW(label, smallS) + 0.016
				if x+w > bx+bw {
					break
				}
				if r.ID == typeTarget {
					f.rect(x, y, w, 0.027, 0x1FB5A8FF) // teal: who the message goes to
					f.text(x+0.008, y+0.005, smallS, 0x061A18FF, 0, label)
				} else {
					f.rect(x, y, w, 0.027, 0x1A2030D8)
					f.text(x+0.008, y+0.005, smallS, colDim, 0, label)
				}
				x += w + 0.005
			}
		}
		// (2.0.32) the options for the picked person (2.0.34: the chosen one pink)
		if len(opts) > 0 {
			if optsIdx >= len(opts) {
				optsIdx = len(opts) - 1
			}
			x, y := bx, by+bh+0.005+0.034
			f.rect(bx, y-0.002, bw, 0.032, 0x0E1117C8)
			for i, o := range opts {
				w := textW(o.label, smallS) + 0.020
				if x+w > bx+bw {
					break
				}
				if i == optsIdx {
					f.rect(x, y, w, 0.027, 0xE0458CFF) // (2.0.34) the chosen one pink, the rest the usual dark
					f.text(x+0.010, y+0.005, smallS, 0xFFFFFFFF, 0, o.label)
				} else {
					f.rect(x, y, w, 0.027, 0x1A2030D8)
					f.text(x+0.010, y+0.005, smallS, colDim, 0, o.label)
				}
				x += w + 0.005
			}
		}

		switch cur() {
		case pgSettings, pgMain, pgHelp:
			if C().NativeMenu && nativeMenuReady() {
				break // 1.16: the rows are in the game's own list menu
			}
			// The mod menu: actions and settings on the left, status and instructions on the right.
			info := mainInfo(c)[1:] // the dashboard address is in the header
			help := helpLines(c)
			n := menuLen()
			lh := rowH * 0.78
			rows := math.Max(float64(n)*rowH, float64(len(info)+len(help))*lh+0.01)
			top := by - 0.036 - 0.045 - rows - 0.006
			panelTop = top
			f.rect(bx, top, bw, 0.045, colHeader)
			f.rect(bx, top+0.045-0.003, bw, 0.003, colAccent)
			f.textB(bx+0.012, top+0.010, 0.022, 0xFFFFFFFF, 0, "ViceNet "+version+"  -  Settings")
			f.text(bx+bw-0.012, top+0.013, smallS, 0xFFFFFFFF, 2, "Dashboard: "+dashURL(c))
			y := top + 0.045
			f.rect(bx, y, bw, rows+0.006, colBody)
			lw := 0.33
			sel := cursor[pgSettings]
			for i := 0; i < n; i++ {
				ry := y + float64(i)*rowH
				if i == sel {
					f.rect(bx, ry, lw, rowH, colSel)
				}
				if i < len(menuActions) {
					f.text(bx+0.012, ry+0.006, txtSz, colAccent, 0, menuActions[i])
				} else {
					sr := settingRows[i-len(menuActions)]
					f.text(bx+0.012, ry+0.006, txtSz, colText, 0, sr.label)
					f.text(bx+lw-0.010, ry+0.006, txtSz, colAccent, 2, "< "+sr.get(&c)+" >")
				}
				if i == len(menuActions)-1 {
					f.rect(bx+0.010, ry+rowH-0.001, lw-0.020, 0.0015, 0x3A4252FF)
				}
			}
			f.rect(bx+lw+0.006, y+0.006, 0.0015, rows-0.006, 0x3A4252FF)
			hx := bx + lw + 0.018
			ly := y + 0.008
			for _, l := range info {
				f.text(hx, ly, smallS, l.col, 0, truncate(l.s, 64))
				ly += lh
			}
			ly += 0.006
			for _, l := range help {
				f.text(hx, ly, smallS, l.col, 0, l.s)
				ly += lh
			}
		case pgNPCs:
			if C().NativeMenu && nativeMenuReady() {
				break
			}
			s := currentWorldLocked()
			n := len(npcRows)
			if n == 0 {
				n = 1
			}
			top := by - 0.036 - 0.045 - float64(n)*rowH - 0.012
			panelTop = top
			f.rect(bx, top, bw, 0.045, colHeader)
			f.rect(bx, top+0.045-0.003, bw, 0.003, colAccent)
			f.textB(bx+0.012, top+0.010, 0.022, 0xFFFFFFFF, 0, "Talk to someone specific")
			f.text(bx+bw-0.012, top+0.013, smallS, 0xFFFFFFFF, 2, "Enter: talk to them  -  Backspace: back")
			y := top + 0.045
			f.rect(bx, y, bw, float64(n)*rowH+0.012, colBody)
			if len(npcRows) == 0 {
				f.text(bx+0.012, y+0.008, txtSz, colDim, 0, "Nobody nearby. Walk up to people, then try again.")
			}
			for i, p := range npcRows {
				ry := y + 0.006 + float64(i)*rowH
				if cursor[pgNPCs] == i {
					f.rect(bx, ry, bw, rowH, colSel)
				}
				g := "man"
				if !p.Male {
					g = "woman"
				}
				d := 0.0
				if s != nil {
					d = s.distToPlayer(p)
				}
				f.text(bx+0.012, ry+0.006, txtSz, colText, 0, truncate(npcName(p.ID)+" - "+g+", "+pedStateShort(p), 70))
				f.text(bx+bw-0.012, ry+0.006, txtSz, colAccent, 2, fmt.Sprintf("%.0f m", d))
			}
		}
	}
	drawNotices(&f, now)
	drawCarMenu(&f, now)
	// Subtitles, newest at the bottom.
	var live []subtitle
	for _, s := range subs {
		if now.Before(s.until) {
			live = append(live, s)
		}
	}
	subs = live
	y := 0.90
	if menuOpen {
		y = 0.85
	}
	if panelTop > 0 {
		y = panelTop - 0.01
	}
	cw := currentWorldLocked()
	var placed []ohBox  // (2.1.28) overhead lines already placed this frame (newest first)
	bottomDone := false // (2.1.92) the bottom of the screen shows one line (its newest), 2 rows at most
	for i := len(live) - 1; i >= 0; i-- {
		s := live[i]
		if overheadOK(cw, s, c) {
			drawOverheadAt(&f, s, c, cw, &placed)
			continue
		}
		// (2.1.12) an NPC close by who's just off screen: their line at the bottom, or (setting off) not at all
		if !c.SubsOffscreenBottom && s.id != "" && c.SubtitleMode != "bottom" && nearSpeaker(cw, s.id) {
			continue
		}
		if bottomDone {
			continue
		}
		bottomDone = true
		txt := s.text
		if s.who != "" {
			txt = s.who + ": " + txt
		}
		lines := subPage(rpLines(wrap(txt, 78)), s, now)
		y -= float64(len(lines))*0.03 + 0.012
		maxw := 0.0
		for _, l := range lines {
			if w := textW(l, 0.022); w > maxw {
				maxw = w
			}
		}
		// game-style subtitles: no box, white text with a shadow, the speaker's name in the accent colour
		for k, l := range lines {
			col := s.color
			if col == 0 || col == 0xFFFFFFFF {
				col = 0xF2F2F2FF
			}
			if k == 0 && s.who != "" && strings.HasPrefix(l, s.who+":") {
				nameCol := uint32(colAccent)
				if s.who == "You" {
					nameCol = 0xF2C14EFF
				}
				if s.vol == "shout" {
					nameCol = colShout
				}
				if roleplayOnly(s.text) {
					nameCol = colRoleplay // (1.30) a line that's only roleplay: the name is pink too
				}
				full := textW(l, 0.022)
				x0 := 0.5 - full/2
				f.textB(x0, y, 0.022, nameCol, 0, s.who+":")
				f.textS(x0+textW(s.who+": ", 0.022), y, 0.022, col, 0, strings.TrimPrefix(l, s.who+": "))
				continue
			}
			f.textS(0.5, y+float64(k)*0.03, 0.022, col, 1, l)
		}
	}
	return f.b.String()
}

// subPage (2.1.92): a long line at the bottom of the screen shows 2 rows at a time, moving on to the next 2 as its
// time on screen goes by (each part gets time by its length; the time stretches with the voice when it plays).
func subPage(lines []string, s subtitle, now time.Time) []string {
	if len(lines) <= 2 {
		return lines
	}
	total, at := 0, 0
	for _, l := range lines {
		total += len([]rune(l)) + 1
	}
	span := s.until.Sub(s.start)
	if span > 0 && now.After(s.start) {
		at = int(float64(total) * float64(now.Sub(s.start)) / float64(span))
	}
	for i := 0; i < len(lines); i += 2 {
		end := i + 2
		if end > len(lines) {
			end = len(lines)
		}
		n := 0
		for _, l := range lines[i:end] {
			n += len([]rune(l)) + 1
		}
		if at < n || end == len(lines) {
			return lines[i:end]
		}
		at -= n
	}
	return lines[len(lines)-2:]
}

// nearSpeaker (2.0.25): the speaker is around (in the world, within the overhead distance), on screen or not:
// their line stays ViceNet's own and goes above their head for as long as they're on screen (checked every frame,
// so turning the camera onto them shows it). Only people further away use the game's own subtitles.
func nearSpeaker(w *Snapshot, id string) bool {
	if w == nil {
		return false
	}
	p, ok := w.ped(id)
	if !ok || p.Dead {
		return false
	}
	maxD := C().OverheadMaxDist
	if maxD <= 0 {
		maxD = 18
	}
	return w.distToPlayer(p) <= maxD+4
}

// overheadOK: this subtitle goes above the speaker's head: overhead mode, an NPC who is close and on screen.
func overheadOK(w *Snapshot, s subtitle, c Config) bool {
	if (c.SubtitleMode != "overhead" && c.SubtitleMode != "npc" && c.SubtitleMode != "native") || s.id == "" || w == nil {
		return false
	}
	p, ok := w.ped(s.id)
	if !ok || p.SX == nil || p.Dead {
		return false
	}
	maxD := c.OverheadMaxDist
	if maxD <= 0 {
		maxD = 18
	}
	return w.distToPlayer(p) <= maxD
}

// drawOverhead: the line above the NPC's head (ViceNet.asi places it every frame where the head is), the
// name small in the accent colour on top, like the game's own overhead text.
// ohBox (2.1.28): the screen area an overhead line takes (fractions of the screen).
type ohBox struct{ x0, x1, y0, y1 float64 }

// drawOverheadAt (2.1.28): overhead lines from people standing close together used to be drawn on top of each
// other. Now the newest line sits over its speaker's head as before; an older one that would overlap it is lifted
// just clear of it, and (to keep it small) cut to its last two lines and dimmed. Nothing changes for a line that
// doesn't overlap anything.
func drawOverheadAt(f *frame, s subtitle, c Config, w *Snapshot, placed *[]ohBox) {
	p, ok := w.ped(s.id)
	if !ok || p.SX == nil || p.SY == nil {
		drawOverhead(f, s, c)
		return
	}
	sz := c.OverheadSize
	if sz <= 0 {
		sz = 0.021
	}
	lh := sz * 1.3
	lines := overheadLines(s, 38)
	width := 0.0
	for _, l := range lines {
		width = math.Max(width, textW(l, sz))
	}
	width = math.Max(width, textW(s.who, sz*0.82))
	// the head's spot on screen; the block grows upward from just above it
	x, y := *p.SX, *p.SY-0.04
	h := float64(len(lines)+1) * lh
	box := ohBox{x - width/2 - 0.006, x + width/2 + 0.006, y - h, y}
	shift := 0.0
	compact := false
	for moved := true; moved; {
		moved = false
		for _, b := range *placed {
			if box.x1 > b.x0 && box.x0 < b.x1 && box.y1-shift > b.y0 && box.y0-shift < b.y1 {
				if !compact && len(lines) > 2 {
					compact = true
					lines = append([]string{"…" + strings.TrimLeft(lines[len(lines)-2], "…")}, lines[len(lines)-1])
					h = float64(len(lines)+1) * lh
					box.y0 = y - h
				}
				shift = (box.y1 - b.y0) + 0.004
				moved = true
				break
			}
		}
		if shift > 0.5 {
			break
		}
	}
	box.y0 -= shift
	box.y1 -= shift
	*placed = append(*placed, box)
	col := s.color
	if col == 0 || col == colText {
		col = 0xF2F2F2FF
	}
	if compact || shift > 0 {
		col = col&0xFFFFFF00 | 0xBB // an older line, lifted out of the way: a little dimmer
	}
	up := c.OverheadHeight
	if up == 0 {
		up = 1.15
	}
	if s.vol == "whisper" {
		sz *= 0.88
	}
	for k, l := range lines {
		f.anchor(s.id, up, -shift-float64(len(lines)-k)*lh, sz, col, l)
	}
	if s.who != "" {
		nc := uint32(colAccent)
		if s.vol == "shout" {
			nc = colShout
		}
		if roleplayOnly(s.text) {
			nc = colRoleplay
		}
		f.anchor(s.id, up, -shift-float64(len(lines)+1)*lh+lh*0.25, sz*0.82, nc, s.who)
	}
}

// overheadLines: the lines of an overhead subtitle as drawOverhead pages them (3 at a time with "…").
func overheadLines(s subtitle, width int) []string {
	lines := rpLines(wrap(s.text, width))
	const per = 3
	if len(lines) > per+1 {
		pages := (len(lines) + per - 1) / per
		total := s.until.Sub(s.start)
		pg := 0
		if total > 0 {
			pg = int(float64(time.Since(s.start)) / float64(total) * float64(pages))
		}
		pg = max(0, min(pg, pages-1))
		end := min((pg+1)*per, len(lines))
		cut := append([]string(nil), lines[pg*per:end]...)
		if end < len(lines) {
			cut[len(cut)-1] += "…"
		}
		if pg > 0 {
			cut[0] = "…" + cut[0]
		}
		lines = cut
	}
	return lines
}

func drawOverhead(f *frame, s subtitle, c Config) {
	sz := c.OverheadSize
	if sz <= 0 {
		sz = 0.021
	}
	up := c.OverheadHeight
	if up == 0 {
		up = 1.15
	}
	if s.vol == "whisper" {
		sz *= 0.88
	}
	lines := rpLines(wrap(s.text, 38))
	// (1.31) a long line pages through as it's spoken: 3 lines at a time, each page shown for its share of the
	// time the line is up (which follows the audio), with "…" while more is to come
	const per = 3
	if len(lines) > per+1 {
		pages := (len(lines) + per - 1) / per
		total := s.until.Sub(s.start)
		pg := 0
		if total > 0 {
			pg = int(float64(time.Since(s.start)) / float64(total) * float64(pages))
		}
		if pg >= pages {
			pg = pages - 1
		}
		if pg < 0 {
			pg = 0
		}
		end := min((pg+1)*per, len(lines))
		cut := append([]string(nil), lines[pg*per:end]...)
		if end < len(lines) {
			cut[len(cut)-1] += "…"
		}
		if pg > 0 {
			cut[0] = "…" + cut[0]
		}
		lines = cut
	}
	lh := sz * 1.3
	col := s.color
	if col == 0 || col == colText {
		col = 0xF2F2F2FF
	}
	for k, l := range lines {
		f.anchor(s.id, up, -float64(len(lines)-k)*lh, sz, col, l)
	}
	if s.who != "" {
		nc := uint32(colAccent)
		if s.vol == "shout" {
			nc = colShout
		}
		if roleplayOnly(s.text) {
			nc = colRoleplay
		}
		f.anchor(s.id, up, -float64(len(lines)+1)*lh+lh*0.25, sz*0.82, nc, s.who)
	}
}

// rpLines (1.31): a *roleplay* span that wraps onto the next line is closed at the end of the line and opened
// again at the start of the next, so every drawn line has its own balanced asterisks and the colours never flip.
func rpLines(lines []string) []string {
	open := false
	out := make([]string, len(lines))
	for i, l := range lines {
		if open {
			l = "*" + l
		}
		if strings.Count(l, "*")%2 == 1 {
			l += "*"
			open = true
		} else {
			open = false
		}
		out[i] = l
	}
	return out
}

func (f *frame) anchor(id string, up, dy, size float64, c uint32, s string) {
	s = strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)
	fmt.Fprintf(&f.b, "A\t%s\t%.3f\t%.4f\t%.4f\t%08X\t%s\n", id, up, dy, size, c, s)
}

// currentWorldLocked: currentWorld for use while holding uiMu (no lock-order problem: worldMu is separate).
func currentWorldLocked() *Snapshot { return currentWorld() }

func pedStateShort(p Ped) string {
	switch {
	case p.Combat:
		return "fighting"
	case p.Flee:
		return "fleeing"
	case p.Veh:
		return "in a vehicle"
	case p.Armed:
		return "armed"
	}
	return "nearby"
}

type infoLine struct {
	s   string
	col uint32
}

func dashURL(c Config) string { return fmt.Sprintf("http://localhost:%d", activePort(c)) }

func mainInfo(c Config) []infoLine {
	var out []infoLine
	out = append(out, infoLine{"Dashboard: " + dashURL(c) + "  (open in your browser)", colAccent})
	r := c.Roles["default"]
	p, _ := providerByID(r.Provider)
	if !roleUsable("default") {
		out = append(out, infoLine{"AI: no " + p.Name + " API key yet - add it on the dashboard", colWarn})
	} else {
		dec := "off"
		if c.UseDecisions && roleUsable("decisions") {
			dec = "on"
		}
		out = append(out, infoLine{"AI: " + p.Name + " · " + truncate(roleSummary(r), 30) + " · decisions " + dec, colText})
	}
	stt := "off"
	if sp, ok := providerByID(c.STTProvider); ok {
		stt = sp.Name
		if sp.NeedKey && sp.APIKey == "" {
			stt += " (no key)"
		}
	}
	out = append(out, infoLine{"Voices: " + ttsLabel(c.TTSEngine) + " · Speech-to-text: " + stt, colDim})
	n := 0
	if s := currentWorld(); s != nil {
		for _, p := range s.Peds {
			if p.Human && !p.Dead {
				n++
			}
		}
	}
	gm := "off"
	if c.GameMaster {
		gm = fmt.Sprintf("every ~%d s", c.GMInterval)
	}
	out = append(out, infoLine{fmt.Sprintf("People nearby: %d · Game Master: %s · Vanilla speech: %s", n, gm, map[string]string{"persistent": "muted for persistent NPCs", "talked": "muted for NPCs you talked to", "all": "muted", "none": "on"}[c.VanillaMute]), colDim})
	return out
}

// Key combos (1.23): a keybind is the key's VK code, plus modifier bits: Ctrl 0x100, Shift 0x200, Alt 0x400.
const (
	modCtrl  = 0x100
	modShift = 0x200
	modAlt   = 0x400
)

var keyMods int // the modifiers held with the key event being handled

// keyIs: the key event (vk with keyMods held) is this keybind. A bind without modifiers matches the key alone
// (Shift is ignored for it, so typing capitals doesn't break it); a combo needs its modifiers held.
func keyIs(vk, bind int) bool {
	if bind == 0 || vk != bind&0xFF {
		return false
	}
	need := bind & (modCtrl | modShift | modAlt)
	if need == 0 {
		return keyMods&(modCtrl|modAlt) == 0
	}
	return keyMods&(modCtrl|modShift|modAlt) == need
}

func keyName(k int) string {
	var p []string
	if k&modCtrl != 0 {
		p = append(p, "Ctrl")
	}
	if k&modShift != 0 {
		p = append(p, "Shift")
	}
	if k&modAlt != 0 {
		p = append(p, "Alt")
	}
	return strings.Join(append(p, keyName1(k&0xFF)), "+")
}

func keyName1(vk int) string {
	switch {
	case vk >= 0x70 && vk <= 0x87:
		return fmt.Sprintf("F%d", vk-0x6F)
	case (vk >= 'A' && vk <= 'Z') || (vk >= '0' && vk <= '9'):
		return string(rune(vk))
	case vk == 0x14:
		return "Caps Lock"
	case vk == 0x12:
		return "Alt"
	case vk == 0xC0:
		return "`"
	case vk == 0x24:
		return "Home"
	case vk == 0x2D:
		return "Insert"
	case vk == 0x2E:
		return "Delete"
	case vk == 0x21:
		return "Page Up"
	case vk == 0x22:
		return "Page Down"
	case vk == 0:
		return "none"
	}
	return fmt.Sprintf("key 0x%02X", vk)
}

func helpLines(c Config) []infoLine {
	k := func(v int) string { return keyName(v) }
	return []infoLine{
		{"INSTRUCTIONS", colAccent},
		{k(c.KeyMenu) + ": the text box. Type, Enter: say it. Again: close.", colText},
		{"Hold " + k(c.KeyPTT) + ": talk with your microphone, release to send.", colText},
		{"  ViceNet works out who you're talking to: from", colDim},
		{"  their name, who you face and the conversation.", colDim},
		{"Up in the text box: this menu. Left/Right: who you talk to. Backspace: back.", colText},
		{"/buck 50 gives money  -  /give sunglasses an item", colText},
		{"Your phone: the ViceNet app - text the contacts who gave you their number.", colText},
		{"", colText},
		{"DASHBOARD  " + dashURL(c), colAccent},
		{"Open it in your browser: AI keys, models, voices,", colText},
		{"people nearby, every AI call, actions, prompts.", colText},
		{"AI calls and voices pause while the game is paused.", colDim},
		{"", colText},
		{"FIRST TIME", colAccent},
		{"1. Dashboard > API Keys: paste your OpenRouter key", colText},
		{"2. LLM Roles & Providers: pick the voice engine", colText},
		{"3. Press " + k(c.KeyTalk) + ", type, Enter.", colText},
	}
}

// runUI sends a new frame when something changed (and while subtitles/status are up, for timeouts).
func runUI() {
	t := time.NewTicker(250 * time.Millisecond)
	for {
		select {
		case <-dirtyCh:
		case <-t.C:
		}
		syncNativeUI() // 1.16: the game's own prompt and list menu
		fr := render()
		syncGameApps() // (2.0.28)
		h := fnv.New64a()
		h.Write([]byte(fr))
		sum := h.Sum64()
		uiMu.Lock()
		same := sum == lastFrame
		lastFrame = sum
		uiMu.Unlock()
		if same {
			continue
		}
		if hudInGame.Load() {
			overlaySetFrame("") // (2.0.77) drawn in the game's frame by the apps script: the overlay window stays empty
		} else {
			overlaySetFrame(fr) // 1.15 (VISE): ViceNet.exe draws it; the plugin only needs the anchors
		}
		sendCmd("FRAME")
		for _, l := range strings.Split(strings.TrimRight(fr, "\n"), "\n") {
			if l != "" {
				select {
				case cmdCh <- l:
				default:
				}
			}
		}
		sendCmd("END")
	}
}

// On a fresh connection the plugin has an empty draw list: force the next frame out.
func uiResend() {
	uiMu.Lock()
	lastFrame = 0
	uiMu.Unlock()
	uiDirty()
}

const colRoleplay = 0xF7B2D2FF // 1.30: *roleplay* (light pink)

var rpRe = regexp.MustCompile(`\*[^*]{1,240}\*`)

// roleplayOnly: the line is nothing but *roleplay* (no spoken words).
func roleplayOnly(s string) bool {
	return strings.Contains(s, "*") && strings.TrimSpace(strings.Trim(rpRe.ReplaceAllString(s, ""), " .,!?-")) == ""
}

// spokenPart: what's said out loud: the *roleplay* taken out. Always on the normalised text, so a stray
// asterisk can never turn the rest of a line into roleplay or the roleplay into speech (1.31).
func spokenPart(s string) string {
	s = normalizeRP(s)
	return strings.Join(strings.Fields(strings.ReplaceAll(rpRe.ReplaceAllString(s, " "), "*", "")), " ")
}

var (
	rpBoldRe  = regexp.MustCompile(`\*{2,}`)
	rpEmptyRe = regexp.MustCompile(`\*\s*\*`)
	rpPadRe   = regexp.MustCompile(`\*\s*([^*]*?)\s*\*`)
)

// normalizeRP (1.31): asterisks in pairs and in the right place: "**x**" -> "*x*", "* x *" -> "*x*", empty
// pairs gone, and an unmatched asterisk dropped (it used to flip everything after it: speech shown as
// roleplay and the roleplay as speech).
func normalizeRP(s string) string {
	if !strings.Contains(s, "*") {
		return s
	}
	s = rpBoldRe.ReplaceAllString(s, "*")
	s = rpEmptyRe.ReplaceAllString(s, " ")
	if strings.Count(s, "*")%2 == 1 {
		i := strings.LastIndex(s, "*")
		s = s[:i] + s[i+1:]
	}
	s = rpPadRe.ReplaceAllString(s, "*$1*")
	// (2.1.81) asterisks only ever around a roleplay beat: emphasis ("*pendejo*", "*really*"), a name or title
	// ("*Crocodile Dundee*") and spoken words ("*Ay no, she's armed, get down!*") lose them and stay as words
	s = rpPairRe.ReplaceAllStringFunc(s, func(m string) string {
		in := strings.TrimSpace(m[1 : len(m)-1])
		if isBeat(in) {
			return m
		}
		return in
	})
	return strings.Join(strings.Fields(s), " ")
}

var (
	rpPairRe   = regexp.MustCompile(`\*[^*]+\*`)
	rpSpokenRe = regexp.MustCompile(`(?i)[!?"“”]|\b(i|i'm|i'll|i'd|i've|me|my|mine|you|you're|your|ya|y'all|we|we're|us|our|gonna|wanna|gotta)\b`)
	rpDetRe    = regexp.MustCompile(`(?i)^(a|an|the|his|her|their|another|one|long|quick|slight|small|big|soft|low|sharp|faint|brief)$`)
)

// isBeat (2.1.81): something done or shown, in the third person (glances at the street, wipes sweat off her
// forehead, shrugs, her eyes narrow, a long pause), not spoken words, emphasis or a name.
func isBeat(in string) bool {
	if rpSpokenRe.MatchString(in) {
		return false
	}
	w := strings.Fields(strings.Trim(in, " .,;:-—"))
	if len(w) == 0 {
		return false
	}
	verbish := func(x string) bool {
		x = strings.ToLower(strings.Trim(x, ".,;:-—'’"))
		return len(x) > 3 && (strings.HasSuffix(x, "s") && !strings.HasSuffix(x, "ss") && !strings.HasSuffix(x, "us") ||
			strings.HasSuffix(x, "ing") || strings.HasSuffix(x, "ed"))
	}
	if len(w) == 1 {
		return verbish(w[0])
	}
	// two capitalised words with no verb: a name or a title, not something done
	if verbish(w[0]) || verbish(w[1]) || (len(w) > 2 && verbish(w[2])) {
		return true
	}
	return rpDetRe.MatchString(w[0])
}

// capRoleplay (1.31): a roleplay beat only now and then: when this speaker's last two lines both had one, this
// line's beats are dropped (a line that's only a beat keeps it).
func capRoleplay(n NPC, line string) string {
	line = normalizeRP(addMissingRP(line)) // (2.2.1) directions written as plain words get their asterisks first
	if !strings.Contains(line, "*") || roleplayOnly(line) {
		return line
	}
	k := 0
	for i := len(n.History) - 1; i >= 0 && k < 2; i-- {
		if n.History[i].Speaker != n.Name {
			continue
		}
		if !strings.Contains(n.History[i].Text, "*") {
			return line
		}
		k++
	}
	if k < 2 {
		return line
	}
	return strings.Join(strings.Fields(rpRe.ReplaceAllString(line, " ")), " ")
}
