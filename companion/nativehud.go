package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Native HUD (2.0.20): ViceNet's notices and subtitles in the game's own UI, through ViceNet.asi calling the
// game's help-text, titled-message and subtitle functions directly (build 1.0.2.1, byte-checked before use; the
// layout VIper documents). The order for a notice: VISE's own Game UI bridge (Luau) when it's there, else this,
// else ViceNet's overlay card. Subtitles (Settings: "In the game's own subtitles", the default) go to the game's
// subtitle line. Only the text box and the ViceNet phone stay ViceNet's own drawing (and a multiple-choice
// question, which the game's help text can't take answers for).

var (
	nhMu                    sync.Mutex
	nhText, nhTitled, nhSub bool
	nhWhy                   string
)

func onNativeHUD(line []byte) {
	var v struct {
		Text, Titled, Subs bool
		Why                string
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	nhMu.Lock()
	nhText, nhTitled, nhSub, nhWhy = v.Text, v.Titled, v.Subs, v.Why
	nhMu.Unlock()
	logf("native HUD: help text %v, titled messages %v, subtitles %v%s", v.Text, v.Titled, v.Subs, map[bool]string{true: " (" + v.Why + ")", false: ""}[v.Why != ""])
}

func nhOK() (text, titled, subs bool) {
	nhMu.Lock()
	defer nhMu.Unlock()
	return nhText && gameConnected(), nhTitled && gameConnected(), nhSub && gameConnected()
}

// nativeNotice: a notice in the game's own UI; false when it can't be.
func nativeNotice(kind, title, body string, secs float64) bool {
	text, titled, _ := nhOK()
	if secs <= 0 {
		secs = 5
	}
	if kind == UIBig && titled {
		sendCmd("NHUD", "title", fmt.Sprint(int(secs)), title, body)
		return true
	}
	if !text {
		return false
	}
	t := body
	if title != "" && title != "ViceNet" && body != "" {
		t = title + ": " + body
	} else if body == "" {
		t = title
	}
	sendCmd("NHUD", "help", fmt.Sprint(int(secs)), uiText(t))
	return true
}

// nativeSubtitle: a line in the game's own subtitles; false when they're off / not available.
func nativeSubtitle(who, text string, d time.Duration) bool {
	// (2.0.62) never: every line is ViceNet's own subtitle again (the game's subtitle line pushed lines out,
	// cut them short and lost the overhead look); kept only so the bridge code stays in one piece
	if true {
		return false
	}
	if _, _, subs := nhOK(); !subs {
		return false
	}
	line := strings.TrimSpace(text)
	if who != "" {
		line = who + ": " + line
	}
	sendCmd("NHUD", "sub", fmt.Sprint(d.Milliseconds()), strings.Map(func(r rune) rune {
		if r < 0x20 {
			return ' '
		}
		return r
	}, line))
	return true
}

func nativeHUDStatus() map[string]any {
	nhMu.Lock()
	defer nhMu.Unlock()
	return map[string]any{"help_text": nhText, "titled": nhTitled, "subtitles": nhSub, "why": nhWhy}
}
