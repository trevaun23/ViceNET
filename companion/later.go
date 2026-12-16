package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Plans for later (1.22). When a contact agrees by text to meet, come over or pick the player up at a LATER
// time ("at 9", "in two hours", "tomorrow at noon"), it happens then, in game time, not right away. Half an
// hour (game time) before, a reminder comes up in the game's own HUD (a choice: OK / Call it off). The plan
// is on the phone thread and in both of their memories; when the time comes the normal meeting, visit or
// ride starts.

var (
	gclkMu   sync.Mutex
	gclkMin  int64 // game minutes counted while ViceNet runs (when the game gives no date)
	gclkPrev = -1
)

// gameNowT: the game's date and time ("ok" false before the game is connected).
func gameNowT() (time.Time, bool) {
	s := currentWorld()
	if s == nil {
		return time.Time{}, false
	}
	mod := s.Clock.H*60 + s.Clock.M
	gclkMu.Lock()
	if gclkPrev >= 0 {
		d := (mod - gclkPrev + 1440) % 1440
		if d <= 720 { // forward (a sleep or a skip counts too); a big jump back is a loaded save: not counted
			gclkMin += int64(d)
		}
	}
	gclkPrev = mod
	counted := gclkMin
	gclkMu.Unlock()
	if s.Clock.Yr > 1900 && s.Clock.Day > 0 {
		return time.Date(s.Clock.Yr, time.Month(month0(s.Clock.Mon)+1), s.Clock.Day, s.Clock.H, s.Clock.M, 0, 0, time.UTC), true
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(counted) * time.Minute)
	return time.Date(base.Year(), base.Month(), base.Day(), s.Clock.H, s.Clock.M, 0, 0, time.UTC), true
}

var (
	whenInRe    = regexp.MustCompile(`(?i)\bin\s+(an?|one|half an|a couple(?: of)?|a few|\d+(?:\.\d+)?|two|three|four|five|six|ten|fifteen|twenty|thirty|forty[- ]five)\s*(min(?:ute)?s?|hours?|hrs?|h)\b`)
	whenClockRe = regexp.MustCompile(`(?i)\b(?:at|around|by|@)?\s*(\d{1,2})(?::(\d{2}))?\s*(a\.?m\.?|p\.?m\.?)?(?:\s|$|[,.!?])`)
	whenNowRe   = regexp.MustCompile(`(?i)\b(now|right now|asap|right away|on my way|omw|be there in a sec|coming now|leaving now)\b`)
)

var numWords = map[string]float64{"a": 1, "an": 1, "one": 1, "half an": 0.5, "a couple": 2, "a couple of": 2, "a few": 3, "two": 2, "three": 3,
	"four": 4, "five": 5, "six": 6, "ten": 10, "fifteen": 15, "twenty": 20, "thirty": 30, "forty-five": 45, "forty five": 45}

// parseWhen: a later time in s, relative to now (game time). ok is false for "now" or no time at all.
func parseWhen(s string, now time.Time) (time.Time, bool) {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "" || whenNowRe.MatchString(l) && !strings.Contains(l, " at ") && !whenInRe.MatchString(l) {
		return time.Time{}, false
	}
	day := now
	tomorrow := strings.Contains(l, "tomorrow") || strings.Contains(l, "tmrw") || strings.Contains(l, "tmr")
	if tomorrow {
		day = now.AddDate(0, 0, 1)
	}
	weekdayNamed := false
	if !tomorrow {
		if wd, ok := findWeekday(l); ok {
			weekdayNamed = true
			delta := (int(wd) - int(now.Weekday()) + 7) % 7
			if strings.Contains(l, "next "+weekdayNames[wd]) && delta == 0 {
				delta = 7
			}
			day = now.AddDate(0, 0, delta)
		}
	}
	if m := whenInRe.FindStringSubmatch(l); m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			n = numWords[strings.TrimSpace(m[1])]
		}
		if n <= 0 {
			n = 1
		}
		unit := time.Minute
		if strings.HasPrefix(m[2], "h") {
			unit = time.Hour
		}
		t := now.Add(time.Duration(n * float64(unit)))
		return t, t.Sub(now) >= 10*time.Minute
	}
	at := func(h, mi int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, time.UTC)
	}
	switch {
	case strings.Contains(l, "noon") || strings.Contains(l, "lunch"):
		return nextAfterW(at(12, 0), now, tomorrow || weekdayNamed, weekdayNamed)
	case strings.Contains(l, "midnight"):
		return nextAfterW(at(0, 0).AddDate(0, 0, 1), now, false, weekdayNamed)
	}
	if m := whenClockRe.FindStringSubmatch(l + " "); m != nil {
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		ap := strings.ReplaceAll(m[3], ".", "")
		if h <= 23 && mi <= 59 && (ap != "" || m[2] != "" || strings.Contains(l, "at "+m[1]) || strings.Contains(l, "around "+m[1]) || strings.Contains(l, "by "+m[1])) {
			switch {
			case ap == "pm" && h < 12:
				h += 12
			case ap == "am" && h == 12:
				h = 0
			}
			t := at(h, mi)
			if ap == "" && h >= 1 && h <= 11 {
				// "at 9": the next 9 o'clock that's coming (evening words pick the pm one)
				pm := at(h+12, mi)
				evening := strings.Contains(l, "tonight") || strings.Contains(l, "evening") || strings.Contains(l, "night") || strings.Contains(l, "afternoon")
				if evening || (!t.After(now) && !tomorrow) {
					t = pm
				}
			}
			return nextAfterW(t, now, tomorrow || weekdayNamed, weekdayNamed)
		}
	}
	switch {
	case strings.Contains(l, "tonight") || strings.Contains(l, "this evening"):
		return nextAfterW(at(21, 0), now, weekdayNamed, weekdayNamed)
	case strings.Contains(l, "this afternoon"):
		return nextAfterW(at(15, 0), now, weekdayNamed, weekdayNamed)
	case strings.Contains(l, "morning"):
		if !tomorrow && !weekdayNamed && now.Hour() >= 9 {
			day = now.AddDate(0, 0, 1)
		}
		return nextAfterW(at(9, 0), now, true, weekdayNamed)
	case tomorrow:
		return at(12, 0), true
	case weekdayNamed:
		return at(12, 0), true
	case strings.Contains(l, "later"):
		return now.Add(2 * time.Hour), true
	}
	return time.Time{}, false
}

