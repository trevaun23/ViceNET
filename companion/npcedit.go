package main

// (2.2.53) Edited by hand from the dashboard: an NPC's details (name, age, date of birth, sex, occupation,
// nickname), a memory's importance, their conversation history with the player, and their texts.

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// setMemoryImportance: one memory's importance (0..1), which weighs how often it's recalled.
func setMemoryImportance(id int64, v float64) bool {
	memMu.Lock()
	defer memMu.Unlock()
	for _, l := range memories {
		for _, m := range l {
			if m.ID == id {
				m.Importance = min(1, max(0, v))
				memDirty = true
				return true
			}
		}
	}
	return false
}

// ageOnDate: how old someone born on dob (YYYY-MM-DD) is on day t; -1 when dob isn't a date.
func ageOnDate(dob string, t time.Time) int {
	b, err := time.Parse("2006-01-02", strings.TrimSpace(dob))
	if err != nil || t.IsZero() {
		return -1
	}
	a := t.Year() - b.Year()
	if t.Month() < b.Month() || (t.Month() == b.Month() && t.Day() < b.Day()) {
		a--
	}
	return a
}

// todayInGame: the date ages are counted on (the same one dates of birth are made from, dobFor).
func todayInGame() time.Time { return time.Now() }

// syncAgeToDOB: an age that doesn't fit their date of birth follows the date (Bio and record disagreed).
func syncAgeToDOB(n *NPC) bool {
	if n.Bio != nil && n.DOB != "" && n.Bio.DateOfBirth != n.DOB {
		n.Bio.DateOfBirth = n.DOB // one date of birth: the bio's matches the record's
	}
	dob := n.DOB
	if dob == "" && n.Bio != nil {
		dob = n.Bio.DateOfBirth
	}
	a := ageOnDate(dob, todayInGame())
	if a < 1 || a > 110 || a == n.Age {
		return false
	}
	n.Age = a
	return true
}

// npcDOB: their date of birth, from the record or the bio.
func npcDOB(n NPC) string {
	if n.DOB != "" {
		return n.DOB
	}
	if n.Bio != nil {
		return n.Bio.DateOfBirth
	}
	return ""
}

func npcOccupation(n NPC) string {
	if n.Bio != nil && n.Bio.Occupation != "" {
		return n.Bio.Occupation
	}
	return n.Occupation
}

// npcDetails: what the Details editor shows, with the age their date of birth gives.
func npcDetails(n NPC) map[string]any {
	dob := npcDOB(n)
	return map[string]any{"key": n.Key, "name": n.Name, "age": n.Age, "dob": dob, "male": n.Male, "occupation": npcOccupation(n),
		"nickname": n.Nickname, "age_from_dob": ageOnDate(dob, todayInGame()), "persistent": n.Persistent}
}

type detailsIn struct {
	Name, DOB, Occupation, Nickname, Sex string
	Age                                  *int
	AgeFromDOB                           bool `json:"age_from_dob"`
}

// editNPCDetails: the details changed; an age that doesn't fit the date of birth is refused unless the date
// changes with it (or "age from date of birth" is asked).
func editNPCDetails(key string, in detailsIn) error {
	n, found := personaOrNPC(key)
	if !found {
		return fmt.Errorf("no such NPC")
	}
	if in.DOB != "" {
		if _, err := time.Parse("2006-01-02", in.DOB); err != nil {
			return fmt.Errorf("date of birth: YYYY-MM-DD")
		}
	}
	if in.Age != nil && (*in.Age < 0 || *in.Age > 120) {
		return fmt.Errorf("age: 0 to 120")
	}
	name := strings.TrimSpace(in.Name)
	if name != "" && !strings.EqualFold(name, n.Name) && n.Persistent && takenNames()[strings.ToLower(name)] {
		return fmt.Errorf("another persistent NPC already has that name")
	}
	withNPC(n.Key, func(x *NPC) {
		if name != "" && name != x.Name {
			x.Name = name
			x.First, x.Middle, x.Last = "", "", ""
			splitNameParts(x)
			x.Spoken = max(x.Spoken, 2)
			x.KeepFirst = true
			applyName(x)
		}
		switch strings.ToLower(in.Sex) {
		case "male":
			x.Male = true
		case "female":
			x.Male = false
		}
		if in.DOB != "" {
			x.DOB = in.DOB
		}
		if in.Age != nil {
			x.Age = *in.Age
		}
		if in.AgeFromDOB || (in.DOB != "" && in.Age == nil) {
			if a := ageOnDate(npcDOB(*x), todayInGame()); a >= 0 {
				x.Age = a
			}
		}
		if occ := strings.TrimSpace(in.Occupation); occ != "" || in.Occupation != "" {
			x.Occupation = occ
			if x.Bio != nil {
				x.Bio.Occupation = occ
			}
		}
		x.Nickname = strings.TrimSpace(in.Nickname)
		if x.Bio != nil {
			x.Bio.FullName, x.Bio.DateOfBirth = x.Name, npcDOB(*x)
			x.Bio.Source = "edited"
		}
		if x.MetaBy == nil {
			x.MetaBy = map[string]string{}
		}
		x.MetaBy["details"] = "dashboard " + time.Now().Format(time.RFC3339)
	})
	go saveNPCStore()
	return nil
}

