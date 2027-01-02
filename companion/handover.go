package main

// The game's own hand-over between the player and a companion (plugin/src/handover.h): the game moves both, and the very
// gun, or the very thing in the hand, goes from one to the other. ViceNet's records follow it. The Companion menu uses it
// (companionmenu.go), and so does what is handed over in talk (AcceptItemFromPlayer, GiveItemToPlayer: handovertalk.go);
// justHanded keeps the two from moving something twice.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	sameGunWhy    = "the same gun is carried already"
	sameGunYouWhy = "you already carry the same gun"
	onlyPistolWhy = "it is the only pistol" // the game never hands over the only short gun someone has
	gameSaysNo    = "the game says it can't be done now"
	handBusyWhy   = "another hand-over is under way"
)

// gameHandover: give: from the player to them. what: "gun" (which one: drawn first when it is put away) or "item".
// said: the words for the thing in talk, for one without a known name.
func gameHandover(n NPC, give bool, what string, guns []uint32, said string) error {
	dir := "take"
	if give {
		dir = "give"
	}
	arg := make([]string, len(guns))
	for i, h := range guns {
		arg[i] = strconv.FormatUint(uint64(h), 10)
	}
	req, ch := newReq()
	sendCmd("PHAND", req, n.ID, dir, what, strings.Join(arg, ","))
	b, err := awaitReply(req, ch, 20*time.Second) // the draw 3 s, the asking 1 s (again for a while), the hand-over 6 s
	if err != nil {
		return err
	}
	var r struct {
		OK    bool   `json:"ok"`
		Why   string `json:"why"`
		Hash  int64  `json:"hash"`
		Parts string `json:"parts"`
		Item  uint32 `json:"item"`
	}
	if json.Unmarshal(b, &r) != nil {
		return errors.New("bad answer from the game")
	}
	name := weaponName(uint32(r.Hash))
	if !r.OK {
		if r.Why == sameGunWhy && !give {
			r.Why = sameGunYouWhy
		}
		if name != "" && (r.Why == sameGunWhy || r.Why == sameGunYouWhy || r.Why == gameSaysNo || r.Why == onlyPistolWhy) {
			r.Why += ": " + name
		}
		return errors.New(r.Why)
	}
	if what == "gun" {
		gunMoved(n, uint32(r.Hash), give, r.Parts)
		gn := firstNonEmpty(name, "a gun")
		if give { // (2.2.26) for triggers
			emitEvent("gun_given", map[string]any{"gun": gn}, "player", n.ID, EmitOpts{Text: playerName() + " handed " + n.Name + " " + itemWithKind(gn), ShortLived: true, Importance: 3})
		} else {
			emitEvent("gun_received", map[string]any{"gun": gn}, n.ID, "player", EmitOpts{Text: n.Name + " handed " + playerName() + " " + itemWithKind(gn), ShortLived: true, Importance: 3})
		}
	} else {
		name = handThingName(r.Item)
		if name == "" && !handAnyRe.MatchString(said) {
			name = strings.TrimSpace(said)
		}
		itemMoved(n, name, give)
		if give { // (2.2.26) for triggers; via_menu false: chosen in talk (2.2.31: talk goes the game's way too)
			emitEvent("item_handed", map[string]any{"item": firstNonEmpty(name, "something"), "via_menu": said == ""}, "player", n.ID, EmitOpts{Text: playerName() + " handed " + n.Name + " " + itemWithKind(firstNonEmpty(name, "something")), ShortLived: true, Importance: 2})
		}
		if give && foodName(r.Item) != "" {
			sendCmd("PHEAT", n.ID) // they bite or sip by themselves, but would never finish it: the plugin ends it (handeditems.h)
		}
	}
	docWrite("action", fmt.Sprintf("the game's hand-over with %s: %s %s %s", n.Name, dir, what, name))
	return nil
}

// ---- not twice: the menu and what is said in talk

type handedGun struct {
	give bool
	h    uint32
	at   time.Time
}

var handedLast = map[string]handedGun{} // by person, under cmMu

const handedFor = 45 * time.Second

func noteHanded(key string, h uint32, give bool) {
	cmMu.Lock()
	handedLast[key] = handedGun{give, h, time.Now()}
	cmMu.Unlock()
}

// justHanded: the gun the player gave them (give) or took from them with the menu a moment ago, 0 for none. "Here, take it"
// said right after it is about that gun, not about another one.
func justHanded(key string, give bool) uint32 {
	cmMu.Lock()
	defer cmMu.Unlock()
	if l, ok := handedLast[key]; ok && l.give == give && time.Since(l.at) < handedFor {
		return l.h
	}
	return 0
}

