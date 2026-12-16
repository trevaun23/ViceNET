package main

import (
	"fmt"
	"strings"
	"time"
)

// The in-game side of group chats (1.23): the list, the group settings page and the @ picker.

var (
	mentionOn   bool
	mentionIdx  int
	grpEditID   string // "" = a new group
	grpEditName []rune
	grpEditSel  = map[string]bool{}
	grpEditRows []Contact
)

// phoneList: the phone's list: groups, then contacts, then "+ New group".
// phoneArchived (2.0.5): the phone shows the archived chats (contacts who died).
var phoneArchived bool

func phoneList() []Contact {
	if phoneArchived {
		return append(archivedContacts(), Contact{Key: "archback", Name: "< Back to messages", Label: "Archived", Level: "chats with people who died"})
	}
	var out []Contact
	for _, g := range groupList() {
		k := groupPrefix + g.ID
		c := Contact{Key: k, Name: g.Name, Label: "Group", Level: fmt.Sprintf("%d people", len(g.Members)+1)}
		th := thread(k)
		for _, m := range th {
			if m.From == "npc" && !m.Read {
				c.Unread++
			}
		}
		if len(th) > 0 {
			l := th[len(th)-1]
			c.Last, c.LastTime = l.Text, l.Time
			if l.From == "npc" {
				c.Last = strings.Fields(hrtName(l.Who) + " x")[0] + ": " + l.Text
			}
		}
		phoneMu.Lock()
		c.Typing = phoneTyping[k]
		phoneMu.Unlock()
		out = append(out, c)
	}
	out = append(out, contacts()...)
	out = append(out, Contact{Key: "newgroup", Name: "+ New group", Label: "Group chat", Level: "pick 2+ contacts"},
		Contact{Key: "addnum", Name: "+ Add contact by number", Label: "Contacts", Level: "type the number"})
	if a := archivedContacts(); len(a) > 0 {
		out = append(out, Contact{Key: "archived", Name: fmt.Sprintf("Archived chats (%d)", len(a)), Label: "Archived", Level: "people who died"})
	}
	return out
}

func openGroupEdit(id string) {
	rows := contacts()
	uiMu.Lock()
	grpEditID, grpEditRows = id, rows
	grpEditSel = map[string]bool{}
	grpEditName = nil
	if g := groupByKey(groupPrefix + id); id != "" && g != nil {
		grpEditName = []rune(g.Name)
		for _, m := range g.Members {
			grpEditSel[m] = true
		}
	}
	cursor[pgGroup] = 0
	stack = append(stack, pgGroup)
	uiMu.Unlock()
	uiDirty()
}

// keyGroupEdit: row 0 is the name (type to edit), then one row per contact (Enter adds/removes), then Save.
func keyGroupEdit(vk int, ch rune) {
	uiMu.Lock()
	n := len(grpEditRows) + 2
	c := cursor[pgGroup]
	switch {
	case vk == vkEscape || (vk == vkBack && (c != 0 || len(grpEditName) == 0)):
		stack = stack[:len(stack)-1]
	case vk == vkUp && c > 0:
		cursor[pgGroup]--
	case vk == vkDown && c < n-1:
		cursor[pgGroup]++
	case vk == vkBack && c == 0:
		grpEditName = grpEditName[:len(grpEditName)-1]
	case vk == vkReturn && c > 0 && c <= len(grpEditRows):
		k := grpEditRows[c-1].Key
		grpEditSel[k] = !grpEditSel[k]
	case vk == vkReturn && (c == n-1 || c == 0):
		var members []string
		for _, r := range grpEditRows {
			if grpEditSel[r.Key] {
				members = append(members, r.Key)
			}
		}
		id, name := grpEditID, string(grpEditName)
		uiMu.Unlock()
		if id == "" {
			g, err := createGroup(name, members)
			if err != nil {
				setStatus(err.Error(), 4*time.Second)
				return
			}
			uiMu.Lock()
			stack = []page{pgPhone}
			uiMu.Unlock()
			openThread(groupPrefix + g.ID)
		} else {
			if len(members) >= 1 {
				setGroupMembers(id, members)
			}
			renameGroup(id, name)
			uiMu.Lock()
			stack = stack[:len(stack)-1]
			uiMu.Unlock()
		}
		uiDirty()
		return
	case c == 0 && ch >= 0x20 && len(grpEditName) < 40:
		grpEditName = append(grpEditName, ch)
	}
	uiMu.Unlock()
	uiDirty()
}

