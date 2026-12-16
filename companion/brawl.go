package main

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// Brawls (1.23): a fist fight that stops at half health. Both put their weapons away and fight bare-handed;
// ViceNet watches their health, and when one of them is down to half (or on the ground) it's over: both stop,
// the winner is told as direct narration (everyone close hears it and reacts) and it goes into both memories.
// A follower or bodyguard who wants to brawl asks first, in the text box.

type brawl struct {
	a, b      string // ped ids ("player" for the player)
	aName     string
	bName     string
	a0, b0    int // health when it started
	start     time.Time
	followerA bool
}

var (
	brMu   sync.Mutex
	brawls []*brawl
	brOnce sync.Once
)

func brawlHP(s *Snapshot, id string) (int, bool) {
	if id == "player" {
		return s.Player.HP, true
	}
	p, ok := s.ped(id)
	if !ok || p.Dead {
		return 0, false
	}
	if p.Ragdoll {
		return -1, true // on the ground: they lost
	}
	return p.HP, true
}

// healthLeft: 0..1 of what they started with (GTA peds die at 100 of 200: that floor isn't counted).
func healthLeft(hp, start int) float64 {
	if hp < 0 {
		return 0
	}
	floor := 0
	if start > 120 {
		floor = 100
	}
	if start-floor <= 0 {
		return 1
	}
	return math.Max(0, float64(hp-floor)/float64(start-floor))
}

// startBrawl: n squares up to target ("" or "player" = the player).
func startBrawl(n NPC, target string) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	if target == "" {
		target = "player"
	}
	if isCompanionNPC(npcSnapshot(n.ID)) && (target == "player" || isCompanionNPC(npcSnapshot(target))) {
		return "" // (2.1.9) a companion never squares up to you or another companion, whoever asks
	}
	go brOnce.Do(func() { go runBrawls() })
	begin := func() {
		s := currentWorld()
		if s == nil {
			return
		}
		a0, _ := brawlHP(s, n.ID)
		b0, _ := brawlHP(s, target)
		tgt := ""
		if target != "player" {
			tgt = target
		}
		act("brawl", n, tgt, "")
		brMu.Lock()
		brawls = append(brawls, &brawl{a: n.ID, b: target, aName: n.Name, bName: npcName(target), a0: a0, b0: b0, start: time.Now(), followerA: n.Following || n.Guard})
		brMu.Unlock()
		publish("action", n.Name, n.Name+" starts a fist fight with "+npcName(target), nil)
	}
	// (2.1.3) no yes/no card first (the old "wants to throw hands" choice): a companion picks a fight like
	// anyone else; tell them to stop in the conversation
	begin()
	return ""
}

func runBrawls() {
	for {
		time.Sleep(500 * time.Millisecond)
		s := currentWorld()
		if s == nil {
			continue
		}
		brMu.Lock()
		var live []*brawl
		var done []*brawl
		for _, b := range brawls {
			ha, oka := brawlHP(s, b.a)
			hb, okb := brawlHP(s, b.b)
			fa, fb := healthLeft(ha, b.a0), healthLeft(hb, b.b0)
			switch {
			case !oka || !okb || time.Since(b.start) > 3*time.Minute:
				done = append(done, b)
				b.a0 = -999 // no result
			case fa <= 0.5 || fb <= 0.5:
				if fa > fb {
					b.b0 = -1 // b lost
				} else {
					b.a0 = -1 // a lost
				}
				done = append(done, b)
			default:
				live = append(live, b)
			}
		}
		brawls = live
		brMu.Unlock()
		for _, b := range done {
			endBrawl(b)
		}
	}
}

func endBrawl(b *brawl) {
	for _, id := range []string{b.a, b.b} {
		if id != "player" {
			sendCmd("ACT", "calm_down", id, noID, "")
		}
	}
	go func() {
		time.Sleep(12 * time.Second)
		for _, id := range []string{b.a, b.b} {
			if id == "player" {
				continue
			}
			sendCmd("ACT", "unblock", id, noID, "")
			if n := npcSnapshot(id); n.Following || n.Guard {
				sendCmd("ACT", "come_along", id, noID, "")
			}
		}
	}()
	if b.a0 == -999 {
		return
	}
	winner, loser := b.aName, b.bName
	if b.a0 == -1 {
		winner, loser = b.bName, b.aName
	}
	text := fmt.Sprintf("%s won the fist fight: %s is beaten and stops fighting.", winner, loser)
	for _, id := range []string{b.a, b.b} {
		if id != "player" {
			addMemory(id, fmt.Sprintf("Fist fight: %s beat %s.", winner, loser))
			storeMemory(id, fmt.Sprintf("I got into a fist fight with %s. %s won.", map[bool]string{true: b.bName, false: b.aName}[id == b.a], winner), MemoryOpts{Importance: 0.7, Emotion: "angry", Tags: []string{"brawl"}})
		}
	}
	directNarrationP(text, b.a, b.b, P2Urgent, "brawl")
}
