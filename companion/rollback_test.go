package main

import (
	"testing"
	"time"
)

func TestEarlierSaveAsksAndWipes(t *testing.T) {
	tlMu.Lock()
	tlLoaded, tlSamples, tlPending, tlAsked, tlBehind = C().SaveChain, nil, nil, 0, 0
	tlMu.Unlock()
	t0 := time.Now().Add(-time.Hour)
	timelineTick(1_000_000, t0)
	timelineTick(1_000_100, t0.Add(2*time.Minute))
	cut := t0.Add(2 * time.Minute)
	timelineTick(1_000_400, t0.Add(10*time.Minute))
	// a memory made after the game passed the loaded time
	memMu.Lock()
	memories["rbtest"] = []*Memory{{ID: 1, Actor: "rbtest", Content: "old", Time: cut.Add(-time.Second)}, {ID: 2, Actor: "rbtest", Content: "future", Time: t0.Add(8 * time.Minute)}}
	memMu.Unlock()
	timelineTick(1_000_150, time.Now()) // an earlier save: 250 game minutes behind the furthest point
	timelineTick(1_000_150, time.Now()) // (a second reading: it is a load)
	tlMu.Lock()
	p := tlPending
	tlMu.Unlock()
	if p == nil || p.Memories < 1 {
		t.Fatalf("asked: %+v", p)
	}
	rollbackAnswer(true)
	memMu.Lock()
	l := memories["rbtest"]
	delete(memories, "rbtest")
	memMu.Unlock()
	if len(l) != 1 || l[0].Content != "old" {
		t.Fatalf("kept %d", len(l))
	}
	tlMu.Lock()
	defer tlMu.Unlock()
	for _, x := range tlSamples {
		if x.Real.After(cut) {
			t.Fatal("the timeline after the loaded point is gone")
		}
	}
	tlPending = nil
}