type historyIn struct {
	Op            string // edit | delete | add
	Time          string // the line's time (RFC3339Nano), for edit and delete
	Speaker, Text string
}

// editHistory: one line of their conversation history changed, removed, or added (at the end, now).
func editHistory(key string, in historyIn) error {
	n, found := personaOrNPC(key)
	if !found {
		return fmt.Errorf("no such NPC")
	}
	text := strings.TrimSpace(in.Text)
	var at time.Time
	if in.Op != "add" {
		t, err := time.Parse(time.RFC3339Nano, in.Time)
		if err != nil {
			return fmt.Errorf("the line's time")
		}
		at = t
	}
	if in.Op != "delete" && text == "" {
		return fmt.Errorf("no words (use delete to remove it)")
	}
	err := fmt.Errorf("no such line")
	withNPC(n.Key, func(x *NPC) {
		switch in.Op {
		case "add":
			sp := strings.TrimSpace(in.Speaker)
			if sp == "" {
				sp = x.Name
			}
			x.History = append(x.History, Line{Time: time.Now(), Speaker: sp, Text: text})
			err = nil
			return
		}
		for i, l := range x.History {
			if !l.Time.Equal(at) {
				continue
			}
			if in.Op == "delete" {
				x.History = append(x.History[:i], x.History[i+1:]...)
				if i < x.Summarized {
					x.Summarized--
				}
			} else {
				x.History[i].Text = text
				if sp := strings.TrimSpace(in.Speaker); sp != "" {
					x.History[i].Speaker = sp
				}
			}
			err = nil
			return
		}
	})
	if err == nil {
		go saveNPCStore()
	}
	return err
}

type phoneIn struct {
	Contact string
	Op      string // edit | delete | add
	Time    string // the message's time (RFC3339Nano), for edit and delete
	From    string // npc | player (add)
	Text    string
}

// editPhoneMsg: one text in a contact's thread changed, removed, or added (written in, nothing sent, no reply).
func editPhoneMsg(in phoneIn) error {
	n, err := contactKey(in.Contact)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(in.Text)
	if in.Op != "delete" && text == "" {
		return fmt.Errorf("no words (use delete to remove it)")
	}
	var at time.Time
	if in.Op != "add" {
		t, e := time.Parse(time.RFC3339Nano, in.Time)
		if e != nil {
			return fmt.Errorf("the message's time")
		}
		at = t
	}
	phoneMu.Lock()
	defer phoneMu.Unlock()
	th := phoneData.Threads[n.Key]
	if in.Op == "add" {
		from := "npc"
		if in.From == "player" {
			from = "player"
		}
		m := PhoneMsg{From: from, Text: text, Time: time.Now(), Read: true, Source: "dashboard"}
		if gt, ok := gameNowT(); ok {
			m.GameAt = gt
			m.GameTime = gt.Format("Mon 3:04 PM")
		}
		phoneData.Threads[n.Key] = append(th, m)
		savePhoneLocked()
		return nil
	}
	for i, m := range th {
		if !m.Time.Equal(at) {
			continue
		}
		if in.Op == "delete" {
			phoneData.Threads[n.Key] = append(th[:i], th[i+1:]...)
		} else {
			th[i].Text = text
		}
		savePhoneLocked()
		return nil
	}
	return fmt.Errorf("no such message")
}

func webNPCEdit(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/npc/{key}/details", func(w http.ResponseWriter, r *http.Request) {
		n, found := personaOrNPC(r.PathValue("key"))
		if !found {
			fail(w, 404, "no such NPC")
			return
		}
		ok(w, npcDetails(n))
	})
	mux.HandleFunc("POST /api/fw/npc/{key}/details", func(w http.ResponseWriter, r *http.Request) {
		var in detailsIn
		_ = readBody(r, &in)
		if err := editNPCDetails(r.PathValue("key"), in); err != nil {
			fail(w, 400, err.Error())
			return
		}
		n, _ := personaOrNPC(r.PathValue("key"))
		ok(w, npcDetails(n))
	})
	mux.HandleFunc("GET /api/fw/npc/{key}/history", func(w http.ResponseWriter, r *http.Request) {
		n, found := personaOrNPC(r.PathValue("key"))
		if !found {
			fail(w, 404, "no such NPC")
			return
		}
		lines := n.History
		if lines == nil {
			lines = []Line{}
		}
		ok(w, map[string]any{"key": n.Key, "name": n.Name, "lines": lines})
	})
	mux.HandleFunc("POST /api/fw/npc/{key}/history", func(w http.ResponseWriter, r *http.Request) {
		var in historyIn
		_ = readBody(r, &in)
		if err := editHistory(r.PathValue("key"), in); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/v1/phone/message", func(w http.ResponseWriter, r *http.Request) {
		var in phoneIn
		_ = readBody(r, &in)
		if err := editPhoneMsg(in); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
}
