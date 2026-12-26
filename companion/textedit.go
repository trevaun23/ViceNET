package main

// (2.2.45) Editing in ViceNet's text boxes (the "Say:" box and the phone's text box), as in any text field:
//
//	Ctrl+A select all        Ctrl+C copy (the selection, or everything)    Ctrl+X cut    Ctrl+V paste
//	Ctrl+Z undo the last change
//	Shift+Left/Right select a letter at a time; Ctrl+Shift+Left/Right a word at a time
//	Ctrl+Left/Right move a word; Home / End (with Shift: select to the start / end)
//	Backspace / Delete remove the selection, or the letter before / after the cursor (Ctrl: the word)
//	Shift+Insert paste, Ctrl+Insert copy
//
// Typing replaces the selection. Left/Right on their own still pick who you talk to (the "Say:" box) as before.
// The clipboard is Windows' own (clipboard_windows.go).

import "unicode"

const (
	vkHome   = 0x24
	vkEnd    = 0x23
	vkInsert = 0x2D
)

type lineEdit struct {
	caret, anchor, n int // anchor -1: nothing selected; n: the length last seen (changed elsewhere: caret to the end)
	undo             []rune
	hasUndo          bool
}

var (
	mainEdit  = lineEdit{anchor: -1}
	phoneEdit = lineEdit{anchor: -1}
)

// the modifiers held with the key being handled (keyMods: the plugin sends them with every key)
func ctrlHeld() bool  { return keyMods&modCtrl != 0 }
func shiftHeld() bool { return keyMods&modShift != 0 }
func altHeld() bool   { return keyMods&modAlt != 0 }

// sync: the text was changed somewhere else (sent, cleared, filled in): the cursor goes to its end.
func (e *lineEdit) sync(buf []rune) {
	if len(buf) != e.n {
		e.caret, e.anchor, e.n = len(buf), -1, len(buf)
	}
	if e.caret < 0 {
		e.caret = 0
	}
	if e.caret > len(buf) {
		e.caret = len(buf)
	}
	if e.anchor > len(buf) {
		e.anchor = -1
	}
}

func (e *lineEdit) sel() (int, int, bool) {
	if e.anchor < 0 || e.anchor == e.caret {
		return 0, 0, false
	}
	a, b := e.anchor, e.caret
	if a > b {
		a, b = b, a
	}
	return a, b, true
}

func (e *lineEdit) save(buf []rune) {
	e.undo = append([]rune(nil), buf...)
	e.hasUndo = true
}

func (e *lineEdit) set(buf *[]rune, nb []rune, caret int) {
	*buf = nb
	e.caret, e.anchor, e.n = caret, -1, len(nb)
}

// insert: s at the cursor (replacing the selection), at most max letters in all.
func (e *lineEdit) insert(buf *[]rune, s []rune, max int) {
	e.sync(*buf)
	b := *buf
	a, z, has := e.sel()
	if !has {
		a, z = e.caret, e.caret
	}
	room := max - (len(b) - (z - a))
	if room <= 0 {
		return
	}
	if len(s) > room {
		s = s[:room]
	}
	e.save(b)
	nb := make([]rune, 0, len(b)+len(s))
	nb = append(nb, b[:a]...)
	nb = append(nb, s...)
	nb = append(nb, b[z:]...)
	e.set(buf, nb, a+len(s))
}

