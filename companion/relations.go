package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Acquaintance / friendship: one record per pair of people (the player is "player", NPCs by record key).
// Familiarity grows with every line they exchange and everything they do together; liking (affinity) goes
// up with gifts, money, help and kind words and down with attacks. The level comes from both:
//   stranger -> acquaintance (familiarity >= AcquaintanceAt) -> friend (>= FriendAt and liking > 0)
//   -> close friend (familiarity >= 2x FriendAt and liking >= 40); liking <= -25 makes them enemies.
// It decides who becomes persistent (persist.go) and is exposed to prompts and mods as decorators.

type Relation struct {
	A            string    `json:"a"`
	B            string    `json:"b"`
	AName        string    `json:"a_name"`
	BName        string    `json:"b_name"`
	Familiarity  float64   `json:"familiarity"`
	Affinity     float64   `json:"affinity"` // -100..100
	Interactions int       `json:"interactions"`
	Contact      bool      `json:"contact"` // they swapped numbers
	First        time.Time `json:"first"`
	Last         time.Time `json:"last"`
	Notes        []string  `json:"notes,omitempty"`
}

var (
	relMu       sync.Mutex
	rels        = map[string]*Relation{}
	relLastBump = map[string]time.Time{}
)

// relKey: the record key of an actor ("player" stays "player").
func relKey(id string) string {
	if id == "" || id == noID {
		return ""
	}
	if id == "player" {
		return "player"
	}
	if k := memKey(id); k != "" {
		return k
	}
	return id
}

func pairKey(a, b string) (string, string, string) {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b, a, b
}

func relFile() string { return filepath.Join(chainDir(), "relationships.json") }

func loadRelations() {
	relMu.Lock()
	defer relMu.Unlock()
	rels = map[string]*Relation{}
	if b, err := os.ReadFile(relFile()); err == nil {
		_ = json.Unmarshal(b, &rels)
	}
}

func saveRelations() {
	relMu.Lock()
	b, err := json.Marshal(rels)
	relMu.Unlock()
	if err == nil {
		_ = os.MkdirAll(chainDir(), 0o755)
		_ = os.WriteFile(relFile()+".tmp", b, 0o644)
		_ = os.Rename(relFile()+".tmp", relFile())
	}
}

// bumpRelation adds familiarity and liking between two actors (note is kept, the last few).
func bumpRelation(a, b string, fam, aff float64, note string) *Relation {
	ka, kb := relKey(a), relKey(b)
	if ka == "" || kb == "" || ka == kb {
		return nil
	}
	pk, x, y := pairKey(ka, kb)
	relMu.Lock()
	r := rels[pk]
	if r == nil {
		r = &Relation{A: x, B: y, First: time.Now()}
		rels[pk] = r
	}
	// talking a lot in one minute isn't the same as knowing someone for weeks: lines count less in a burst
	if fam > 0 && fam <= 1 {
		if t := relLastBump[pk]; time.Since(t) < 20*time.Second {
			fam *= 0.5
		}
		relLastBump[pk] = time.Now()
	}
	r.Familiarity = math.Round((r.Familiarity+fam)*10) / 10
	r.Affinity = math.Max(-100, math.Min(100, r.Affinity+aff))
	r.Interactions++
	r.Last = time.Now()
	if note != "" {
		r.Notes = append(r.Notes, time.Now().Format("Jan 2 15:04")+" "+note)
		if len(r.Notes) > 8 {
			r.Notes = r.Notes[len(r.Notes)-8:]
		}
	}
	c := *r
	relMu.Unlock()
	c.AName, c.BName = nameOrEmpty(c.A), nameOrEmpty(c.B)
	go considerPersistence(ka, kb, c)
	return &c
}

func getRelation(a, b string) Relation {
	ka, kb := relKey(a), relKey(b)
	pk, x, y := pairKey(ka, kb)
	relMu.Lock()
	defer relMu.Unlock()
	if r := rels[pk]; r != nil {
		c := *r
		return c
	}
	return Relation{A: x, B: y}
}

func relationLevel(r Relation) string {
	c := C()
	switch {
	case r.Affinity <= -25 && r.Familiarity >= 1:
		return "enemy"
	case r.B == "player" || r.A == "player":
		if r.Familiarity >= float64(c.ConfidantFam) && r.Affinity >= float64(c.ConfidantAff) && r.Affinity > -25 {
			return "confidant" // (2.0.64) above close friend, with the player only: absolute trust
		}
		if r.Familiarity >= 2*c.FriendAt && r.Affinity >= 40 {
			return "close friend"
		}
		if r.Familiarity >= c.FriendAt && r.Affinity > 0 {
			return "friend"
		}
		if r.Familiarity >= c.AcquaintanceAt {
			return "acquaintance"
		}
		if r.Familiarity > 0 {
			return "met once"
		}
		return "stranger"
	case r.Familiarity >= 2*c.FriendAt && r.Affinity >= 40:
		return "close friend"
	case r.Familiarity >= c.FriendAt && r.Affinity > 0:
		return "friend"
	case r.Familiarity >= c.AcquaintanceAt:
		return "acquaintance"
	case r.Familiarity > 0:
		return "met once"
	}
	return "stranger"
}

