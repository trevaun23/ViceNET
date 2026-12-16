package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Items and money.
//
// What the game allows: an NPC's carried cash is readable and writable (GET/SET_PED_MONEY, a small field);
// a hat or glasses can be knocked off (KNOCK_OFF_PED_PROP, unconfirmed in GTA VI); the player's wallet and
// BuckMe balance can only be changed through the game's internal inventory functions (Kerosene's wallet code,
// build 1.0.2.1 only), and other NPCs' inventories can't be listed. So ViceNet keeps its own inventory for
// each NPC (what they carry, shown to the AI) and a ledger of money and items passed around; the real
// effects are applied where the game allows them.

var itemPool = []string{"phone", "wallet", "keys", "sunglasses", "pack of cigarettes", "lighter", "vape pen", "chewing gum",
	"earbuds", "bottle of water", "energy drink", "lottery ticket", "bus pass", "lip balm", "pocket knife", "crumpled receipt",
	"club flyer", "hand sanitizer", "protein bar", "loose change", "baseball cap", "gold chain", "sunscreen", "car keys", "rosary",
	"bag of chips", "tablet", "dog leash", "parking ticket", "coupon book"}

func startingItems(key string, n *NPC) []string {
	r := seeded(key, "items")
	k := 3 + int(r%3)
	var out []string
	seen := map[string]bool{}
	if n.Police {
		out = append(out, "police radio", "handcuffs", "badge")
		k = 1
	}
	for i := 0; len(out) < k+len(seen)*0 && i < 20; i++ {
		it := itemPool[seeded(key, fmt.Sprint("item", i))%uint32(len(itemPool))]
		if !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
		if len(seen) >= k {
			break
		}
	}
	return out
}

func hasItem(list []string, item string) int {
	item = strings.ToLower(strings.TrimSpace(item))
	for i, it := range list {
		l := strings.ToLower(it)
		if l == item || strings.Contains(l, item) || strings.Contains(item, l) {
			return i
		}
	}
	return -1
}

// transferItem moves an item between "player" and NPC ids (or NPC to NPC). Returns what happened.
func transferItem(from, to, item string) string {
	item = strings.TrimSpace(item)
	if item == "" {
		return ""
	}
	took := item
	// Take it from the giver (an untracked item is fine: ViceNet can't see everything the player has).
	if from == "player" {
		var tracked bool
		updateConfig(func(c *Config) {
			if i := hasItem(c.PlayerItems, item); i >= 0 {
				took = c.PlayerItems[i]
				c.PlayerItems = append(c.PlayerItems[:i], c.PlayerItems[i+1:]...)
				tracked = true
			}
		})
		if !tracked {
			took = item
		}
	} else {
		withNPC(from, func(n *NPC) {
			if i := hasItem(n.Items, item); i >= 0 {
				took = n.Items[i]
				n.Items = append(n.Items[:i], n.Items[i+1:]...)
			}
		})
	}
	if to == "player" {
		updateConfig(func(c *Config) { c.PlayerItems = append(c.PlayerItems, took) })
	} else {
		withNPC(to, func(n *NPC) { n.Items = append(n.Items, took) })
	}
	msg := fmt.Sprintf("%s gave %s to %s", npcName(from), took, npcName(to))
	publish("item", "", msg, map[string]string{"from": from, "to": to, "item": took})
	docDialogue("[item] " + msg)
	emitEvent("item_given", map[string]any{"item": took}, from, to, EmitOpts{Text: msg, ShortLived: true, Importance: 3})
	return msg
}

// buck: the player sends an NPC money on BuckMe (ledger + the NPC's carried cash in game, where possible).
func buck(npcID string, amount int) string {
	if amount <= 0 {
		return ""
	}
	withNPC(npcID, func(n *NPC) { n.Bucked += amount })
	sendCmd("ACT", "add_money", npcID, noID, strconv.Itoa(amount))
	msg := fmt.Sprintf("%s bucked %s $%d", playerName(), npcName(npcID), amount)
	publish("money", "", msg, nil)
	docDialogue("[money] " + msg)
	uiToast(fmt.Sprintf("You Bucked %s $%s.", npcName(npcID), commas(amount)))
	addMemory(npcID, fmt.Sprintf("%s sent you $%d on BuckMe", playerName(), amount))
	emitEvent("money_sent", map[string]any{"amount": amount}, "player", npcID, EmitOpts{Text: msg, ShortLived: true, Importance: 3})
	return msg
}