func wordLeft(b []rune, i int) int {
	for i > 0 && unicode.IsSpace(b[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(b[i-1]) {
		i--
	}
	return i
}

func wordRight(b []rune, i int) int {
	for i < len(b) && !unicode.IsSpace(b[i]) {
		i++
	}
	for i < len(b) && unicode.IsSpace(b[i]) {
		i++
	}
	return i
}

// cleanPaste: one line, no control characters.
func cleanPaste(s string) []rune {
	var out []rune
	for _, r := range s {
		switch {
		case r == '\r':
		case r == '\n' || r == '\t':
			if len(out) > 0 && out[len(out)-1] != ' ' {
				out = append(out, ' ')
			}
		case r >= 0x20:
			out = append(out, r)
		}
	}
	return out
}

// editKey: an editing key for this text box. false: not an editing key (Enter, Up/Down, plain Left/Right, Esc,
// Backspace on an empty box): the box's own handling decides, as before.
func editKey(buf *[]rune, e *lineEdit, vk int, ch rune, max int) bool {
	e.sync(*buf)
	b := *buf
	move := func(to int) {
		if to < 0 {
			to = 0
		}
		if to > len(b) {
			to = len(b)
		}
		if shiftHeld() {
			if e.anchor < 0 {
				e.anchor = e.caret
			}
		} else {
			e.anchor = -1
		}
		e.caret = to
	}
	del := func(a, z int) {
		if a < 0 {
			a = 0
		}
		if z > len(b) {
			z = len(b)
		}
		if a >= z {
			return
		}
		e.save(b)
		nb := append(append([]rune(nil), b[:a]...), b[z:]...)
		e.set(buf, nb, a)
	}
	if ctrlHeld() && !altHeld() { // Ctrl+Alt is AltGr: a letter, typed below
		switch vk {
		case 'A':
			e.anchor, e.caret = 0, len(b)
			return true
		case 'C', vkInsert:
			if a, z, ok := e.sel(); ok {
				clipboardSet(string(b[a:z]))
			} else if len(b) > 0 {
				clipboardSet(string(b))
			}
			return true
		case 'X':
			a, z, ok := e.sel()
			if !ok {
				a, z = 0, len(b)
			}
			if z > a {
				clipboardSet(string(b[a:z]))
				del(a, z)
			}
			return true
		case 'V':
			if s := cleanPaste(clipboardGet()); len(s) > 0 {
				e.insert(buf, s, max)
			}
			return true
		case 'Z':
			if e.hasUndo {
				u := e.undo
				e.save(b)
				e.set(buf, u, len(u))
			}
			return true
		case vkLeft:
			move(wordLeft(b, e.caret))
			return true
		case vkRight:
			move(wordRight(b, e.caret))
			return true
		case vkBack:
			if a, z, ok := e.sel(); ok {
				del(a, z)
			} else if e.caret > 0 {
				del(wordLeft(b, e.caret), e.caret)
			} else {
				return len(b) > 0
			}
			return true
		case vkDelete:
			if a, z, ok := e.sel(); ok {
				del(a, z)
			} else {
				del(e.caret, wordRight(b, e.caret))
			}
			return true
		case vkHome:
			move(0)
			return true
		case vkEnd:
			move(len(b))
			return true
		}
		if ch >= 0x20 || (vk >= 'A' && vk <= 'Z') || (vk >= '0' && vk <= '9') {
			return true // another Ctrl+letter: nothing typed
		}
		return false
	}
	switch {
	case vk == vkInsert && shiftHeld():
		if s := cleanPaste(clipboardGet()); len(s) > 0 {
			e.insert(buf, s, max)
		}
		return true
	case (vk == vkLeft || vk == vkRight) && shiftHeld():
		if vk == vkLeft {
			move(e.caret - 1)
		} else {
			move(e.caret + 1)
		}
		return true
	case vk == vkHome:
		move(0)
		return true
	case vk == vkEnd:
		move(len(b))
		return true
	case vk == vkDelete:
		if a, z, ok := e.sel(); ok {
			del(a, z)
		} else {
			del(e.caret, e.caret+1)
		}
		return true
	case vk == vkBack:
		if a, z, ok := e.sel(); ok {
			del(a, z)
			return true
		}
		if e.caret > 0 {
			del(e.caret-1, e.caret)
			return true
		}
		return false // empty box (or the cursor at the start of nothing): the box's own Backspace (back, close)
	case ch >= 0x20:
		e.insert(buf, []rune{ch}, max)
		return true
	}
	if vk == vkLeft || vk == vkRight { // plain arrows: the box's own use (who you talk to); the selection goes
		e.anchor = -1
	}
	return false
}

// editView: the text split around the selection and the cursor, the window kept to the last ~width letters with
// the cursor in it: before, selected, after, and where the cursor is within the shown text.
func editView(buf []rune, e *lineEdit, width int) (before, selected, after string, caretAt int) {
	e.sync(buf)
	start := 0
	if len(buf) > width {
		start = len(buf) - width
		if e.caret < start {
			start = e.caret
		}
	}
	end := start + width
	if end > len(buf) {
		end = len(buf)
	}
	a, z, has := e.sel()
	if !has {
		a, z = e.caret, e.caret
	}
	clip := func(i int) int {
		if i < start {
			return start
		}
		if i > end {
			return end
		}
		return i
	}
	a, z = clip(a), clip(z)
	return string(buf[start:a]), string(buf[a:z]), string(buf[z:end]), clip(e.caret) - start
}

// phoneShown (2.2.45): the phone's text as shown: a selection in [brackets], a cursor "|" when it isn't at the end
// (the phone draws one line of text, without highlighting).
func phoneShown() string {
	b := phoneTyped
	phoneEdit.sync(b)
	if a, z, ok := phoneEdit.sel(); ok {
		return string(b[:a]) + "[" + string(b[a:z]) + "]" + string(b[z:])
	}
	if phoneEdit.caret < len(b) {
		return string(b[:phoneEdit.caret]) + "|" + string(b[phoneEdit.caret:])
	}
	return string(b)
}
