package main

import (
	"fmt"
	"strings"
	"time"
)

// drawPhone: the ViceNet phone, bottom right (called from render() with uiMu held).
func drawPhone(f *frame, now time.Time) {
	const x0, y0, w, h = 0.772, 0.355, 0.200, 0.610
	f.rect(x0, y0, w, h, 0x08090CF6)                       // body
	sx, sy, sw, sh := x0+0.006, y0+0.012, w-0.012, h-0.024 // screen
	f.rect(sx, sy, sw, sh, 0x14161CFF)
	// status bar
	f.text(sx+0.010, sy+0.008, 0.016, 0xE8ECF2FF, 0, gameClock())
	f.text(sx+sw-0.010, sy+0.008, 0.014, 0x9AA4B2FF, 2, "ViceNet "+version)
	top := sy + 0.040
	bottom := sy + sh
	switch cur() {
	case pgPhone:
		title := "Messages"
		if phoneArchived {
			title = "Archived"
		}
		f.textB(sx+0.012, top, 0.028, 0xFFFFFFFF, 0, title)
		y := top + 0.050
		if len(phoneRows) == 0 {
			for i, l := range []string{"No contacts yet.", "Ask someone you get on", "with for their number.", "They show up here."} {
				f.text(sx+0.012, y+float64(i)*0.026, 0.017, colDim, 0, l)
			}
		}
		const rowH = 0.064
		first := 0
		maxRows := int((bottom - 0.04 - y) / rowH)
		if c := cursor[pgPhone]; c >= maxRows {
			first = c - maxRows + 1
		}
		for i := first; i < len(phoneRows) && i < first+maxRows; i++ {
			c := phoneRows[i]
			ry := y + float64(i-first)*rowH
			if i == cursor[pgPhone] {
				f.rect(sx, ry-0.004, sw, rowH, colSel)
			}
			f.image(sx+0.008, ry+0.004, 0.026, 0, 0xFF, avatarFor(c.Key))
			tx := sx + 0.042
			f.text(tx, ry+0.004, 0.019, 0xFFFFFFFF, 0, truncate(c.Name, 22))
			if c.Role != "" { // (2.1.61) their job for you, bold; a green M for a manager
				rx := sx + sw - 0.010
				if c.Unread > 0 {
					rx -= 0.026
				}
				if c.Manager {
					f.textB(rx, ry+0.006, 0.016, colGood, 2, "M")
					rx -= 0.012
				}
				f.textB(rx, ry+0.006, 0.015, 0xE8ECF2FF, 2, truncate(c.Role, 16))
			}
			sub := c.Last
			col := uint32(0x9AA4B2FF)
			if c.Typing {
				sub, col = "typing...", colGood
			} else if sub == "" {
				sub = c.Label + " - " + c.Level
			}
			if c.Unread > 0 {
				col = 0xE8ECF2FF
				f.rect(sx+sw-0.024, ry+0.006, 0.016, 0.026, colAccent)
				f.text(sx+sw-0.016, ry+0.009, 0.016, 0xFFFFFFFF, 1, fmt.Sprint(c.Unread))
			}
			f.text(tx, ry+0.032, 0.015, col, 0, truncate(phoneText(sub), 27))
			f.rect(tx, ry+rowH-0.006, sw-0.05, 0.001, 0x2A2F3AFF)
		}
		f.text(sx+sw/2, bottom-0.030, 0.014, colDim, 1, "Enter: open  -  Del: remove  -  Backspace: close")
	case pgGroup:
		drawGroupEdit(f, sx, top, sw, bottom)
	case pgAddNum:
		drawAddNum(f, sx, top, sw, bottom, now)
	case pgThread:
		f.rect(sx, top-0.006, sw, 0.056, 0x1B1E26FF)
		grp := groupByKey(phoneKey)
		if grp != nil {
			f.image(sx+0.008, top, 0.024, 0, 0xFF, uiIcon("people"))
			f.text(sx+0.040, top+0.002, 0.020, 0xFFFFFFFF, 0, truncate(grp.Name, 21))
			f.text(sx+0.040, top+0.027, 0.014, colDim, 0, truncate("You, "+strings.Join(memberNames(grp.Members), ", "), 30))
		} else {
			n, _ := personaByKey(phoneKey)
			f.image(sx+0.008, top, 0.024, 0, 0xFF, avatarFor(phoneKey))
			f.text(sx+0.040, top+0.002, 0.020, 0xFFFFFFFF, 0, truncate(n.Name, 21))
			lvl := relationLevel(getRelation(phoneKey, "player"))
			sub := phoneOf(phoneKey) + " - " + lvl
			if n.Deceased {
				sub = "Died " + n.DiedAt.Format("Jan 2") + " - archived"
			}
			f.text(sx+0.040, top+0.027, 0.014, colDim, 0, truncate(sub, 30))
			if role, mgr := staffTag(phoneKey); role != "" && !n.Deceased {
				rx := sx + sw - 0.010
				if mgr {
					f.textB(rx, top+0.027, 0.015, colGood, 2, "M")
					rx -= 0.012
				}
				f.textB(rx, top+0.027, 0.014, 0xE8ECF2FF, 2, truncate(role, 16))
			}
		}
		// input bar
		iy := bottom - 0.078
		f.rect(sx+0.006, iy, sw-0.012, 0.040, 0x262A34FF)
		vis := []rune(phoneShown())
		if len(vis) > 26 {
			vis = vis[len(vis)-26:]
		}
		caret := "|"
		if now.UnixMilli()/500%2 == 0 {
			caret = " "
		}
		if len(vis) == 0 {
			f.text(sx+0.014, iy+0.011, 0.016, 0x7D8696FF, 0, "Text message"+caret)
		} else {
			f.text(sx+0.014, iy+0.011, 0.016, 0xFFFFFFFF, 0, string(vis)+caret)
		}
		help := "Enter: send  -  Up/Down: scroll  -  Backspace: back"
		if _, _, live := liveOfferIn(phoneKey); live && len(phoneTyped) == 0 {
			help = "Left/Right: pick Accept / Deny / Deny (Silent) - Enter" // (2.2.5)
		}
		if grp != nil {
			help = "@: mention - Tab: name & members - /name X"
		}
		f.text(sx+sw/2, bottom-0.030, 0.013, colDim, 1, help)
		// messages, newest at the bottom
		msgs := stamped(forPlayer(thread(phoneKey))) // (2.2.23) in-person notes: the newest, short; (2.0.10) with "2 hours ago" / "Saturday, 9:41 PM" stamps
		phoneMu.Lock()
		typing := phoneTyping[phoneKey]
		phoneMu.Unlock()
		y := iy - 0.012
		if typing {
			y -= 0.034
			f.rect(sx+0.010, y, 0.040, 0.030, 0x2C2F37FF)
			f.text(sx+0.030, y+0.004, 0.018, 0xC8CED8FF, 1, "...")
		}
		end := len(msgs) - phoneScroll
		if end < 0 {
			end = 0
		}
		const lineH, sz = 0.023, 0.016
		for i := end - 1; i >= 0; i-- {
			m := msgs[i]
			txt := phoneText(m.Text)
			if grp != nil && m.From == "npc" {
				txt = strings.Fields(hrtName(m.Who) + " x")[0] + ": " + txt // who wrote it, in a group
			}
			lines := rpLines(wrap(txt, 24))
			bh := float64(len(lines))*lineH + 0.014
			var actLines []string // (2.0.32) the whole action line, wrapped (it was cut at 30 letters)
			if m.Action != "" {
				actLines = wrap(strings.ReplaceAll(m.Action, "MeetPlayer: ", "Meeting at "), 30)
				bh += float64(len(actLines)) * lineH
			}
			// (2.2.5) a text that offers a quest: the job under it, and the three buttons while it waits on you
			var qLines []string
			qLive := false
			if m.Quest != "" {
				qLines, qLive = questCardLines(m.Quest)
				bh += float64(len(qLines)) * lineH
				if qLive {
					bh += 0.032
				}
			}
			stampH := 0.0
			if m.From != "event" && m.Stamp != "" && (i == 0 || msgs[i-1].From != m.From || msgs[i-1].Stamp != m.Stamp) {
				stampH = 0.018 // (2.0.10) the time, above the bubble (once per run of same-time messages)
			}
			if y-bh-stampH < top+0.060 {
				break
			}
			y -= bh + 0.010
			bw := 0.0
			for _, l := range lines {
				if tw := textW(l, sz); tw > bw {
					bw = tw
				}
			}
			bw += 0.018
			for _, ql := range qLines {
				if tw := textW(ql, 0.013) + 0.018; tw > bw {
					bw = tw
				}
			}
			if qLive {
				bw = sw - 0.020 // the buttons need the whole width
			}
			drawQuest := func(by float64) {
				if len(qLines) == 0 {
					return
				}
				qy := by + 0.007 + float64(len(lines)+len(actLines))*lineH
				for k, ql := range qLines {
					col := uint32(0xF5C26BFF)
					if k > 0 {
						col = 0xC8CED8FF
					}
					f.text(bx0(m, sx, sw, bw)+0.009, qy+float64(k)*lineH, 0.013, col, 0, ql)
				}
				if qLive {
					drawQuestButtons(f, sx+0.010, qy+float64(len(qLines))*lineH+0.002, sw-0.020)
				}
			}
			bx, bg, fg := sx+0.010, uint32(0x2C2F37FF), uint32(0xE8ECF2FF)
			if m.From == "event" {
				// (1.22) an in-person note: grey, centred, no bubble
				for k, l := range lines {
					f.text(sx+sw/2, y+0.007+float64(k)*lineH, sz*0.9, colDim, 1, l)
				}
				continue
			}
			if m.From == "player" {
				bx, bg, fg = sx+sw-0.010-bw, 0x2B7BF0FF, 0xFFFFFFFF
			}
			if stampH > 0 {
				al, tx := 0, sx+0.012
				if m.From == "player" {
					al, tx = 2, sx+sw-0.012
				}
				f.text(tx, y-0.016, 0.011, colDim, al, m.Stamp)
				y -= stampH
				f.rect(bx, y+stampH, bw, bh, bg)
				for k, l := range lines {
					f.text(bx+0.009, y+stampH+0.007+float64(k)*lineH, sz, fg, 0, l)
				}
				for k, al := range actLines {
					f.text(bx+0.009, y+stampH+0.007+float64(len(lines)+k)*lineH, 0.013, 0x8CF0A8FF, 0, al)
				}
				drawQuest(y + stampH)
				continue
			}
			f.rect(bx, y, bw, bh, bg)
			for k, l := range lines {
				f.text(bx+0.009, y+0.007+float64(k)*lineH, sz, fg, 0, l)
			}
			for k, al := range actLines {
				f.text(bx+0.009, y+0.007+float64(len(lines)+k)*lineH, 0.013, 0x8CF0A8FF, 0, al)
			}
			drawQuest(y)
		}
		if phoneScroll > 0 {
			f.text(sx+sw/2, top+0.058, 0.013, colDim, 1, fmt.Sprintf("(%d newer below)", phoneScroll))
		}
		drawMentions(f, sx, iy, sw) // (1.27) last: the @ list is drawn over the messages, not behind them
	}
}

// phoneText (1.26): phone messages keep their emoji (the overlay draws them with Segoe UI Emoji); only spacing is
// tidied.
func phoneText(s string) string { return strings.Join(strings.Fields(s), " ") }

// bx0 (2.2.5): where a message's bubble starts (player's on the right).
func bx0(m PhoneMsg, sx, sw, bw float64) float64 {
	if m.From == "player" {
		return sx + sw - 0.010 - bw
	}
	return sx + 0.010
}