// npcBucksPlayer: an NPC sends the player money (ledger; the player's real wallet isn't changed in 1.1).
func npcBucksPlayer(npcID string, amount int) string {
	if amount <= 0 {
		return ""
	}
	withNPC(npcID, func(n *NPC) { n.Bucked -= amount })
	sendCmd("ACT", "add_money", npcID, noID, strconv.Itoa(-amount))
	msg := fmt.Sprintf("%s bucked %s $%d", npcName(npcID), playerName(), amount)
	publish("money", "", msg, nil)
	docDialogue("[money] " + msg)
	if C().GameNotices {
		feedNotice(npcID, npcName(npcID), "Bucked You $"+commas(amount), "buck")
	} else {
		notify(fmt.Sprintf("BuckMe: %s sent you $%d", npcName(npcID), amount))
	}
	emitEvent("money_sent", map[string]any{"amount": amount}, npcID, "player", EmitOpts{Text: msg, ShortLived: true, Importance: 3})
	return msg
}

// parseCommand: "/buck 50", "/give sunglasses" typed in the text box. Returns the line the NPC hears
// instead (so they react), or "" if it wasn't a command.
func parseCommand(npcID, text string) (string, bool) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "/") {
		return "", false
	}
	f := strings.Fields(t)
	switch strings.ToLower(f[0]) {
	case "/buck", "/pay":
		if len(f) < 2 {
			return "", true
		}
		amt, _ := strconv.Atoi(strings.TrimPrefix(f[1], "$"))
		if amt <= 0 {
			return "", true
		}
		buck(npcID, amt)
		return fmt.Sprintf("(%s just sent you $%d on BuckMe.)", playerName(), amt), true
	case "/give":
		if len(f) < 2 {
			return "", true
		}
		item := strings.Join(f[1:], " ")
		transferItem("player", npcID, item)
		addMemory(npcID, fmt.Sprintf("%s gave you their %s", playerName(), item))
		uiToast(fmt.Sprintf("You gave %s your %s", npcName(npcID), item))
		return fmt.Sprintf("(%s hands you their %s.)", playerName(), item), true
	}
	return "", false
}

var _ = time.Now

// commas: 1000 -> "1,000".
func commas(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

// ---------------------------------------------------------------- real weapons (1.15)

var weaponWordRe = regexp.MustCompile(`(?i)\b(gun|pistol|revolver|rifle|shotgun|smg|uzi|glock|piece|strap|heater|nine|9mm|ak|ar-?15|carbine|knife|machete|bat|weapon|firearm)\b`)

// isWeaponWord (2.1.3: also the game's own weapon names, "Kozlov KZ-59").
func isWeaponWord(s string) bool {
	if weaponWordRe.MatchString(s) {
		return true
	}
	re := gameWeaponNameRe()
	return re != nil && re.MatchString(s)
}

type weaponHandoff struct {
	from, to, said string
	at             time.Time
}

var (
	weapMu   sync.Mutex
	weapWait []weaponHandoff
)

func pendingWeapon(from, to, said string) {
	weapMu.Lock()
	weapWait = append(weapWait, weaponHandoff{from, to, said, time.Now()})
	weapMu.Unlock()
}

// weaponHanded: ViceNet.asi took the weapon from the giver's hands ({"t":"weapon"}): it goes on the ledger
// under its real name. The game can't put a gun into someone else's loadout from a plugin yet, so the
// receiver has it on ViceNet's ledger (an NPC can say they have it; the player's wheel doesn't change).
func weaponHanded(from string, hash uint32, ok bool) {
	weapMu.Lock()
	var h weaponHandoff
	for i, w := range weapWait {
		if (w.from == from || (from != "player" && w.from != "player")) && time.Since(w.at) < 10*time.Second {
			h = w
			weapWait = append(weapWait[:i], weapWait[i+1:]...)
			break
		}
	}
	weapMu.Unlock()
	if h.to == "" {
		return
	}
	name := weaponName(hash)
	if name == "" || isUnarmedHash(hash) {
		name = h.said
	}
	real := false
	if ok && h.from == "player" && h.to != "player" {
		real = giveRealWeapon(h.to, hash) // (2.1.3) into their own game inventory; confirmed ~6 s later
	}
	if ok && h.from != "player" && h.to == "player" {
		if k := npcSnapshot(h.from).Key; k != "" {
			forgetGiven(k, hash) // (2.1.3) given back: not theirs to get back on the next spawn
		}
	}
	if !ok {
		// (2.0.10) a ledger hand-off only: the game offers plugins no safe way to move a real gun between people
		publish("item", "", "Handed over on ViceNet's ledger: "+name+" (the game can't arm them with it, and you keep yours in the game)", nil)
	}
	if h.from == "player" {
		updateConfig(func(c *Config) { c.PlayerItems = append(c.PlayerItems, name) }) // so the transfer finds it
	}
	if h.to != "player" && !real {
		addMemory(h.to, "You took "+name+" from "+whoName(h.from)+" and keep it tucked away; you can't actually draw or fire it.")
	}
	transferItem(h.from, h.to, name)
}