func relationMap(r Relation, from string) map[string]any {
	other := r.B
	if relKey(from) == r.B {
		other = r.A
	}
	return map[string]any{"with": other, "with_name": nameOrEmpty(other), "level": relationLevel(r), "familiarity": r.Familiarity,
		"affinity": r.Affinity, "interactions": int64(r.Interactions), "contact": r.Contact, "last": humanAgo(r.Last), "notes": jValue(r.Notes)}
}

// relationsOf: everyone this actor knows, closest first.
func relationsOf(id string, min float64) []map[string]any {
	k := relKey(id)
	relMu.Lock()
	var list []Relation
	for _, r := range rels {
		if (r.A == k || r.B == k) && r.Familiarity >= min {
			list = append(list, *r)
		}
	}
	relMu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Familiarity > list[j].Familiarity })
	out := []map[string]any{}
	for _, r := range list {
		out = append(out, relationMap(r, k))
	}
	return out
}

func allRelations() []Relation {
	relMu.Lock()
	out := make([]Relation, 0, len(rels))
	for _, r := range rels {
		c := *r
		out = append(out, c)
	}
	relMu.Unlock()
	for i := range out {
		out[i].AName, out[i].BName = nameOrEmpty(out[i].A), nameOrEmpty(out[i].B)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Familiarity > out[j].Familiarity })
	return out
}

// relationText: how an NPC knows the people around it, for its prompt.
func relationText(id string) string {
	var b strings.Builder
	for _, r := range relationsOf(id, 0.5) {
		lvl := jString(r["level"])
		name := jString(r["with_name"])
		if jString(r["with"]) == "player" {
			name = playerName() + " (the player)"
		}
		fmt.Fprintf(&b, "- %s: %s", name, lvl)
		if lvl == "confidant" { // (2.0.64)
			b.WriteString(" (" + confidantText() + ")")
		}
		if jTruthy(r["contact"]) {
			b.WriteString(", you have each other's numbers")
		}
		if a := jFloat(r["affinity"]); a >= 25 {
			b.WriteString(", you like them")
		} else if a <= -15 {
			b.WriteString(", you don't like them")
		}
		b.WriteString("\n")
		if b.Len() > 900 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// relationsFromEvent: what the event bus says about who is getting to know whom.
func relationsFromEvent(e Event) {
	o, t := e.Originator, e.Target
	switch e.Type {
	case "dialogue", "dialogue_player", "dialogue_background":
		if o != "" && t != "" && t != "everyone nearby" {
			bumpRelation(o, t, 1, 0.5, "")
		}
	case "item_given":
		bumpRelation(o, t, 2, 8, "gave "+jString(e.Data["item"]))
	case "money_sent":
		bumpRelation(o, t, 2, math.Min(15, 3+jFloat(e.Data["amount"])/25), fmt.Sprintf("sent $%v", e.Data["amount"]))
	case "follower_changed":
		if jTruthy(e.Data["following"]) {
			bumpRelation(o, "player", 3, 10, "started following")
		}
	case "assault":
		bumpRelation(o, t, 1, -35, "attacked")
		if t == "player" {
			noteAttackedPlayer(o) // (2.0.61)
		}
	case "action":
		switch jString(e.Data["action"]) {
		case "AttackPlayer":
			bumpRelation(o, "player", 1, -30, "attacked the player")
			noteAttackedPlayer(o) // (2.0.61)
		case "FightAlongsidePlayer", "BecomeCompanion":
			bumpRelation(o, "player", 2, 12, "fought alongside")
		case "ClearWantedLevel":
			bumpRelation(o, "player", 1, 5, "let them off")
		case "CalmDown":
			bumpRelation(o, "player", 1, 6, "was talked down")
		}
	}
}

func hasContact(id string) bool { return getRelation(id, "player").Contact }

func setContact(id string) {
	bumpRelation(id, "player", 3, 10, "gave their number")
	ka := relKey(id)
	pk, _, _ := pairKey(ka, "player")
	relMu.Lock()
	if r := rels[pk]; r != nil {
		r.Contact = true
	}
	relMu.Unlock()
}

// confidantText (2.0.64): what being the player's confidant means, for prompts.
func confidantText() string {
	return "your confidant: you trust " + playerName() + " absolutely. You're open to anything they ask or suggest, you go along with what they want and want to please them, deferring to them willingly; you love them, in the way your own personality and traits love someone"
}

// playerRelationWords (2.0.64): the level with the player, and what "confidant" means when it is.
func playerRelationWords(key string) string {
	lv := relationLevel(getRelation(key, "player"))
	if lv == "confidant" {
		return lv + " (" + confidantText() + ")"
	}
	return lv
}
