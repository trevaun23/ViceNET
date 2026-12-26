package main

import (
	"strings"
	"testing"
	"time"
)

// (2.2.54) someone whose part in a job is done knows it (Jessica asked $300 for a drive she'd already handed over)
func TestDoneStepNotes254(t *testing.T) {
	s, g := questTestWorld(t)
	p2 := Ped{ID: strings.Repeat("8", 32), Human: true, HP: 200, X: 8, MK: "8888888888888888"}
	s.Peds = append(s.Peds, p2)
	setWorld(s)
	observeNPCs(s)
	if _, err := persistNPC(p2.ID, "gave their number"); err != nil {
		t.Fatal(err)
	}
	n := npcSnapshot(p2.ID)
	q, err := createQuest(&Quest{Title: "Retrieve the encrypted flash drive", GiverID: g.VNID, GiverName: g.Name, Summary: "get the drive",
		Locations: map[string]*QuestLocation{"club": {X: 300, Y: 300, Label: "NINE1NINE"}},
		Objectives: []*QuestObjective{
			{Type: "AcquireItem", Params: map[string]any{"item": "encrypted flash drive", "actorId": n.VNID}},
			{Type: "GoToLocation", Description: "Travel to the giver's home", Params: map[string]any{"locationKey": "club", "radius": 25.0}},
		}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	questMu.Lock()
	lq := questByID[q.ID]
	lq.Status, lq.Current = QInProgress, 1
	lq.Objectives[0].Status, lq.Objectives[0].DoneAt = ObjCompleted, time.Now()
	lq.Objectives[1].Status = ObjActive
	questMu.Unlock()
	notes := strings.Join(doneStepNotes(n), " ")
	if !strings.Contains(notes, "already handed encrypted flash drive") || !strings.Contains(notes, "never ask for money") || !strings.Contains(notes, "Travel to the giver's home") {
		t.Fatalf("done note: %q", notes)
	}
	if !inJobWithPlayer(n.VNID) {
		t.Fatal("not a chance run-in")
	}
	if !strings.Contains(stepPayRule(&QuestObjective{}), "owe you nothing") || !strings.Contains(stepPayRule(&QuestObjective{Params: map[string]any{"amount": 50.0}}), "$50") {
		t.Fatal("pay rule")
	}
	c := n
	c.Following, c.VNID = true, "vn-companion"
	if jn := strings.Join(playerJobsNote(c), " "); !strings.Contains(jn, "Done already") || !strings.Contains(jn, "Now: Travel to the giver's home") {
		t.Fatalf("companion's note: %q", jn)
	}
	m := stepForPerson(*lq, &QuestObjective{Type: "MeetNPC", Params: map[string]any{"actorId": n.VNID}}, n.VNID)
	if !strings.Contains(m, "is coming to meet you") {
		t.Fatalf("meet: %q", m)
	}
}
