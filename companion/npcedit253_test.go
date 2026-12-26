package main

import (
	"testing"
	"time"
)

// (2.2.53) details, history and texts edited by hand; an age that doesn't fit the date of birth follows it.
func TestNPCEdit253(t *testing.T) {
	if a := ageOnDate("1990-06-15", time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC)); a != 35 {
		t.Fatalf("age the day before the birthday: %d", a)
	}
	if a := ageOnDate("1990-06-15", time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)); a != 36 {
		t.Fatalf("age on the birthday: %d", a)
	}
	n := NPC{DOB: "1990-01-01", Age: 22, Bio: &Bio{DateOfBirth: "1985-01-01"}}
	syncAgeToDOB(&n)
	if n.Age != ageOnDate("1990-01-01", time.Now()) || n.Bio.DateOfBirth != "1990-01-01" {
		t.Fatalf("synced: age %d, bio dob %s", n.Age, n.Bio.DateOfBirth)
	}
	_, p := questTestWorld(t)
	if err := editNPCDetails(p.Key, detailsIn{DOB: "1980-03-02", Occupation: "Electrician", Sex: "female"}); err != nil {
		t.Fatal(err)
	}
	x := npcSnapshot(p.ID)
	if x.DOB != "1980-03-02" || x.Age != ageOnDate("1980-03-02", time.Now()) || x.Occupation != "Electrician" || x.Male {
		t.Fatalf("details: %+v", npcDetails(x))
	}
	if editNPCDetails(p.Key, detailsIn{DOB: "03/02/1980"}) == nil {
		t.Fatal("a bad date is refused")
	}
	if err := editHistory(p.Key, historyIn{Op: "add", Speaker: "Jason", Text: "hey"}); err != nil {
		t.Fatal(err)
	}
	h := npcSnapshot(p.ID).History
	at := h[len(h)-1].Time.Format(time.RFC3339Nano)
	if err := editHistory(p.Key, historyIn{Op: "edit", Time: at, Text: "hello there"}); err != nil {
		t.Fatal(err)
	}
	if h = npcSnapshot(p.ID).History; h[len(h)-1].Text != "hello there" {
		t.Fatalf("edited: %+v", h[len(h)-1])
	}
	if err := editHistory(p.Key, historyIn{Op: "delete", Time: at}); err != nil {
		t.Fatal(err)
	}
	if len(npcSnapshot(p.ID).History) != len(h)-1 {
		t.Fatal("deleted")
	}
	if err := editPhoneMsg(phoneIn{Contact: p.VNID, Op: "add", From: "npc", Text: "you up?"}); err != nil {
		t.Fatal(err)
	}
	th := thread(p.Key)
	mt := th[len(th)-1].Time.Format(time.RFC3339Nano)
	if err := editPhoneMsg(phoneIn{Contact: p.VNID, Op: "edit", Time: mt, Text: "you around?"}); err != nil {
		t.Fatal(err)
	}
	if th = thread(p.Key); th[len(th)-1].Text != "you around?" || th[len(th)-1].From != "npc" {
		t.Fatalf("text edited: %+v", th[len(th)-1])
	}
	if err := editPhoneMsg(phoneIn{Contact: p.VNID, Op: "delete", Time: mt}); err != nil {
		t.Fatal(err)
	}
	if len(thread(p.Key)) != len(th)-1 {
		t.Fatal("text deleted")
	}
}
