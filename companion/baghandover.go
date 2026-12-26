package main

// The bag on the player's back, held by someone for them, and back again: the game's own hand-over (plugin/src/baghandover.h),
// from the Companion menu (Give Bag, Take Bag) and from talk ("hold my bag", "give me my bag back"). The game's save keeps
// neither the bag nor what is in it while they have it, so who holds it and what was in it are kept here, with the save chain.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	bagItemName = "Stash Bag"
	bagSyncEach = 5 * time.Second // the plugin forgets a holder after 30 s
)

type bagThing struct {
	H string `json:"h"` // the game's item hash, 8 hex digits
	Q int    `json:"q"`
}

type heldBag struct {
	Things []bagThing `json:"things"`
	Back   bool       `json:"back,omitempty"` // handed back; kept until the plugin says what was in it is there
}

var (
	bagMu     sync.Mutex
	bagsHeld  map[string]heldBag // by person
	bagsDir   string
	bagSentAt time.Time
)

func bagsFile() string { return filepath.Join(chainDir(), "held_bags.json") }

func bagsLoadLocked() {
	if bagsHeld != nil && bagsDir == chainDir() {
		return
	}
	bagsDir, bagsHeld = chainDir(), map[string]heldBag{}
	if b, err := os.ReadFile(bagsFile()); err == nil {
		if json.Unmarshal(b, &bagsHeld) != nil || bagsHeld == nil {
			bagsHeld = map[string]heldBag{}
		}
	}
}

func bagRecord(key string) (heldBag, bool) {
	bagMu.Lock()
	defer bagMu.Unlock()
	bagsLoadLocked()
	b, ok := bagsHeld[key]
	return b, ok
}

// setBag: nil forgets it
func setBag(key string, h *heldBag) {
	if key == "" {
		return
	}
	bagMu.Lock()
	defer bagMu.Unlock()
	bagsLoadLocked()
	if h == nil {
		if _, ok := bagsHeld[key]; !ok {
			return
		}
		delete(bagsHeld, key)
	} else {
		bagsHeld[key] = *h
	}
	bagSentAt = time.Time{}
	_ = os.MkdirAll(chainDir(), 0o755)
	b, _ := json.MarshalIndent(bagsHeld, "", "  ")
	tmp := bagsFile() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, bagsFile())
	}
}

func holdsBag(n NPC) bool {
	b, ok := bagRecord(n.Key)
	return ok && !b.Back
}

// bagsAgain: a fresh ViceNet.asi knows nothing of who holds a bag.
func bagsAgain() {
	bagMu.Lock()
	bagSentAt = time.Time{}
	bagMu.Unlock()
}

// syncBags: with every snapshot; the plugin hears who near holds the player's bag, and puts it on them when it isn't there.
func syncBags(s *Snapshot) {
	if s == nil {
		return
	}
	bagMu.Lock()
	bagsLoadLocked()
	due := len(bagsHeld) > 0 && time.Since(bagSentAt) > bagSyncEach
	if due {
		bagSentAt = time.Now()
	}
	bagMu.Unlock()
	if !due {
		return
	}
	for _, p := range s.Peds {
		if p.Dead || !p.Human {
			continue
		}
		if n := npcSnapshot(p.ID); n.Key != "" && !n.Deceased && holdsBag(n) {
			sendCmd("PBAGOF", p.ID, n.VNID)
		}
	}
}

// startBag: give: the player's bag to them, else theirs back, with what was in it. The plugin answers with onBagReply.
func startBag(n NPC, give bool) {
	arg := "take" // the plugin says it from their side
	if !give {
		arg = "give"
		if b, ok := bagRecord(n.Key); ok && !b.Back {
			for _, t := range b.Things {
				arg += fmt.Sprintf(" %s:%d", t.H, t.Q)
			}
		}
	}
	act("bag_handover", n, "", arg)
}

