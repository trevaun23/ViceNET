package main

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// (2.1.60) A form in the text box's look: a few fields and three buttons (Accept, Deny, Deny (silent)), for the
// employee actions (hire, fire, change role, raise). Up/Down move between the fields and the buttons (the one you're
// on is lit, with a teal bar); typing goes into a text field, Backspace takes a letter off; Left/Right go through a
// field's choices (on Role: the roles you've given before, filling in their description); Enter goes to the next
// field, and on the buttons does the one that's lit. Esc is Deny (silent).

type formField struct {
	Key, Label string
	Kind       string   // text | number | toggle | choice | people | place | info
	Value      string   // what's in it (people: "id|Name" joined by ";")
	Options    []string // choice: the choices; text: what Left/Right go through (Role: past roles)
	Help       string
	Max        int // number: the most it takes (0: no limit)
	pick       int // people / place: the choice Left/Right is on
	// When: shown only while this says so (nil: always), e.g. the cut only for a partnership
	When func(f *formDef) bool
}

func (f *formDef) shown(i int) bool {
	return f.Fields[i].When == nil || f.Fields[i].When(f)
}

// skip: a row Up/Down passes over (info rows, hidden rows)
func (f *formDef) skip(i int) bool {
	return f.Fields[i].Kind == "info" || !f.shown(i)
}

type formDef struct {
	Title  string
	Fields []formField
	// OnPick: Left/Right landed on an option of a text field (Role: fill the description in)
	OnPick func(f *formDef, field int)
	// Choices for people (nearby people: "id|Name") and place (labels) fields, asked when drawn
	People func() []string
	Places func(query string) []string
	OnDone func(button int, f *formDef) // 0 Accept, 1 Deny, 2 Deny (silent)
	// Buttons (2.2.45): other button labels (an edit form: "Confirm changes", "Cancel"); empty: the three above.
	// The first is the one that does it; Esc is always "not done" (2).
	Buttons []string
}

func (f *formDef) buttons() []string {
	if f != nil && len(f.Buttons) > 0 {
		return f.Buttons
	}
	return []string{"Accept", "Deny", "Deny (silent)"}
}

var (
	formMu  sync.Mutex
	formCur *formDef
	formRow int // 0..len(Fields)-1: a field; len(Fields): the buttons
	formBtn int
)

func (f *formDef) val(key string) string {
	for _, x := range f.Fields {
		if x.Key == key {
			return strings.TrimSpace(x.Value)
		}
	}
	return ""
}

func (f *formDef) set(key, v string) {
	for i := range f.Fields {
		if f.Fields[i].Key == key {
			f.Fields[i].Value = v
		}
	}
}

// openForm shows the form (one at a time: a new one waits until the open one is answered).
func openForm(f *formDef) bool {
	formMu.Lock()
	if formCur != nil {
		uiMu.Lock()
		shown := menuOpen && cur() == pgForm
		uiMu.Unlock()
		if shown {
			formMu.Unlock()
			return false
		}
		formCur = nil // closed some other way: let it go
	}
	formCur, formRow, formBtn = f, 0, 0
	for formRow < len(f.Fields) && f.skip(formRow) {
		formRow++
	}
	formMu.Unlock()
	uiMu.Lock()
	menuOpen = true
	stack = []page{pgForm}
	uiMu.Unlock()
	sendCmd("CAPTURE", "1")
	uiDirty()
	return true
}

func formOpen() bool {
	formMu.Lock()
	defer formMu.Unlock()
	return formCur != nil
}

func finishForm(btn int) {
	formMu.Lock()
	f := formCur
	formCur = nil
	formMu.Unlock()
	closeMenu()
	if f != nil && f.OnDone != nil {
		go f.OnDone(btn, f)
	}
}

