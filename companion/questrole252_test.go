package main

import (
	"strings"
	"testing"
)

// (2.2.52) people in a job know their own part: the man handing the filters over isn't "picking them up", the
// woman who asked for them isn't surprised to see you and didn't get them herself, and a cue isn't your request.
func TestQuestRoles252(t *testing.T) {
	_, n := questTestWorld(t)
	q := Quest{Title: "Pick up HVAC filter for Dariela", GiverID: n.VNID, GiverName: "Dariela Arias",
		Objectives: []*QuestObjective{
			{Type: "AcquireItem", Description: "Get a pack of HVAC filters from the store clerk", Params: map[string]any{"item": "HVAC filter pack", "actorId": "vn-luis"}},
			{Type: "DeliverItem", Description: "Deliver the filter pack to Dariela at her home", Params: map[string]any{"item": "HVAC filter pack", "actorId": n.VNID}},
		}}
	luis := stepForPerson(q, q.Objectives[0], "vn-luis")
	if !strings.Contains(luis, "you're the one handing HVAC filter pack over") || strings.Contains(luis, "from the store clerk") {
		t.Fatalf("Luis's part: %q", luis)
	}
	dar := stepForPerson(q, q.Objectives[1], n.VNID)
	if !strings.Contains(dar, "is bringing you HVAC filter pack") || strings.Contains(dar, "Deliver the filter") {
		t.Fatalf("Dariela's part: %q", dar)
	}
	if g := giverSideNote(q); !strings.Contains(g, "You don't have HVAC filter pack") {
		t.Fatalf("giver side: %q", g)
	}
	// the giver of a job under way is never told it's a chance run-in
	qq, err := createQuest(&Quest{Title: "Stranded", GiverID: n.VNID, Summary: "come get me",
		Locations:  map[string]*QuestLocation{"pickup": {X: 300, Y: 300, Label: "the pier"}},
		Objectives: []*QuestObjective{{Type: "GoToLocation", Params: map[string]any{"locationKey": "pickup", "radius": 25.0}}}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	questMu.Lock()
	questByID[qq.ID].Status = QPending
	questMu.Unlock()
	if !inJobWithPlayer(n.VNID) {
		t.Fatalf("an offered job (%s) ties them to the player", qq.Status)
	}
	if inJobWithPlayer("vn-nobody") {
		t.Fatal("someone with no job isn't tied")
	}
	// a cue or a job title isn't something the player asked
	for _, s := range []string{"(Jason is walking up to you right now: you sent them on your job)", "Stranded", "[WHY YOU CAME] x"} {
		if !notPlayerWords(s) {
			t.Fatalf("not the player's words: %q", s)
		}
	}
	if notPlayerWords("can you put on a red dress") {
		t.Fatal("a real request counts")
	}
}