// nextAfterW: like nextAfter but when weekly is set and t has already passed, rolls forward
// 7 days (the next week's occurrence of that weekday) instead of failing or rolling by 1 day.
func nextAfterW(t, now time.Time, fixedDay, weekly bool) (time.Time, bool) {
	if !t.After(now) {
		if weekly {
			t = t.AddDate(0, 0, 7)
		} else if fixedDay {
			return time.Time{}, false
		} else {
			t = t.AddDate(0, 0, 1)
		}
	}
	return t, t.Sub(now) >= 10*time.Minute
}

func clock12(t time.Time) string { return t.Format("3:04 PM") }

// (2.0.6) soundsLikeDecline: the line is turning the plan down, not agreeing to it — "nah, can't make it",
// "not today", "I'll pass", etc. Used to stop a meet/visit/ride/group-meet action from firing on a "no".
var declineRe = regexp.MustCompile(`(?i)\b(can'?t|cannot|can not|won'?t|wont|no can do|not (?:today|tonight|right now|gonna|able to|interested|in the mood)|i'?m busy|too busy|maybe (?:later|another time|some other time|next time)|not sure i can|rain ?check|not happening|nah+\b|not this time|i'?ll pass|ill pass|don'?t think i can|dont think i can|another time|some other day|not feeling it|hard pass|i don'?t want to|i dont want to)\b`)

func soundsLikeDecline(s string) bool {
	return declineRe.MatchString(strings.ToLower(s))
}

var weekdayNames = map[time.Weekday]string{
	time.Sunday: "sunday", time.Monday: "monday", time.Tuesday: "tuesday", time.Wednesday: "wednesday",
	time.Thursday: "thursday", time.Friday: "friday", time.Saturday: "saturday",
}