// sameHandover: is what is handed over in talk the gun the menu has just moved? It is when that very gun is named, or no gun
// is, and (from the player) no other one is held out.
func sameHandover(key, item string, give bool, inHand uint32) bool {
	h := justHanded(key, give)
	if h == 0 {
		return false
	}
	if name := weaponName(h); name != "" && gunNamed(item, name) {
		return !give || inHand != h
	}
	return isWeaponWord(item) && !namesAGun(item) && inHand == 0
}

func namesAGun(item string) bool {
	loadRuntimeData()
	for _, name := range rtWeapons {
		if gunNamed(item, name) {
			return true
		}
	}
	return false
}

// gunMoved: the very gun is already in the other's hand, so nothing is given again here (that would make a second one):
// only who has it, and its parts, for when they come back into the world.
func gunMoved(n NPC, h uint32, give bool, parts string) {
	name := firstNonEmpty(weaponName(h), "gun")
	noteHanded(n.Key, h, give)
	if !give {
		forgetGiven(n.Key, h)
		gunGone(n.Key, name)
		addMemory(n.Key, "You handed "+playerName()+" the "+name+": you don't have it on you any more.")
		transferItem(n.ID, "player", name)
		return
	}
	setParts(n.Key, h, gunParts{Want: parts, Have: parts}) // what was on it is on it
	if n.Persistent || isCompanionNPC(n) {
		rememberGiven(n.Key, h, true)
	}
	givenMu.Lock()
	if len(given[n.Key]) == 1 { // the only one: nothing to give again to this ped (others may still be on their way)
		armedPed[n.Key] = n.ID
	}
	givenMu.Unlock()
	g, _ := metaGet(n.Key, weaponGameField) // the dashboard's weapon fields: what they have in the game
	cur, _ := g.(string)
	if !strings.Contains(strings.ToLower(cur), strings.ToLower(name)) {
		cur = strings.TrimPrefix(cur+", "+name, ", ")
	}
	_, _ = metaSet(n.Key, weaponGameField, cur, true)
	_, _ = metaSet(n.Key, weaponConfField, "yes", true)
	m := gunMemory(name)
	if t := partsText(parts); t != "" {
		m += " It came with: " + t + "."
	}
	addMemory(n.Key, m)
	updateConfig(func(c *Config) { c.PlayerItems = append(c.PlayerItems, name) }) // so the transfer finds it
	transferItem("player", n.ID, name)
}

// handThings: things for the hand that the game's food list doesn't hold
var handThings = map[uint32]string{0x3C9C3511: "Cigarette", 0xDBECA8C0: "Vape", 0x2C9435B6: "Cigar", 0xA1DE5A95: "Joint"}

func handThingName(h uint32) string { return firstNonEmpty(foodName(h), handThings[h]) }

// itemMoved: a real thing went from hand to hand: both lists, and the event everyone near who saw it keeps.
func itemMoved(n NPC, name string, give bool) {
	from, to := "player", n.ID
	if !give {
		from, to = to, from
	}
	if name == "" {
		emitEvent("item_given", map[string]any{"item": "something"}, from, to,
			EmitOpts{Text: npcName(from) + " handed " + npcName(to) + " something from their hand", ShortLived: true, Importance: 3})
		return
	}
	transferItem(from, to, name)
	if give && name != "Vape" { // food, a drink or a smoke: had on the spot, not carried for good
		time.AfterFunc(3*time.Minute, func() {
			withNPC(n.Key, func(x *NPC) {
				if i := hasItem(x.Items, name); i >= 0 {
					x.Items = append(x.Items[:i:i], x.Items[i+1:]...)
				}
			})
		})
	}
}

// ---- Give Weapon, Take Weapon: with two guns or more on the giver, a page to choose from; with one it changes hands at
// once, and so does the gun in the player's hand. The plugin says what they really have, and which one the game keeps with
// them: their only pistol.

type menuGun struct {
	Hash uint32
	Name string
	Only bool // their only pistol: the game won't hand it over
}

var menuGunsShown = map[string][]menuGun{} // under cmMu: what the page showed, per page and person

// parseMenuGuns: "1487329954:1,1574299245:0"; four at most (the fifth button is Back), what can be handed over first
func parseMenuGuns(l string) []menuGun {
	var can, keep []menuGun
	names := map[string]int{}
	for _, f := range strings.Split(l, ",") {
		h, only, _ := strings.Cut(f, ":")
		v, err := strconv.ParseUint(h, 10, 32)
		if err != nil || v == 0 {
			continue
		}
		g := menuGun{Hash: uint32(v), Name: firstNonEmpty(weaponName(uint32(v)), "Gun"), Only: only == "1"}
		if names[g.Name]++; names[g.Name] > 1 {
			g.Name += " " + strconv.Itoa(names[g.Name])
		}
		if g.Only {
			keep = append(keep, g)
		} else {
			can = append(can, g)
		}
	}
	if can = append(can, keep...); len(can) > 4 {
		can = can[:4]
	}
	return can
}

