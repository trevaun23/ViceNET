package main

import (
	"strings"
	"testing"
)

func TestPoliceCanBecomeCompanion(t *testing.T) {
	id := strings.Repeat("9", 32)
	me := Ped{ID: id, Human: true, HP: 200, Male: true, X: 2}
	s := snap(me)
	setWorld(s)
	observeNPCs(s)
	withNPC(id, func(n *NPC) { n.Police = true })

	n := npcSnapshot(id)
	if !n.Police {
		t.Fatal("setup: NPC is not marked as police")
	}
	for _, name := range []string{"FollowPlayer", "BecomeCompanion"} {
		a := actionByName(name)
		if a == nil {
			t.Fatalf("%s missing", name)
		}
		if a.eligible(me, n, s) {
			t.Errorf("%s offered to a police officer nobody asked along", name)
		}
		if ok, detail := evalRules(parseRuleDSL(builtinRules[name]), id); ok {
			t.Errorf("%s YAML rule offered to a police officer nobody asked along: %+v", name, detail)
		}
	}

	addDialogue("player", id, "come with me", "typed", false, "")
	n = npcSnapshot(id)
	for _, name := range []string{"FollowPlayer", "BecomeCompanion"} {
		a := actionByName(name)
		if !a.eligible(me, n, s) {
			t.Errorf("%s still excludes an asked-along police officer", name)
		}
		if ok, detail := evalRules(parseRuleDSL(builtinRules[name]), id); !ok {
			t.Errorf("%s YAML rule excludes an asked-along police officer: %+v", name, detail)
		}
	}
	names := actionNames(eligibleActions(s, n))
	if !strings.Contains(names, "`FollowPlayer`") || !strings.Contains(names, "`BecomeCompanion`") {
		t.Errorf("asked-along police officer actions: %s", names)
	}
	hasSetCompanion := false
	for _, o := range textBoxOptions(id) {
		if o.label == "Set Companion" {
			hasSetCompanion = true
			break
		}
	}
	if !hasSetCompanion {
		t.Error("text box options lack Set Companion for a police officer")
	}
	if !agreesToComeAlong(NPC{Police: true}, Ped{}, "Come with me", "Okay, lead the way") {
		t.Error("a police officer who agrees to come along should follow")
	}
}
