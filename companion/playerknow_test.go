package main

import (
	"strings"
	"testing"
)

func TestPlayerMoneyAndCarNotes(t *testing.T) {
	cash, bank, stash, tot := int64(1240), int64(35000), int64(0), int64(36240)
	stl := true
	s := &Snapshot{}
	s.Player.Cash, s.Player.Bank, s.Player.Stash, s.Player.WTot = &cash, &bank, &stash, &tot
	s.Player.Veh, s.Player.Drv, s.Player.VStl = true, true, &stl
	s.Peds = []Ped{{ID: "c1", Human: true, Inpv: true}}
	worldMu.Lock()
	old := world
	world = s
	worldMu.Unlock()
	defer func() { worldMu.Lock(); world = old; worldMu.Unlock() }()
	if !C().CompKnowMoney || !C().CompKnowCar {
		t.Skip("defaults off in this config")
	}
	comp := NPC{ID: "c1", Key: "c1", Following: true}
	m := playerMoneyNote(comp)
	if len(m) != 1 || !strings.Contains(m[0], "$1,240 cash") || !strings.Contains(m[0], "$35,000 in the bank") || strings.Contains(m[0], "stash") || !strings.Contains(m[0], "$36,240 all told") {
		t.Fatalf("money note: %v", m)
	}
	if got := playerMoneyNote(NPC{ID: "c1", Key: "c1"}); got != nil {
		t.Fatalf("a stranger got the money note: %v", got)
	}
	c := strings.Join(playerCarNote(comp), " ")
	if !strings.Contains(c, "stolen car") || !strings.Contains(c, "insurance") {
		t.Fatalf("car note: %v", c)
	}
	stl = false
	c = strings.Join(playerCarNote(comp), " ")
	if !strings.Contains(c, "Nothing says it's stolen") {
		t.Fatalf("car note (own): %v", c)
	}
	// (2.0.77) a stranger riding along: what kind of car, and not to assume it's the player's
	stl = true
	c = strings.Join(playerCarNote(NPC{ID: "c1", Key: "c1"}), " ")
	if !strings.Contains(c, "is in") || !strings.Contains(c, "don't assume") {
		t.Fatalf("car note (stranger): %v", c)
	}
	s.Player.Cash = nil
	if got := playerMoneyNote(comp); got != nil {
		t.Fatalf("money note without the game's figures: %v", got)
	}
}
