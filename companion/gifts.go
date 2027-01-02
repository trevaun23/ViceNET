package main

// (2.2.59) What the player handed out or bought for people, known to everyone who was there: Kim got her drink
// first, then said "Where's mine?" when Vy got hers, because nothing in her prompt said she'd had one. And people
// asked "why are you buying me a drink?" instead of taking it as what it is. Now each person near knows who got
// what from the player in the last 15 minutes (themselves first), and that a gift or a round is a courtesy: they
// enjoy it (or honestly don't), thank or tease, and make their own guess at why from what happened before.

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

type giftRec struct {
	To, ToName, Item, How string // How: handed | bought
	At                    time.Time
}

var (
	giftMu     sync.Mutex
	giftLog    []giftRec
	giftBuyAt  time.Time // the player's last food or drinks purchase
	giftBuyAt2 string
)

const giftMemory = 15 * time.Minute

func noteGift(toKey, toName, item, how string) {
	if toKey == "" {
		return
	}
	giftMu.Lock()
	defer giftMu.Unlock()
	keep := giftLog[:0]
	for _, g := range giftLog {
		if time.Since(g.At) < giftMemory {
			keep = append(keep, g)
		}
	}
	giftLog = append(keep, giftRec{To: toKey, ToName: toName, Item: firstNonEmpty(item, "something"), How: how, At: time.Now()})
}

// giftFromEvent: the player handed someone something, or paid for food or drinks with people (a hangout's
// people, or companions within 10 m): a round for them.
func giftFromEvent(e Event) {
	switch e.Type {
	case "item_handed", "item_given":
		if e.Originator != "player" || e.Target == "" {
			return
		}
		item, _ := e.Data["item"].(string)
		key := relKey(e.Target)
		if key == "" {
			return
		}
		giftMu.Lock()
		for _, g := range giftLog { // the same hand-over reported twice (item_given and item_handed)
			if g.To == key && g.Item == firstNonEmpty(item, "something") && time.Since(g.At) < 3*time.Second {
				giftMu.Unlock()
				return
			}
		}
		bought := time.Since(giftBuyAt) < 5*time.Minute
		where := giftBuyAt2
		giftMu.Unlock()
		how := "handed"
		if bought { // bought a moment ago, then handed over: probably bought for them
			how = "bought:" + where
		}
		noteGift(key, npcName(e.Target), item, how)
	case "player_bought":
		place, _ := e.Data["place"].(string)
		if place == "" {
			return
		}
		if _, food := foodDrinkPlace(place); !food {
			return
		}
		giftMu.Lock()
		giftBuyAt, giftBuyAt2 = time.Now(), place
		giftMu.Unlock()
		s := currentWorld()
		if s == nil {
			return
		}
		for _, p := range s.Peds {
			if p.Dead || !p.Human {
				continue
			}
			key := relKey(p.ID)
			_, out := activeHangoutOf(key)
			if out || ((p.Follower || p.Guard) && s.distToPlayer(p) < 10) {
				noteGift(key, npcName(p.ID), "a round at "+place, "bought")
			}
		}
	}
}

// giftNote: what they and the people around them got from the player lately.
func giftNote(n NPC) []string {
	giftMu.Lock()
	var mine, others []string
	guns := false
	for i := len(giftLog) - 1; i >= 0; i-- {
		g := giftLog[i]
		if time.Since(g.At) >= giftMemory {
			continue
		}
		if isWeaponWord(g.Item) {
			guns = true
		}
		g.Item = itemWithKind(g.Item) // (2.5.16) "Zhang Wu Type 9" alone read as a drink
		verb := "handed you"
		if g.How == "bought" {
			verb = "paid for"
		}
		if g.To == n.Key {
			if strings.HasPrefix(g.How, "bought:") {
				mine = append(mine, fmt.Sprintf("%s bought %s at %s and handed it to you (%s): he probably got it for you", playerName(), g.Item, strings.TrimPrefix(g.How, "bought:"), ago(g.At)))
			} else if g.How == "bought" {
				mine = append(mine, fmt.Sprintf("%s %s for you (%s)", playerName(), g.Item, ago(g.At)))
			} else {
				mine = append(mine, fmt.Sprintf("%s %s %s (%s): you have it", playerName(), verb, g.Item, ago(g.At)))
			}
		} else if len(others) < 6 {
			others = append(others, fmt.Sprintf("%s got %s (%s)", g.ToName, g.Item, ago(g.At)))
		}
	}
	giftMu.Unlock()
	if len(mine)+len(others) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("[WHAT " + strings.ToUpper(playerName()) + " GAVE OUT] ")
	if len(mine) > 0 {
		b.WriteString("You: " + strings.Join(mine, "; ") + ". ")
	} else {
		b.WriteString("You haven't been given anything. ")
	}
	if len(others) > 0 {
		b.WriteString("Others: " + strings.Join(others, "; ") + ". ")
	}
	// (2.5.16) Megan Walker was handed two guns (a Zhang Wu Type 9 and a Girardi Super400) and, told only their names and
	// that "a gift, a drink or a round" is a courtesy whose reason is "your own guess", took them for drinks ("thought
	// you were openin' a bar") and made up the occasion ("after we boosted that jewelry van")
	b.WriteString("A gift, a drink or a round from " + playerName() + " is a courtesy: enjoy it (or honestly don't), thank him or tease him. ")
	if guns {
		b.WriteString("A gun he gave you is a gun (to carry, for protection or the work), never a drink or a bottle. ")
	}
	b.WriteString("Why he gave it: only what you saw and remember says; if nothing does, you don't know, so never make up an occasion for it (a job, a heist, a party, a night out that isn't in your memories). Don't ask him why. Never say you didn't get one when you did.")
	return []string{b.String()}
}

// foodDrinkPlace: a place that sells food or drinks (the game's map categories), and its category.
func foodDrinkPlace(name string) (string, bool) {
	for _, p := range places {
		if strings.EqualFold(p.Name, name) {
			if c := foodDrinkCat(p); c != "" {
				return c, true
			}
			return "", false
		}
	}
	return "", false
}

// itemWithKind (2.5.16): an item by what it is when its name doesn't say so: the game's weapon names ("Zhang Wu Type 9",
// "Girardi Super400") read as drinks or brands to the AI. "a gun, the Zhang Wu Type 9"; a name that already says what it
// is ("a pistol", "my gun") stays as it is.
func itemWithKind(item string) string {
	if item == "" || weaponWordRe.MatchString(item) || !isWeaponWord(item) {
		return item
	}
	return "a gun, the " + item
}
