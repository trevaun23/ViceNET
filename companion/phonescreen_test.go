package main

import (
	"strings"
	"testing"
	"time"
)

func TestPhoneScreenLocal(t *testing.T) {
	long := strings.Repeat("palavra com acento é ", 30)
	p := phoneParts([]PhoneMsg{{From: "npc", Text: "hi", Action: "a"}, {From: "npc", Text: long, Action: "b"}, {From: "npc", Text: strings.Repeat("x", 450)}})
	var all []string
	for _, m := range p {
		if n := len([]rune(m.Text)); n > phonePartLen || n == 0 {
			t.Fatalf("part of %d letters", n)
		}
		all = append(all, m.Text)
	}
	if got := strings.Join(all[1:len(all)-3], " "); got != strings.TrimSpace(long) {
		t.Fatalf("text lost:\n%q\n%q", got, strings.TrimSpace(long))
	}
	if p[0].Action != "a" || p[1].Action != "" || p[len(p)-4].Action != "b" {
		t.Fatal("the action belongs to the last part")
	}
	flag := func() string {
		uiMu.Lock()
		defer uiMu.Unlock()
		h := strings.Split(strings.Split(phoneViewLocked(time.Now()), "\x1D")[0], "\x1F")
		return h[len(h)-1]
	}
	defer closeMenu()
	openPhoneFrom(true)
	if flag() != "1" {
		t.Fatal("opened from the icon")
	}
	openPhoneFrom(false)
	if flag() != "0" {
		t.Fatal("opened with the hotkey")
	}
	phonePad("back")
	phoneGone()
	if uiMu.Lock(); !menuOpen {
		t.Fatal("the hotkey's panel is not the controller's")
	}
	uiMu.Unlock()
	openPhoneFrom(true)
	uiMu.Lock()
	stack = []page{pgPhone, pgThread}
	phoneKey, phoneTyped = "nobody", []rune("abc")
	uiMu.Unlock()
	phonePad("back")
	uiMu.Lock()
	open, pg := menuOpen, cur()
	uiMu.Unlock()
	if !open || pg != pgPhone {
		t.Fatal("B in a conversation: back to the list")
	}
	phonePad("back")
	uiMu.Lock()
	open = menuOpen
	uiMu.Unlock()
	if open {
		t.Fatal("B on the list: closed")
	}
	openPhoneFrom(true)
	phoneGone()
	uiMu.Lock()
	open = menuOpen
	uiMu.Unlock()
	if open {
		t.Fatal("closed with the phone")
	}
	if phoneAscii.Replace("wild — a “robbery”…") != `wild - a "robbery"...` {
		t.Fatal("punctuation")
	}
	if a, b := emojiText("see ya 😏🏽"), emojiText("🦩"); a != "see ya ;)" || b != "(emoji)" {
		t.Fatalf("emoji: %q %q", a, b)
	}
}
