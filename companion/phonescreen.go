package main

import (
	"encoding/json"
	"strings"
)

// ViceNet opened from its icon on the game's phone is drawn on the phone's own display (scripts\lib\
// vicenet_phone_screen.luau) and can be used with a controller; opened with its hotkey it stays the panel it was.

var phoneFromTile bool // uiMu: the open phone was opened from the game phone's icon

// phonePartLen: a longer message is sent to the phone's display in parts, each its own scroll step: the display
// shows about 300 letters at a time.
const phonePartLen = 160

func phoneParts(msgs []PhoneMsg) []PhoneMsg {
	out := make([]PhoneMsg, 0, len(msgs))
	for _, m := range msgs {
		parts := splitWords(phoneText(m.Text), phonePartLen)
		for i, p := range parts {
			q := m
			q.Text = p
			if i < len(parts)-1 {
				q.Action = ""
			}
			out = append(out, q)
		}
	}
	return out
}

// splitWords cuts s into pieces of at most n letters, between words where it can.
func splitWords(s string, n int) []string {
	r := []rune(s)
	var out []string
	for len(r) > n {
		cut := n
		for i := n; i > n/2; i-- {
			if r[i] == ' ' {
				cut = i
				break
			}
		}
		out = append(out, strings.TrimSpace(string(r[:cut])))
		r = []rune(strings.TrimSpace(string(r[cut:])))
	}
	return append(out, string(r))
}

// phoneAscii: punctuation VISE's overlay font and the phone's letters don't both have ("wild ? a robbery").
var phoneAscii = strings.NewReplacer("…", "...", "’", "'", "‘", "'", "“", "\"", "”", "\"", "–", "-", "—", "-", "→", "->", "←", "<-", "•", "·")

// onPhonePad: a controller button while ViceNet is on the phone's display: up, down, ok, back.
func onPhonePad(line []byte) {
	var v struct {
		K string `json:"k"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	phonePad(v.K)
}

func phonePad(k string) {
	uiMu.Lock()
	on, p := menuOpen && phoneFromTile && isPhonePage(cur()), cur()
	uiMu.Unlock()
	if !on {
		return
	}
	switch k {
	case "up":
		keyPhone(p, vkUp, 0)
	case "down":
		keyPhone(p, vkDown, 0)
	case "ok":
		keyPhone(p, vkReturn, 0)
	case "back":
		if p == pgPhone {
			keyPhone(p, vkBack, 0) // out of the archived chats first, then the phone's home screen
		} else {
			keyPhone(p, vkEscape, 0) // one page back, whatever was typed
		}
	}
}

// phoneGone: the game's phone was put away with ViceNet on its display: ViceNet closes with it.
func phoneGone() {
	uiMu.Lock()
	on := menuOpen && phoneFromTile && isPhonePage(cur())
	uiMu.Unlock()
	if on {
		closeMenu()
	}
}