// drawGroupEdit: the group settings page (inside the phone screen).
func drawGroupEdit(f *frame, sx, top, sw, bottom float64) {
	title := "New group"
	if grpEditID != "" {
		title = "Group settings"
	}
	f.textB(sx+0.012, top, 0.024, 0xFFFFFFFF, 0, title)
	y := top + 0.042
	c := cursor[pgGroup]
	const rh = 0.034
	name := string(grpEditName)
	if name == "" {
		name = "(type a name)"
	}
	if c == 0 {
		f.rect(sx, y-0.004, sw, rh, colSel)
	}
	f.text(sx+0.012, y, 0.016, colAccent, 0, "Name: ")
	f.text(sx+0.012+textW("Name: ", 0.016), y, 0.016, 0xFFFFFFFF, 0, truncate(name, 24))
	y += rh
	maxRows := int((bottom - 0.08 - y) / rh)
	first := 0
	if c-1 >= maxRows {
		first = c - maxRows
	}
	for i := first; i < len(grpEditRows) && i < first+maxRows; i++ {
		r := grpEditRows[i]
		ry := y + float64(i-first)*rh
		if c == i+1 {
			f.rect(sx, ry-0.004, sw, rh, colSel)
		}
		box := "[  ]"
		if grpEditSel[r.Key] {
			box = "[x]"
		}
		f.text(sx+0.012, ry, 0.016, colAccent, 0, box)
		f.text(sx+0.040, ry, 0.016, 0xE8ECF2FF, 0, truncate(r.Name, 22))
	}
	sy := bottom - 0.075
	if c == len(grpEditRows)+1 {
		f.rect(sx, sy-0.004, sw, rh, colSel)
	}
	f.textB(sx+sw/2, sy, 0.017, colGood, 1, map[bool]string{true: "Create group", false: "Save"}[grpEditID == ""])
	f.text(sx+sw/2, bottom-0.030, 0.012, colDim, 1, "Enter: add/remove - type the name - Backspace: back")
}

// drawMentions: the @ picker above the text box.
func drawMentions(f *frame, sx, iy, sw float64) {
	g := groupByKey(phoneKey)
	if g == nil || !mentionOn {
		return
	}
	const rh = 0.028
	h := float64(len(g.Members))*rh + 0.012
	y := iy - h - 0.006
	f.rect(sx+0.010, y, sw-0.020, h, 0x20242EFF)
	for i, k := range g.Members {
		ry := y + 0.006 + float64(i)*rh
		if i == mentionIdx {
			f.rect(sx+0.010, ry-0.002, sw-0.020, rh, colSel)
		}
		f.text(sx+0.020, ry+0.003, 0.016, 0xFFFFFFFF, 0, "@"+truncate(hrtName(k), 22))
	}
}

// ---- add a contact by number (1.23): digits only; it resolves to the NPC with that number, else "Save failed".

var (
	addNum         []rune
	addNumMsg      string
	addNumMsgUntil time.Time
)

func keyAddNum(vk int, ch rune) {
	uiMu.Lock()
	switch {
	case vk == vkEscape || (vk == vkBack && len(addNum) == 0):
		stack = stack[:len(stack)-1]
	case vk == vkBack:
		addNum = addNum[:len(addNum)-1]
	case vk == vkReturn:
		digits := string(addNum)
		uiMu.Unlock()
		msg := "Save failed"
		if n, ok := npcByPhone(digits); ok && len(digits) >= 7 {
			id := firstNonEmpty(n.ID, n.Key)
			setContact(id)
			go persistNPC(id, playerName()+" saved their number")
			msg = "Saved: " + n.Name + " " + n.Phone
		}
		uiMu.Lock()
		addNumMsg, addNumMsgUntil = msg, time.Now().Add(4*time.Second)
		if msg != "Save failed" {
			addNum = nil
		}
	case ch >= '0' && ch <= '9' && len(addNum) < 11:
		addNum = append(addNum, ch)
	}
	uiMu.Unlock()
	uiDirty()
}

func drawAddNum(f *frame, sx, top, sw, bottom float64, now time.Time) {
	f.textB(sx+0.012, top, 0.024, 0xFFFFFFFF, 0, "Add contact")
	d := string(addNum)
	shown := d
	if len(d) == 10 {
		shown = formatPhone(d)
	}
	caret := "|"
	if now.UnixMilli()/500%2 == 0 {
		caret = " "
	}
	y := top + 0.060
	f.rect(sx+0.006, y, sw-0.012, 0.044, 0x262A34FF)
	if d == "" {
		f.text(sx+0.016, y+0.012, 0.018, 0x7D8696FF, 0, "Phone number"+caret)
	} else {
		f.text(sx+0.016, y+0.012, 0.020, 0xFFFFFFFF, 0, shown+caret)
	}
	if addNumMsg != "" && now.Before(addNumMsgUntil) {
		col := uint32(colGood)
		if addNumMsg == "Save failed" {
			col = colWarn
		}
		f.textB(sx+sw/2, y+0.070, 0.019, col, 1, truncate(addNumMsg, 30))
	}
	f.text(sx+sw/2, bottom-0.030, 0.013, colDim, 1, "Numbers only - Enter: save - Backspace: back")
}
