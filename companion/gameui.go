package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// The game's own UI (1.22). ViceNet's notices now use GTA VI's real UI instead of ViceNet's overlay:
//   - the hint box (VISE::_SHOW_HINT, straight from ViceNet.asi);
//   - notices tip, toast, banner, big, card and choice, and raw HUD messages (vise.gameui, through the Luau
//     script ViceNet.asi writes to scripts\vicenet_ui.luau; needs VISE 0.3.2+ with its Luau plugin).
// Without the Luau bridge every notice is shown in the hint box; if neither works (an old VISE), the old
// overlay notice is drawn instead. The text box and the F2 phone stay ViceNet's own.

var (
	guiMu      sync.Mutex
	guiBridge  bool // vise.gameui is there and answered for this session
	guiHint    = true
	guiStatus  string
	guiSeq     int
	guiWaiting = map[string]func(int){}
)

// Notice kinds.
const (
	UIHint   = "hint"
	UITip    = "tip"
	UIToast  = "toast"
	UIBanner = "banner"
	UIBig    = "big"
	UICard   = "card"
	UIChoice = "choice"
	UIGroup  = "group" // (2.0.26) the game's interaction group: 1-4 choices beside the player, picked with their buttons
)

// uiText: what the game's UI accepts: UTF-8, at most 250 bytes, no control characters or ViceNet separators.
func uiText(s string) string {
	s = plainText(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7F || r == '|' {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if len(s) > 250 {
		cut := 247
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "..."
	}
	return s
}

// gameUI shows a notice with the game's own UI. answers (choice only, up to 4) come back through onAnswer:
// 1..4 the answer picked, 0 none in time, -1 it couldn't be shown as a choice.
// (1.23) Never the hint box (it covers the bottom half of the screen): a "hint" becomes a card with an icon,
// like the phone's notifications; without the Luau bridge ViceNet draws its own feed card instead.
func gameUI(kind, title, body string, secs float64, answers []string, pic string, onAnswer func(int)) {
	title, body = tr(uiText(title)), tr(uiText(body)) // (2.0.76) tr: the chosen language
	if body == "" && title == "" {
		return
	}
	if kind != UIChoice && kind != UIGroup && errorRepeat(title+" "+body) { // (2.0.23) an error already shown: muted 10 min
		return
	}
	if kind != UIChoice && kind != UIGroup {
		// (2.0.89) one notice per thing: the same words again within 8 s are dropped, and actions use
		// noticeShownSince so their result line isn't shown on top of the notice the action itself put up
		if dupNotice(title+"\x00"+body) || sameAsRecentNotice(body) {
			return
		}
		lastNoticeNs.Store(time.Now().UnixNano())
	}
	kind, pic = oneHUD(kind, pic)
	if kind == UIHint {
		kind = UICard
		if pic == "" {
			pic = uiIcon("info")
		}
		if title == "" {
			title = "ViceNet"
		}
	}
	if !gameConnected() || !guiOK() {
		if kind == UIGroup { // no game UI bridge: nothing to pick from
			if onAnswer != nil {
				go onAnswer(-1)
			}
			return
		}
		if kind != UIChoice && nativeNotice(kind, title, body, secs) { // (2.0.20) the game's own help text / titled message
			return
		}
		overlayFallback(kind, title, body, pic)
		if onAnswer != nil {
			go onAnswer(-1)
		}
		return
	}
	var ans []string
	for i, a := range answers {
		if i >= 4 {
			break
		}
		if a = uiText(a); a != "" {
			ans = append(ans, a)
		}
	}
	req := ""
	if onAnswer != nil {
		guiMu.Lock()
		guiSeq++
		req = fmt.Sprintf("r%d", guiSeq)
		guiWaiting[req] = onAnswer
		guiMu.Unlock()
		go func(req string, d time.Duration) {
			time.Sleep(d)
			guiMu.Lock()
			f := guiWaiting[req]
			delete(guiWaiting, req)
			guiMu.Unlock()
			if f != nil {
				f(0)
			}
		}(req, time.Duration(secs+15)*time.Second)
	}
	sendCmd("UI", kind, title, body, strconv.FormatFloat(secs, 'f', 1, 64), strings.Join(ans, "|"), guiPicture(pic), req)
}

// gameUIReq: a notice with a fixed request tag (tips that replace each other).
func gameUIReq(kind, title, body string, secs float64, answers []string, pic, req string) {
	title, body = tr(uiText(title)), tr(uiText(body)) // (2.0.76) tr: the chosen language
	if body == "" || !gameConnected() || errorRepeat(title+" "+body) {
		return
	}
	kind, pic = oneHUD(kind, pic)
	if !guiOK() {
		if !nativeNotice(kind, title, body, secs) {
			overlayFallback(kind, title, body, pic)
		}
		return
	}
	sendCmd("UI", kind, title, body, strconv.FormatFloat(secs, 'f', 1, 64), strings.Join(answers, "|"), guiPicture(pic), req)
}

// oneHUD (2.0.77): every notice in one place, the game's notification cards: toasts, status tips and big
// messages used other parts of the game's HUD (two or three places on screen at once). Choices and the
// interaction group stay what they are (they're picked from).
func oneHUD(kind, pic string) (string, string) {
	switch kind {
	case UIToast, UITip, UIBig, UIHint:
		if pic == "" {
			pic = uiIcon("info")
		}
		return UICard, pic
	}
	return kind, pic
}

func guiOK() bool     { guiMu.Lock(); defer guiMu.Unlock(); return guiBridge }
func guiHintOK() bool { guiMu.Lock(); defer guiMu.Unlock(); return guiHint }

// onUIBridge: {"t":"ui_bridge","ready":true,"hint":true,"status":"..."} from ViceNet.asi.
func onUIBridge(line []byte) {
	var v struct {
		Ready  bool   `json:"ready"`
		Hint   bool   `json:"hint"`
		Status string `json:"status"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	guiMu.Lock()
	same := guiBridge == v.Ready && guiHint == v.Hint && guiStatus == v.Status
	guiBridge, guiHint, guiStatus = v.Ready, v.Hint, v.Status
	guiMu.Unlock()
	if same {
		return // (2.0.29) ViceNet.asi repeats it every 10 s
	}
	logf("game UI bridge: notices %v, hint box %v (%s)", v.Ready, v.Hint, truncate(v.Status, 200))
}

// onUIAnswer: {"t":"ui_answer","req":"r3","a":2}.
func onUIAnswer(line []byte) {
	var v struct {
		Req string `json:"req"`
		A   int    `json:"a"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	guiMu.Lock()
	f := guiWaiting[v.Req]
	delete(guiWaiting, v.Req)
	guiMu.Unlock()
	if f != nil {
		go f(v.A)
	}
}

// uiScriptsDir: ...\bin\scripts (ViceNet runs from ...\bin\plugins\ViceNet).
func uiScriptsDir() string {
	return filepath.Join(filepath.Dir(filepath.Dir(baseDir)), "scripts")
}

// guiPicture: a picture for a card or banner, copied into the scripts folder (the game UI only loads pictures
// from there); "" when there is none.
func guiPicture(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 || len(b) > 4<<20 {
		return ""
	}
	dir := filepath.Join(uiScriptsDir(), "vicenet_pics")
	if os.MkdirAll(dir, 0o755) != nil {
		return ""
	}
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, filepath.Base(path))
	dst := filepath.Join(dir, name)
	if st, err := os.Stat(dst); err != nil || st.Size() != int64(len(b)) {
		if os.WriteFile(dst, b, 0o644) != nil {
			return ""
		}
	}
	return "vicenet_pics/" + name
}

// overlayFallback: no Game UI bridge: ViceNet's own feed card (the phone-notification look), with the icon.
func overlayFallback(kind, title, body, pic string) {
	if body == "" {
		body, title = title, ""
	}
	if title == "" {
		title = "ViceNet"
	}
	feedNoticeOverlayPic(title, body, pic)
}

// ---- what each kind of ViceNet notice uses

// uiHintMsg: an info card (instructions, how-tos, "nobody heard you").
func uiHintMsg(text string) { gameUI(UICard, "ViceNet", text, 6, nil, uiIcon("info"), nil) }

// uiNote: a card with one of ViceNet's icons (info, sms, money, pin, heart, alert, people, car).
func uiNote(icon, title, text string) { gameUI(UICard, title, text, 6, nil, uiIcon(icon), nil) }

// uiToast: a short one-liner (money sent, an item handed over, a waypoint set).
func uiToast(text string) { gameUI(UIToast, "", text, 5, nil, "", nil) }

// uiTip: a status line (listening, thinking); a new one with the same tag replaces it, "" text takes it down.
func uiTip(tag, text string, secs float64) {
	if strings.TrimSpace(text) == "" {
		if guiOK() && gameConnected() {
			sendCmd("UI", "cancel", "", "", "0", "", "", "tag:"+tag)
		}
		return
	}
	gameUIReq(UITip, "", text, secs, nil, "", "tag:"+tag)
}

// uiBig: something big just happened (attacked, someone lost).
func uiBig(head, text string) { gameUI(UIBig, head, text, 5, nil, "", nil) }

// uiBanner: a banner headline (a meeting, an arrival).
func uiBanner(head string, pic string) { gameUI(UIBanner, head, "", 4, nil, pic, nil) }

// uiCard: a person's message or payment, with their picture.
func uiCard(npc, title, text string) { gameUI(UICard, title, text, 6, nil, avatarFor(npc), nil) }

// uiChoice: a question with up to four answers (1..4; 0 none; -1 can't ask).
func uiChoice(title, text string, answers []string, secs float64, f func(int)) {
	gameUI(UIChoice, title, text, secs, answers, "", f)
}

// gameConnected: ViceNet.asi is connected (else nothing can be shown in game).
func gameConnected() bool { return isConnected() }

// --- (2.0.23) no error spam ------------------------------------------------------------------------------
// An error notice shows once; the same error (and, when the connection is down, any network error) is then muted
// for 10 minutes. "The same" ignores numbers, quotes and ids, so "AI error: 503 from model X" and "... 502 from
// model Y" count as one.

var (
	errMuteMu sync.Mutex
	errMuted  = map[string]time.Time{}
)

var errWords = []string{"error", "failed", "fail:", "couldn't", "could not", "can't reach", "cannot", "unreachable", "timed out", "timeout", "refused", "no such host", "unavailable", "not responding", "429", "500", "502", "503", "504", "invalid api key", "unauthorized", "forbidden"}
var netWords = []string{"dial tcp", "no such host", "connection refused", "connection reset", "network is unreachable", "i/o timeout", "timed out", "timeout", "eof", "tls handshake", "context deadline", "no internet", "offline"}

func errorKey(text string) string {
	l := strings.ToLower(text)
	isErr := false
	for _, w := range errWords {
		if strings.Contains(l, w) {
			isErr = true
			break
		}
	}
	if !isErr {
		return ""
	}
	for _, w := range netWords {
		if strings.Contains(l, w) {
			return "network" // the connection's down: one notice for all of it
		}
	}
	var b strings.Builder
	n := 0
	for _, f := range strings.Fields(l) {
		f = strings.Trim(f, "\"'`()[]{}<>.,:;!?")
		if f == "" || strings.IndexFunc(f, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0 || strings.ContainsAny(f, "/@=") {
			continue
		}
		b.WriteString(f)
		b.WriteByte(' ')
		if n++; n >= 6 {
			break
		}
	}
	return b.String()
}

// errorRepeat: true when this is an error notice that was already shown in the last 10 minutes.
func errorRepeat(text string) bool {
	k := errorKey(text)
	if k == "" {
		return false
	}
	errMuteMu.Lock()
	defer errMuteMu.Unlock()
	if t, ok := errMuted[k]; ok && time.Since(t) < 10*time.Minute {
		return true
	}
	errMuted[k] = time.Now()
	if len(errMuted) > 200 {
		for kk, t := range errMuted {
			if time.Since(t) > 10*time.Minute {
				delete(errMuted, kk)
			}
		}
	}
	return false
}

// (2.0.89) duplicate notices
var (
	lastNoticeNs atomic.Int64
	dupMu        sync.Mutex
	dupSeen      = map[string]time.Time{}
)

func dupNotice(key string) bool {
	dupMu.Lock()
	defer dupMu.Unlock()
	now := time.Now()
	if t, ok := dupSeen[key]; ok && now.Sub(t) < 8*time.Second {
		return true
	}
	dupSeen[key] = now
	if len(dupSeen) > 200 {
		for k, t := range dupSeen {
			if now.Sub(t) > 8*time.Second {
				delete(dupSeen, k)
			}
		}
	}
	return false
}

// (2.1.3) one happening, one notice: two different parts of ViceNet often announce the same thing in their
// own words ("Camila is attacking you" from the action, "UNDER ATTACK: Camila is attacking you." from the
// event watcher). A notice whose words mostly match one shown in the last 10 s (whatever the title, case or
// punctuation) is dropped.
var recentNotes []struct {
	words map[string]bool
	at    time.Time
}

func noticeWords(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127 || r == '\'')
	}) {
		switch w {
		case "the", "a", "an", "is", "are", "you", "your", "to", "of", "and", "with", "now", "just":
			continue
		}
		m[w] = true
	}
	return m
}

