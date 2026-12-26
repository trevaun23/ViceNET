package main

import (
	"strings"
	"testing"
)

// (2.2.45) the text box: Ctrl+A/C/X/V/Z, Shift+arrows, Home/End, Delete, typing over a selection

func edKey(buf *[]rune, e *lineEdit, mods int, vk int, ch rune) bool {
	old := keyMods
	keyMods = mods
	defer func() { keyMods = old }()
	return editKey(buf, e, vk, ch, 240)
}

func TestTextBoxEditing(t *testing.T) {
	buf := []rune("hello there friend")
	e := lineEdit{anchor: -1}
	// Ctrl+A, Ctrl+C: everything copied
	edKey(&buf, &e, modCtrl, 'A', 'a')
	edKey(&buf, &e, modCtrl, 'C', 'c')
	if clipboardGet() != "hello there friend" {
		t.Fatalf("Ctrl+A, Ctrl+C: %q", clipboardGet())
	}
	// typing over a selection replaces it
	edKey(&buf, &e, 0, 'Y', 'y')
	if string(buf) != "y" {
		t.Fatalf("typing replaces the selection: %q", string(buf))
	}
	// Ctrl+Z brings it back
	edKey(&buf, &e, modCtrl, 'Z', 'z')
	if string(buf) != "hello there friend" {
		t.Fatalf("Ctrl+Z: %q", string(buf))
	}
	// Shift+Left x6 from the end selects "friend"; Ctrl+X cuts it
	for i := 0; i < 6; i++ {
		edKey(&buf, &e, modShift, vkLeft, 0)
	}
	edKey(&buf, &e, modCtrl, 'X', 'x')
	if string(buf) != "hello there " || clipboardGet() != "friend" {
		t.Fatalf("Shift+Left, Ctrl+X: %q / %q", string(buf), clipboardGet())
	}
	// Home, then Ctrl+V pastes at the start
	edKey(&buf, &e, 0, vkHome, 0)
	edKey(&buf, &e, modCtrl, 'V', 'v')
	if string(buf) != "friendhello there " {
		t.Fatalf("Home, Ctrl+V: %q", string(buf))
	}
	// Delete removes the letter after the cursor; End goes back to the end
	edKey(&buf, &e, 0, vkDelete, 0)
	if string(buf) != "friendello there " {
		t.Fatalf("Delete: %q", string(buf))
	}
	edKey(&buf, &e, 0, vkEnd, 0)
	edKey(&buf, &e, 0, 'X', '!')
	if !strings.HasSuffix(string(buf), "there !") {
		t.Fatalf("End, typing: %q", string(buf))
	}
	// Ctrl+Shift+Left selects a word; Ctrl+Backspace deletes a word
	edKey(&buf, &e, modCtrl, vkBack, 0)
	if string(buf) != "friendello there " {
		t.Fatalf("Ctrl+Backspace: %q", string(buf))
	}
	// a pasted line break becomes a space
	clipboardSet("two\nlines")
	edKey(&buf, &e, modCtrl, 'V', 'v')
	if !strings.HasSuffix(string(buf), "two lines") {
		t.Fatalf("paste of two lines: %q", string(buf))
	}
	// Ctrl+another letter types nothing
	n := len(buf)
	if !edKey(&buf, &e, modCtrl, 'Q', 'q') || len(buf) != n {
		t.Fatal("Ctrl+Q types nothing")
	}
	// plain Left/Right are the box's own (who you talk to)
	if edKey(&buf, &e, 0, vkLeft, 0) {
		t.Fatal("plain Left is left to the text box (picking who you talk to)")
	}
	// Backspace with nothing typed is the box's own (back / close)
	empty := []rune{}
	e2 := lineEdit{anchor: -1}
	if edKey(&empty, &e2, 0, vkBack, 0) {
		t.Fatal("Backspace on an empty box goes back, as before")
	}
	// AltGr (Ctrl+Alt) still types the letter
	if !edKey(&empty, &e2, modCtrl|modAlt, 'Q', '@') || string(empty) != "@" {
		t.Fatalf("AltGr letter: %q", string(empty))
	}
}

func TestTextBoxChangedElsewhere(t *testing.T) {
	buf := []rune("abc")
	e := lineEdit{anchor: -1}
	edKey(&buf, &e, 0, vkHome, 0)
	buf = []rune("filled in elsewhere") // e.g. a location filled in
	edKey(&buf, &e, 0, 'X', '.')
	if string(buf) != "filled in elsewhere." {
		t.Fatalf("text changed elsewhere: the cursor goes to its end: %q", string(buf))
	}
	b, sel, a, _ := editView([]rune("hello"), &lineEdit{caret: 1, anchor: 3, n: 5}, 70)
	if b != "h" || sel != "el" || a != "lo" {
		t.Fatalf("view: %q %q %q", b, sel, a)
	}
}

func TestFormButtons(t *testing.T) {
	if b := (&formDef{}).buttons(); len(b) != 3 || b[0] != "Accept" {
		t.Fatal(b)
	}
	if b := (&formDef{Buttons: []string{"Confirm changes", "Cancel"}}).buttons(); b[0] != "Confirm changes" || b[1] != "Cancel" {
		t.Fatal(b)
	}
}