// findWeekday: a weekday name ("saturday", "sat", "next friday") mentioned in l.
func findWeekday(l string) (time.Weekday, bool) {
	abbrev := map[string]time.Weekday{"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "tues": time.Tuesday,
		"wed": time.Wednesday, "thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday, "fri": time.Friday, "sat": time.Saturday}
	for wd, name := range weekdayNames {
		if strings.Contains(l, name) {
			return wd, true
		}
	}
	for abbr, wd := range abbrev {
		if regexp.MustCompile(`\b` + abbr + `\b`).MatchString(l) {
			return wd, true
		}
	}
	return 0, false
}

// whenText: "at 9:00 PM" (and "tomorrow"/the weekday name when it's another day).
func whenText(t time.Time) string {
	now, ok := gameNowT()
	if ok && !now.IsZero() && t.YearDay() != now.YearDay() {
		if t.Sub(now) < 7*24*time.Hour {
			if t.YearDay() == now.AddDate(0, 0, 1).YearDay() {
				return "tomorrow at " + clock12(t)
			}
			return strings.Title(weekdayNames[t.Weekday()]) + " at " + clock12(t)
		}
		return "tomorrow at " + clock12(t)
	}
	return "at " + clock12(t)
}

// planLater: a meeting, visit or ride for later. kind: meet | visit | ride.
func planLater(n NPC, kind, place, dest string, at time.Time) (*Meeting, error) {
	phoneMu.Lock()
	for _, m := range phoneData.Meetings {
		if m.Key == n.Key && m.State == "scheduled" {
			m.State = "cancelled" // one plan per person: the new one replaces it
		}
	}
	m := &Meeting{ID: phoneData.NextID, Key: n.Key, VNID: n.VNID, Name: n.Name, Place: place, Created: time.Now(), State: "scheduled", Kind: kind, At: at, Dest: dest}
	phoneData.NextID++
	phoneData.Meetings = append(phoneData.Meetings, m)
	savePhoneLocked()
	phoneMu.Unlock()
	// (1.30) what the plan is for (the conversation), and for a ride where to: worked out now, so it isn't
	// forgotten by the time they show up
	go notePlan(n, m)
	what := map[string]string{"meet": "meeting " + playerName() + " at " + place, "visit": "coming over to " + playerName(), "ride": "picking " + playerName() + " up"}[kind]
	addMemory(n.Key, fmt.Sprintf("You planned: %s %s", what, whenText(at)))
	phoneNote(n.Key, fmt.Sprintf("Planned: %s %s.", strings.Replace(what, playerName(), "you", 1), whenText(at)))
	title := map[string]string{"meet": "Meeting " + place, "visit": "Coming over", "ride": "Picking you up"}[kind]
	uiCard(n.Key, n.Name, title+" "+whenText(at)+".")
	emitEvent("meeting_planned", map[string]any{"vn_id": n.VNID, "place": place, "at": clock12(at), "kind": kind}, n.Key, "player",
		EmitOpts{Text: n.Name + " plans " + what + " " + whenText(at), Importance: 3})
	return m, nil
}

// stepPlanned: reminders 30 game minutes before, then the plan starts at its time.
func stepPlanned(m *Meeting) {
	now, ok := gameNowT()
	if !ok {
		return
	}
	n, ok := personaByKey(m.Key)
	if !ok {
		setMeeting(m, "cancelled", "no such NPC")
		return
	}
	switch {
	case m.Kind != "visit" && (time.Since(m.Created) > 8*time.Hour || now.Sub(m.At) > 3*time.Hour): // (2.0.30) a planned visit still comes, late
		setMeeting(m, "expired", "the time came and went")
		phoneNote(m.Key, fmt.Sprintf("The plan for %s didn't happen.", clock12(m.At)))
		return
	case now.Before(m.At.Add(-26 * time.Hour)):
		return // a save from before the plan was loaded: wait
	}
	if !m.Reminded && !now.Before(m.At.Add(-30*time.Minute)) {
		phoneMu.Lock()
		m.Reminded = true
		savePhoneLocked()
		phoneMu.Unlock()
		what := map[string]string{"meet": "You're meeting " + n.Name + " at " + m.Place, "visit": n.Name + " is coming over", "ride": n.Name + " is picking you up"}[m.Kind]
		// (2.1.9) a small card notice only (the choice box took up a third of the screen); call it off by text
		uiNote("pin", "Reminder", fmt.Sprintf("%s at %s.", what, clock12(m.At)))
	}
	if now.Before(m.At) {
		return
	}
	// it's time
	switch m.Kind {
	case "visit":
		setMeeting(m, "met", "started the visit")
		if _, err := startVisitB(n, "player", false, "the plan for "+clock12(m.At)+": "+firstNonEmpty(m.Plan, "coming over"), m.Bring); err != nil {
			setMeeting(m, "expired", err.Error())
		}
	case "ride":
		setMeeting(m, "met", "started the ride")
		if m.Dest == "" {
			notePlan(n, m)
		}
		var dest *Place
		if m.Dest != "" {
			if pl, ok := resolvePlace(m.Dest, n.ID); ok {
				dest = &pl
			}
		}
		if _, err := startRide(n, "player", dest, "the plan for "+clock12(m.At)+": "+firstNonEmpty(m.Plan, "a ride"), m.Bring); err != nil {
			setMeeting(m, "expired", err.Error())
		}
	default:
		setMeeting(m, "cancelled", "now under way")
		if _, err := scheduleMeeting(n, m.Place); err != nil {
			publish("system", n.Name, "Planned meeting: "+err.Error(), nil)
		}
	}
}

// notePlan (1.30): from the conversation, what the plan is about (one line) and, for a ride, where to. Kept on
// the plan and in their memory.
func notePlan(n NPC, m *Meeting) {
	th := phoneThreadText(n.Key, 10)
	if strings.TrimSpace(th) == "" || !roleUsable("meta") {
		return
	}
	prompt := "A text conversation between " + playerName() + " and " + n.Name + " (newest last):\n" + th +
		"\n\nThey agreed on a plan (" + m.Kind + ", " + whenText(m.At) + "). Reply with JSON only: {\"plan\": \"what the plan is, one short sentence (what they'll do, how long)\", \"destination\": \"where they're going, a place name in Leonida / Vice City, or empty\"}"
	out, err := chatMin("meta", []Msg{{Role: "user", Content: prompt}}, n.Name+" (plan)", 300)
	if err != nil {
		return
	}
	var r struct {
		Plan        string `json:"plan"`
		Destination string `json:"destination"`
	}
	if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
		_ = json.Unmarshal([]byte(out[i:j+1]), &r)
	}
	phoneMu.Lock()
	if r.Plan != "" {
		m.Plan = truncate(r.Plan, 200)
	}
	if m.Dest == "" && r.Destination != "" {
		m.Dest = r.Destination
	}
	savePhoneLocked()
	phoneMu.Unlock()
	if r.Plan != "" {
		addMemory(n.Key, "The plan with "+playerName()+" "+whenText(m.At)+": "+r.Plan+map[bool]string{true: " (going to " + m.Dest + ")", false: ""}[m.Dest != ""])
	}
}