// gunsOn: id "player" = the player's
func gunsOn(id string) ([]menuGun, error) {
	req, ch := newReq()
	sendCmd("PGUNS", req, id)
	b, err := awaitReply(req, ch, time.Second) // the plugin keeps the menu for 1.5 s
	if err != nil {
		return nil, err
	}
	var r struct{ Guns string }
	if json.Unmarshal(b, &r) != nil {
		return nil, errors.New("bad answer from the game")
	}
	return parseMenuGuns(r.Guns), nil
}

func menuGunsPage(l []menuGun) []string {
	p := make([]string, 5)
	for i, g := range l {
		p[i] = g.Name
	}
	p[4] = menuBack
	return p
}

func menuGuns(id, page string) {
	docWrite("ui", "Companion menu on "+shortName(id)+": "+page)
	who, held := id, uint32(0)
	if page == menuGive {
		who, held = "player", gunInHand(currentWorld())
	}
	l, err := gunsOn(who)
	for _, g := range l {
		if g.Hash == held {
			l = []menuGun{g} // the one in the player's hand is the one meant
			break
		}
	}
	if len(l) > 1 {
		cmMu.Lock()
		menuGunsShown[page+id] = l
		cmMu.Unlock()
		sendCmd("PMPAGE", id, page, strings.Join(menuGunsPage(l), "|"))
		return
	}
	sendCmd("PMPAGE", id, "", "")
	n := npcSnapshot(id)
	if s := currentWorld(); s == nil || n.Key == "" || !isCompanionNow(s, id) {
		return
	}
	switch {
	case err != nil:
		menuSay(n, err.Error())
	case len(l) == 0:
		menuMoveGun(n, page, menuGun{})
	default:
		menuMoveGun(n, page, l[0])
	}
}

func menuGunPicked(id, page, name string) menuGun {
	cmMu.Lock()
	defer cmMu.Unlock()
	for _, g := range menuGunsShown[page+id] {
		if g.Name == name {
			return g
		}
	}
	return menuGun{}
}

func menuMoveGun(n NPC, page string, g menuGun) {
	switch {
	case g.Hash == 0 && page == menuGive:
		menuSay(n, "you have no gun")
	case g.Hash == 0:
		menuSay(n, "they have no gun")
	case g.Only:
		menuSay(n, onlyPistolWhy+": "+g.Name)
	default:
		s := currentWorld()
		give := page == menuGive
		if menuInCar(s, n.ID) { // (2.5.8) no hand-over animation in a seat: straight from one loadout to the other
			gunDirect(n, give, g)
			return
		}
		err := gameHandover(n, give, "gun", []uint32{g.Hash}, "")
		if err == nil {
			return
		}
		if gunDirectAfter(err.Error()) && menuFighting(s, n.ID) {
			// (2.5.8) in a fight the game's hand-over can be refused: the gun still changes hands, the older way
			docWrite("action", "the game's hand-over with "+n.Name+" in a fight: "+err.Error()+"; done the older way")
			gunDirect(n, give, g)
			return
		}
		menuSay(n, err.Error())
	}
}

// gunDirect (2.5.8): a gun straight out of one loadout into the other, by ViceNet.asi's drop_weapon (the game's own
// remove, by the gun's id) and the give into the receiver's inventory that follows it (weaponHanded / givewpn), as
// when it is said in talk and they can't reach each other. Works in a car and in a fight; no animation.
func gunDirect(n NPC, give bool, g menuGun) {
	h := strconv.FormatUint(uint64(g.Hash), 10)
	if give {
		pendingWeapon("player", n.ID, g.Name)
		act("drop_weapon", n, "", "player:"+h)
	} else {
		pendingWeapon(n.ID, "player", g.Name)
		act("drop_weapon", n, "", h)
	}
	docWrite("action", fmt.Sprintf("%s's gun, straight across (no hand-over animation): %s %s", n.Name, map[bool]string{true: "give", false: "take"}[give], g.Name))
}

// gunDirectAfter: the game's hand-over failed in a way the straight move doesn't share (not: no gun, the same gun
// carried already, the only pistol, another hand-over going on).
func gunDirectAfter(why string) bool {
	for _, w := range []string{gameSaysNo, "it didn't change hands", "the gun didn't come out", "not in a vehicle", "too far apart"} {
		if strings.HasPrefix(why, w) {
			return true
		}
	}
	return false
}

// menuFighting: he or they are in a fight now.
func menuFighting(s *Snapshot, id string) bool {
	if s == nil {
		return false
	}
	if s.Player.Combat {
		return true
	}
	p, ok := s.ped(id)
	return ok && p.Combat
}