func peopleIn(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ";") {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

func personName(entry string) string {
	if i := strings.Index(entry, "|"); i >= 0 {
		return entry[i+1:]
	}
	return entry
}

func keyForm(vk int, ch rune) {
	formMu.Lock()
	f := formCur
	if f == nil {
		formMu.Unlock()
		return
	}
	n := len(f.Fields)
	move := func(d int) {
		for {
			formRow += d
			if formRow < 0 {
				formRow = 0
				for formRow < n && f.skip(formRow) {
					formRow++
				}
				return
			}
			if formRow > n {
				formRow = n
				return
			}
			if formRow == n || !f.skip(formRow) {
				return
			}
		}
	}
	var done = -1
	switch {
	case vk == vkEscape:
		done = 2
	case vk == vkUp:
		move(-1)
	case vk == vkDown || vk == vkTab:
		move(1)
	case formRow == n: // the buttons
		switch vk {
		case vkLeft:
			nb := len(f.buttons())
			formBtn = (formBtn + nb - 1) % nb
		case vkRight:
			formBtn = (formBtn + 1) % len(f.buttons())
		case vkReturn:
			done = formBtn
		case vkBack:
			move(-1)
		}
	default:
		fl := &f.Fields[formRow]
		switch fl.Kind {
		case "toggle":
			if vk == vkLeft || vk == vkRight || ch == ' ' {
				if fl.Value == "yes" {
					fl.Value = "no"
				} else {
					fl.Value = "yes"
				}
			} else if vk == vkReturn {
				move(1)
			}
		case "choice":
			if len(fl.Options) > 0 && (vk == vkLeft || vk == vkRight) {
				i := indexOf(fl.Options, fl.Value)
				if vk == vkRight {
					i = (i + 1) % len(fl.Options)
				} else {
					i = (i - 1 + len(fl.Options)) % len(fl.Options)
				}
				fl.Value = fl.Options[i]
			} else if vk == vkReturn {
				move(1)
			}
		case "people":
			cands := []string{}
			if f.People != nil {
				formMu.Unlock()
				cands = f.People()
				formMu.Lock()
				if formCur != f {
					formMu.Unlock()
					return
				}
				fl = &f.Fields[formRow]
			}
			switch {
			case (vk == vkLeft || vk == vkRight) && len(cands) > 0:
				if vk == vkRight {
					fl.pick = (fl.pick + 1) % len(cands)
				} else {
					fl.pick = (fl.pick - 1 + len(cands)) % len(cands)
				}
			case vk == vkReturn && len(cands) > 0:
				c := cands[fl.pick%len(cands)]
				in := peopleIn(fl.Value)
				if j := indexOf(in, c); j >= 0 {
					in = append(in[:j], in[j+1:]...)
				} else {
					in = append(in, c)
				}
				fl.Value = strings.Join(in, ";")
			case vk == vkBack:
				in := peopleIn(fl.Value)
				if len(in) > 1 {
					fl.Value = strings.Join(in[:len(in)-1], ";")
				}
			case vk == vkReturn:
				move(1)
			}
		case "place":
			opts := []string{}
			if f.Places != nil {
				q := fl.Help
				formMu.Unlock()
				opts = f.Places(q)
				formMu.Lock()
				if formCur != f {
					formMu.Unlock()
					return
				}
				fl = &f.Fields[formRow]
			}
			switch {
			case (vk == vkLeft || vk == vkRight) && len(opts) > 0:
				i := indexOf(opts, fl.Value)
				if vk == vkRight {
					i = (i + 1) % len(opts)
				} else {
					i = (i - 1 + len(opts)) % len(opts)
				}
				fl.Value = opts[i]
			case vk == vkBack:
				if r := []rune(fl.Help); len(r) > 0 {
					fl.Help = string(r[:len(r)-1])
				}
			case vk == vkReturn:
				move(1)
			case ch >= ' ':
				fl.Help += string(ch) // the search text (Help holds it on a place field)
				formMu.Unlock()
				if f.Places != nil {
					if o := f.Places(fl.Help); len(o) > 0 {
						formMu.Lock()
						if formCur == f {
							f.Fields[formRow].Value = o[0]
						}
						formMu.Unlock()
					}
				}
				formMu.Lock()
			}
		default: // text, number
			switch {
			case vk == vkReturn:
				move(1)
			case vk == vkBack:
				if r := []rune(fl.Value); len(r) > 0 {
					fl.Value = string(r[:len(r)-1])
				}
			case (vk == vkLeft || vk == vkRight) && len(fl.Options) > 0:
				fl.pick = (fl.pick + map[bool]int{true: 1, false: len(fl.Options) - 1}[vk == vkRight]) % len(fl.Options)
				fl.Value = fl.Options[fl.pick]
				if f.OnPick != nil {
					f.OnPick(f, formRow)
				}
			case ch >= ' ':
				if fl.Kind == "number" && !(ch >= '0' && ch <= '9' || ch == '.' || ch == ':') {
					break
				}
				if len([]rune(fl.Value)) < 160 {
					fl.Value += string(ch)
				}
				if fl.Kind == "number" && fl.Max > 0 {
					if v, err := strconv.Atoi(fl.Value); err == nil && v > fl.Max {
						fl.Value = strconv.Itoa(fl.Max)
					}
				}
			}
		}
	}
	formMu.Unlock()
	if done >= 0 {
		finishForm(done)
		return
	}
	uiDirty()
}

func indexOf(l []string, v string) int {
	for i, x := range l {
		if x == v {
			return i
		}
	}
	return -1
}

// drawForm: the form, centred above the text box (called with uiMu held).
func drawForm(fr *frame) {
	formMu.Lock()
	f := formCur
	if f == nil {
		formMu.Unlock()
		return
	}
	row, btn := formRow, formBtn
	fields := append([]formField(nil), f.Fields...)
	vis := make([]bool, len(fields))
	nVis := 0
	for i := range fields {
		vis[i] = f.shown(i)
		if vis[i] {
			nVis++
		}
	}
	formMu.Unlock()
	var cands, places []string
	if row < len(fields) {
		switch fields[row].Kind {
		case "people":
			if f.People != nil {
				uiMu.Unlock()
				cands = f.People()
				uiMu.Lock()
			}
		case "place":
			if f.Places != nil {
				uiMu.Unlock()
				places = f.Places(fields[row].Help)
				uiMu.Lock()
			}
		}
	}
	const rowH = 0.034
	const lineH = 0.022 // (2.2.4) each extra line of a long text field
	x, w := 0.26, 0.48
	// (2.2.4) a long text (a job's description) wraps onto more lines while you're on it, up to 6, the end (where
	// you type) always in view; off it, its first line with "..." at the end. Before, it was cut at 62 characters
	// and what you typed past that couldn't be seen.
	var wrapped []string
	if row < len(fields) && formWraps(fields[row]) {
		wrapped = formWrap(fields[row].Value+"|", 62)
		if len(wrapped) > 6 {
			wrapped = append([]string{"..."}, wrapped[len(wrapped)-5:]...)
		}
	}
	extra := 0.0
	if len(wrapped) > 1 {
		extra = lineH * float64(len(wrapped)-1)
	}
	h := 0.05 + rowH*float64(nVis) + 0.075 + extra
	y := 0.5 - h/2
	if y < 0.04 {
		y = 0.04
	}
	fr.rect(x, y, w, h, colBody)
	fr.rect(x, y, w, 0.038, colHeader)
	fr.rect(x, y, 0.004, h, colAccent)
	fr.text(x+0.014, y+0.009, txtSz, colAccent, 0, f.Title)
	fr.text(x+w-0.012, y+0.012, smallS, colDim, 2, "Up/Down: move  -  Left/Right: choose  -  Enter: next / press  -  Esc: close")
	yy := y + 0.046
	for i, fl := range fields {
		if !vis[i] {
			continue
		}
		sel := i == row
		if sel && len(wrapped) > 1 {
			hh := rowH - 0.002 + lineH*float64(len(wrapped)-1)
			fr.rect(x+0.006, yy-0.002, w-0.012, hh, colSel)
			fr.rect(x+0.006, yy-0.002, 0.003, hh, colAccent)
			fr.text(x+0.016, yy+0.008, smallS, colAccent, 0, fl.Label)
			for k, ln := range wrapped {
				fr.text(x+0.15, yy+0.008+lineH*float64(k), smallS, colText, 0, ln)
			}
			yy += rowH + lineH*float64(len(wrapped)-1)
			continue
		}
		if sel {
			fr.rect(x+0.006, yy-0.002, w-0.012, rowH-0.002, colSel)
			fr.rect(x+0.006, yy-0.002, 0.003, rowH-0.002, colAccent)
		}
		if !sel && formWraps(fl) && len([]rune(fl.Value)) > 62 {
			fr.text(x+0.016, yy+0.008, smallS, colDim, 0, fl.Label)
			fr.text(x+0.15, yy+0.008, smallS, colText, 0, string([]rune(fl.Value)[:59])+"...")
			yy += rowH
			continue
		}
		lc := uint32(colDim)
		if sel {
			lc = colAccent
		}
		fr.text(x+0.016, yy+0.008, smallS, lc, 0, fl.Label)
		v := fl.Value
		vc := uint32(colText)
		switch fl.Kind {
		case "toggle":
			if v == "yes" {
				v = "Yes"
			} else {
				v = "No"
			}
			if sel {
				v = "< " + v + " >"
			}
		case "choice":
			if sel {
				v = "< " + v + " >"
			}
		case "people":
			var names []string
			for _, p := range peopleIn(v) {
				names = append(names, personName(p))
			}
			v = strings.Join(names, ", ")
			if sel && len(cands) > 0 {
				c := cands[fl.pick%len(cands)]
				verb := "add"
				if indexOf(peopleIn(fl.Value), c) >= 0 {
					verb = "remove"
				}
				v = fmt.Sprintf("%s   < Enter: %s %s >", v, verb, personName(c))
			}
		case "place":
			if sel {
				q := fl.Help
				if q == "" {
					q = "type to search"
				}
				v = "< " + v + " >   search: " + q
				if len(places) == 0 {
					v += " (nothing found)"
				}
			}
		case "info":
			vc = colDim
		default:
			if sel {
				v += "|"
				if len(fl.Options) > 0 {
					v += "   < > past ones"
				}
				if fl.Help != "" {
					v += "   (" + fl.Help + ")"
				}
			}
		}
		if v == "" || v == "|" {
			if !sel {
				v, vc = "-", colDim
			}
		}
		fr.text(x+0.15, yy+0.008, smallS, vc, 0, truncate(v, 62))
		yy += rowH
	}
	// the buttons
	yy += 0.012
	labels := f.buttons()
	bx := x + 0.016
	for i, l := range labels {
		bw := 0.11
		if w := textW(l, smallS) + 0.03; w > bw {
			bw = w
		}
		bg, tc := uint32(0x232A36F0), uint32(colDim)
		if row == len(fields) && i == btn {
			bg, tc = colAccent, 0x0E1117FF
		}
		fr.rect(bx, yy, bw, 0.034, bg)
		fr.text(bx+bw/2, yy+0.009, smallS, tc, 1, l)
		bx += bw + 0.012
	}
}

// formWraps (2.2.4): a free-text field (not a toggle, choice, person or place).
func formWraps(f formField) bool {
	switch f.Kind {
	case "toggle", "choice", "people", "place", "info", "number":
		return false
	}
	return true
}

// formWrap: the text in lines of at most n characters, broken between words where it can be.
func formWrap(t string, n int) []string {
	r := []rune(t)
	var out []string
	for len(r) > n {
		cut := n
		for k := n; k > n/2; k-- {
			if r[k] == ' ' {
				cut = k
				break
			}
		}
		out = append(out, strings.TrimRight(string(r[:cut]), " "))
		r = r[cut:]
		for len(r) > 0 && r[0] == ' ' {
			r = r[1:]
		}
	}
	return append(out, string(r))
}