// onBagReply: {"t":"bag","id":..,"dir":"take|give","ok":..,"why":..,"items":[{"h":..,"q":..}]}
func onBagReply(line []byte) {
	var m struct {
		ID, Dir, Why string
		OK           bool
		Items        []bagThing
	}
	if json.Unmarshal(line, &m) != nil || m.ID == "" {
		return
	}
	n := npcSnapshot(m.ID)
	if n.Key == "" {
		return
	}
	if !m.OK {
		docWrite("action", "the bag did not change hands with "+n.Name+": "+m.Why)
		uiToast(menuWhy(n.Name, m.Why))
		return
	}
	if m.Dir == "take" {
		setBag(n.Key, &heldBag{Things: m.Items})
		syncBags(currentWorld())
		transferItem("player", m.ID, bagItemName)
		uiToast(n.Name + " has your bag now: " + bagSays(m.Items))
		return
	}
	held, had := bagRecord(n.Key)
	if had {
		held.Back = true // forgotten only when the plugin says it is all there (onBagFill)
		setBag(n.Key, &held)
	}
	item := bagItemName
	for _, it := range n.Items {
		if isBagWord(it) {
			item = it
			break
		}
	}
	transferItem(m.ID, "player", item)
	uiToast(n.Name + " gave you the bag: " + bagSays(held.Things))
}

// onBagFill: {"t":"bagfill","id":..,"ok":..}: what was in the bag that came back is there, or not
func onBagFill(line []byte) {
	var m struct {
		ID string
		OK bool
	}
	if json.Unmarshal(line, &m) != nil || m.ID == "" {
		return
	}
	n := npcSnapshot(m.ID)
	b, ok := bagRecord(n.Key)
	if n.Key == "" || !ok || !b.Back {
		return
	}
	if !m.OK {
		docWrite("action", "not all that was in the bag "+n.Name+" held could be seen in it again; what it was is kept")
		return
	}
	setBag(n.Key, nil)
}

func bagSays(l []bagThing) string {
	n := 0
	for _, t := range l {
		n += t.Q
	}
	switch n {
	case 0:
		return "it is empty"
	case 1:
		return "1 thing in it"
	}
	return fmt.Sprintf("%d things in it", n)
}

// isBagWord: the thing named is a carried bag ("my bag", "the duffel with the cash"), not a bag OF something (a bag of weed).
func isBagWord(s string) bool {
	bag := false
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
		switch {
		case bagWords[w]:
			bag = true
		case !bagFill[w]:
			return false
		}
	}
	return bag
}

var bagWords = map[string]bool{"bag": true, "bags": true, "duffel": true, "duffle": true, "duffelbag": true, "dufflebag": true, "backpack": true}
var bagFill = map[string]bool{"my": true, "the": true, "your": true, "this": true, "that": true, "a": true, "stash": true, "sports": true,
	"gym": true, "black": true, "big": true, "with": true, "stuff": true, "everything": true, "in": true, "it": true, "cash": true,
	"money": true, "jewelry": true, "loot": true, "carried": true, "back": true}

// wantsBagBack (2.2.45): the player asks for the bag back ("give me the bag back", "let me get my bag", "my bag",
// "the bag I gave you", "hand it over, the duffel"), not to have it held ("hold my bag", "keep the bag").
var (
	bagWordRe = regexp.MustCompile(`(?i)\b(bag|duffel|duffle|backpack|stash bag|duffelbag|dufflebag)\b`)
	bagBackRe = regexp.MustCompile(`(?i)\b(back|give( it| that| me)?|hand( it| that| me)?|pass( it| me)?|toss( it| me)?|return|let me (get|have|grab)|i('ll| will)? (need|want|take)|gimme|the (bag|duffel|duffle) i gave you|my (bag|duffel|duffle)\b)`)
	bagHoldRe = regexp.MustCompile(`(?i)\b(hold|keep|carry|take|look after|watch) (on to |onto )?(my|the|this|that) (bag|duffel|duffle|backpack)\b|\b(you )?(hold|keep|carry) (it|that|this)\b`)
)

func wantsBagBack(said string) bool {
	if said == "" || !bagWordRe.MatchString(said) {
		return false
	}
	if bagHoldRe.MatchString(said) && !regexp.MustCompile(`(?i)\bback\b|i gave you`).MatchString(said) {
		return false // "take my bag", "hold the bag": them holding it, not giving it back
	}
	return bagBackRe.MatchString(said)
}
