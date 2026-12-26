package main

import (
	"testing"
	"time"
)

func TestQuestRevivedAfterLapse(t *testing.T) {
	_, n := questTestWorld(t)
	c, err := createQuest(newTestQuest(n, 0), "test")
	if err != nil {
		t.Fatal(err)
	}
	c, err = offerQuest(c.ID, "Can you come get me at the pier?")
	if err != nil {
		t.Fatal(err)
	}
	questMu.Lock()
	q := questByID[c.ID]
	q.setStatus(QExpired, "test: ran out")
	q.EndedAt = time.Now()
	questMu.Unlock()
	if len(lapsedQuestNote(npcSnapshot(n.Key))) == 0 {
		t.Fatal("the giver knows their offer ran out")
	}
	if !reviveAsked("Sure, let's do it now. Let's go") || reviveAsked("yeah, nice weather") {
		t.Fatal("revive words")
	}
	r, err := reviveQuest(c.ID)
	if err != nil || r.Status != QInProgress || r.Objectives[0].Status != ObjActive {
		t.Fatal(r.Status, err)
	}
	if x, ok := revivableQuest(n.VNID); ok && x.ID == c.ID {
		t.Fatal("back on: nothing lapsed any more")
	}
	_, _ = cancelQuest(c.ID, "test over")
}