func sameAsRecentNotice(body string) bool {
	w := noticeWords(body)
	if len(w) == 0 {
		return false
	}
	dupMu.Lock()
	defer dupMu.Unlock()
	now := time.Now()
	keep := recentNotes[:0]
	dup := false
	for _, r := range recentNotes {
		if now.Sub(r.at) > 10*time.Second {
			continue
		}
		keep = append(keep, r)
		both, small := 0, len(w)
		if len(r.words) < small {
			small = len(r.words)
		}
		for k := range w {
			if r.words[k] {
				both++
			}
		}
		if small >= 2 && float64(both) >= 0.75*float64(small) {
			dup = true
		}
	}
	recentNotes = keep
	if !dup {
		recentNotes = append(recentNotes, struct {
			words map[string]bool
			at    time.Time
		}{w, now})
	}
	return dup
}

// noticeShownSince: a notice went up after t (an action that announced itself).
func noticeShownSince(t time.Time) bool { return lastNoticeNs.Load() >= t.UnixNano() }

// runActionQuiet: an action's run; its result line only when the action didn't put up a notice of its own.
func runActionQuiet(a *ActionDef, s *Snapshot, n NPC, params map[string]string) string {
	t0 := time.Now()
	msg := a.run(s, n, params)
	if noticeShownSince(t0) {
		return ""
	}
	return msg
}
