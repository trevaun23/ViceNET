package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// In-person encounters on the phone thread (1.22). A visit, a meeting, a ride or bumping into a contact used to
// leave no trace in the text conversation: the next text was written from the last message only ("so are we
// still on?") as if nothing had happened. Now, for everyone you text with:
//   - when you meet in person, a note goes into the thread ("Met up in person at Ocean Beach, 9:12 PM");
//   - while you're together and after, the texting prompt sees everything said in person since the last text;
//   - when you part, what happened is summed up in one or two lines and added to the thread (and memories).
// The phone shows these notes as grey lines between the bubbles.

type encounter struct {
	start    time.Time
	lastNear time.Time
	place    string
	how      string // "meeting", "visit", "ride" or ""
	noted    bool
}

var (
	encMu sync.Mutex
	encs  = map[string]*encounter{} // NPC key -> an in-person encounter going on now
)

// phoneNote: a note in the thread about something that happened outside the texts.
func phoneNote(key, text string) {
	text = strings.TrimSpace(text)
	if key == "" || text == "" {
		return
	}
	appendMsg(key, PhoneMsg{From: "event", Text: text, Time: time.Now(), GameTime: gameClock(), Read: true, Source: "in-person"})
}

// encounterHow: what brought them together (set by the meeting, visit and ride code).
func encounterHow(key, how string) {
	encMu.Lock()
	if e := encs[key]; e != nil {
		e.how = how
	} else {
		encs[key] = &encounter{how: how}
	}
	encMu.Unlock()
}

// runEncounters: every 3 s, who of your contacts is with you in person.
func runEncounters() {
	for {
		time.Sleep(3 * time.Second)
		if !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		for _, c := range contacts() {
			n, ok := personaByKey(c.Key)
			if !ok {
				continue
			}
			near := false
			if n.ID != "" {
				if p, ok := s.ped(n.ID); ok && !p.Dead && (s.distToPlayer(p) < 12 || p.Inpv) {
					near = true
				}
			}
			encMu.Lock()
			e := encs[c.Key]
			switch {
			case near && (e == nil || e.start.IsZero()):
				if e == nil {
					e = &encounter{}
					encs[c.Key] = e
				}
				e.start, e.lastNear = time.Now(), time.Now()
				e.place = locationAt(s.Player.X, s.Player.Y, s.Player.Interior, s.Player.Street, s.Player.Cross).Text()
				how := e.how
				encMu.Unlock()
				what := "Ran into each other in person"
				switch how {
				case "meeting":
					what = "Met up in person as agreed"
				case "visit":
					what = n.Name + " came over to see " + playerName() + " in person"
				case "ride":
					what = n.Name + " picked " + playerName() + " up"
				}
				phoneNote(c.Key, fmt.Sprintf("%s, %s (%s).", what, e.place, gameClock()))
				continue
			case near:
				e.lastNear = time.Now()
			case e != nil && !e.start.IsZero() && time.Since(e.lastNear) > 45*time.Second:
				ended := *e
				delete(encs, c.Key)
				encMu.Unlock()
				go endEncounter(n, ended)
				continue
			}
			encMu.Unlock()
		}
	}
}

// inPersonSince: what was said between this contact and the player in person since t (oldest first).
func inPersonSince(n NPC, t time.Time, max int) []string {
	var out []string
	for _, d := range lastDLines(400) {
		if d.Time.Before(t) || d.Vanilla {
			continue
		}
		withPlayer := (d.SpeakerID == n.ID && d.TargetID == "player") || (d.SpeakerID == "player" && d.TargetID == n.ID)
		if !withPlayer || n.ID == "" {
			continue
		}
		who := n.Name
		if d.SpeakerID == "player" {
			who = playerName()
		}
		out = append(out, who+": "+d.Text)
	}
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

// lastTextTime: when the last text (either way) was sent.
func lastTextTime(key string) time.Time {
	th := thread(key)
	for i := len(th) - 1; i >= 0; i-- {
		if th[i].From == "player" || th[i].From == "npc" {
			return th[i].Time
		}
	}
	return time.Time{}
}

// endEncounter: they parted: one or two lines on what happened, into the thread and their memories.
func endEncounter(n NPC, e encounter) {
	lines := inPersonSince(n, e.start, 40)
	mins := int(e.lastNear.Sub(e.start).Minutes() + 0.5)
	summary := ""
	if len(lines) > 0 && roleUsable("meta") {
		prompt := fmt.Sprintf("Sum up in one or two short plain sentences (third person, past tense, max 45 words) what happened when %s and %s were together in person%s. Facts only: what they talked about, agreed, did or fell out over.\n\n%s",
			n.Name, playerName(), map[bool]string{true: " at " + e.place, false: ""}[e.place != ""], strings.Join(lines, "\n"))
		if out, err := chatMin("meta", []Msg{{Role: "user", Content: prompt}}, n.Name+" (in person)", 500); err == nil {
			summary = strings.TrimSpace(strings.Trim(cleanSpeech(out), "\""))
		}
	}
	if summary == "" {
		if len(lines) > 0 {
			summary = fmt.Sprintf("Spent about %d min together in person; last said: %s", max(1, mins), truncate(lines[len(lines)-1], 120))
		} else {
			summary = fmt.Sprintf("Spent about %d min together in person.", max(1, mins))
		}
	}
	phoneNote(n.Key, "In person: "+summary)
	addMemory(n.Key, "With "+playerName()+" in person: "+summary)
}

// textsNote (2.0.78): what the two of you just texted about, for the conversation in person. Marisol texted
// asking you to her office about a valuation, you went, and in person she said nothing about it: what's said
// in person never saw the texts. Now someone you're with (30 m) who texted with you in the last 3 hours gets
// those texts (the last 8), with what the meeting was for first when you're meeting because of them.
func textsNote(n NPC) []string {
	if n.Key == "" {
		return nil
	}
	if _, d, ok := nearPlayer(n); !ok || d > 30 {
		return nil
	}
	th := thread(n.Key)
	var recent []PhoneMsg
	for i := len(th) - 1; i >= 0 && len(recent) < 8; i-- {
		m := th[i]
		if time.Since(m.Time) > 3*time.Hour {
			break
		}
		recent = append(recent, m)
	}
	if len(recent) == 0 {
		return nil
	}
	pn := playerName()
	var meet *Meeting
	phoneMu.Lock()
	for _, m := range phoneData.Meetings {
		if m.Key == n.Key && time.Since(m.Created) < 6*time.Hour && m.State != "cancelled" && m.State != "expired" {
			c := *m
			meet = &c
		}
	}
	phoneMu.Unlock()
	head := "Your texts with " + pn + " just now (what you say in person follows on from them):"
	if meet != nil {
		where := firstNonEmpty(meet.Place, "where you said")
		head = "You're with " + pn + " now because of your texts: you arranged to meet at " + where
		if meet.Plan != "" {
			head += " (" + meet.Plan + ")"
		}
		head += ". Pick up what the texts were about (why you asked them over, what you wanted to talk about or do): it's the reason you're both here. The texts:"
	}
	out := []string{head}
	for i := len(recent) - 1; i >= 0; i-- {
		m := recent[i]
		who := n.Name
		switch m.From {
		case "player":
			who = pn
		case "event":
			out = append(out, "  ("+truncate(m.Text, 160)+")")
			continue
		}
		t := truncate(strings.TrimSpace(m.Text), 220)
		if m.Action != "" {
			t += " [" + m.Action + "]"
		}
		out = append(out, "  "+who+" ("+agoText(time.Since(m.Time))+"): "+t)
	}
	return []string{strings.Join(out, "\n")}
}
