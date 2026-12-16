package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// (2.1.3) Real guns for companions and NPCs. When the player hands someone their gun, it leaves the player's
// inventory (as before) and ViceNet.asi puts it into the receiver's own game inventory with the game's
// give-item task ("givewpn", see vicenet.cpp giveQueue). About 6 s after the hand-over the game is asked whether
// they really have it (HAS_PED_GOT_WEAPON); only then do they (and the dashboard's weapon fields) count it as
// theirs. A persistent person keeps it: given_weapons.json in the save chain, given back whenever they're
// spawned again. If the give doesn't work (another game build, no script program to make the task from), the
// hand-over stays on ViceNet's ledger as before.

// ---------------------------------------------------------------- weapon names

var (
	gameWeaponOnce sync.Once
	gameWeaponRe   *regexp.Regexp
)

// gameWeaponNameRe: the game's own weapon names ("Kozlov KZ-59", "Duke 556"...), whole words, any case.
func gameWeaponNameRe() *regexp.Regexp {
	gameWeaponOnce.Do(func() {
		loadRuntimeData()
		var alts []string
		seen := map[string]bool{}
		for _, n := range rtWeapons {
			l := strings.ToLower(strings.TrimSpace(n))
			if len([]rune(l)) < 4 || seen[l] || l == "desarmado" || l == "unarmed" {
				continue
			}
			seen[l] = true
			alts = append(alts, regexp.QuoteMeta(l))
		}
		if len(alts) > 0 {
			gameWeaponRe, _ = regexp.Compile(`(?i)(^|[^\pL\pN])(` + strings.Join(alts, "|") + `)($|[^\pL\pN])`)
		}
	})
	return gameWeaponRe
}

func isUnarmedHash(h uint32) bool {
	if h == 0 {
		return true
	}
	l := strings.ToLower(weaponName(h))
	return l == "desarmado" || l == "unarmed"
}

// ---------------------------------------------------------------- given_weapons.json

var (
	givenMu  sync.Mutex
	givenDir string
	given    = map[string][]uint32{} // persistent NPC key -> weapons ViceNet put into their game inventory
)

func givenFile() string { return filepath.Join(chainDir(), "given_weapons.json") }

func givenLoadLocked() {
	if givenDir == chainDir() {
		return
	}
	givenDir = chainDir()
	given = map[string][]uint32{}
	if b, err := os.ReadFile(givenFile()); err == nil {
		_ = json.Unmarshal(b, &given)
	}
}

func givenSaveLocked() {
	_ = os.MkdirAll(chainDir(), 0o755)
	b, _ := json.MarshalIndent(given, "", "  ")
	tmp := givenFile() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, givenFile())
	}
}

func rememberGiven(key string, h uint32) {
	givenMu.Lock()
	defer givenMu.Unlock()
	givenLoadLocked()
	for _, x := range given[key] {
		if x == h {
			return
		}
	}
	given[key] = append(given[key], h)
	givenSaveLocked()
}

func forgetGiven(key string, h uint32) {
	givenMu.Lock()
	defer givenMu.Unlock()
	givenLoadLocked()
	l := given[key]
	for i, x := range l {
		if x == h {
			given[key] = append(l[:i], l[i+1:]...)
			if len(given[key]) == 0 {
				delete(given, key)
			}
			givenSaveLocked()
			return
		}
	}
}

func givenTo(key string) []uint32 {
	givenMu.Lock()
	defer givenMu.Unlock()
	givenLoadLocked()
	return append([]uint32(nil), given[key]...)
}

// rearmGiven (with every snapshot, looks every 4 s): someone with a given gun who is now a different game ped
// than the one that last got it (spawned again, a new session, a visit, met in the street) gets it again, once
// they've been around for 5 s.
var (
	armedPed    = map[string]string{}    // key -> the ped that last got their guns
	armedSeenAt = map[string]time.Time{} // key|ped -> first seen
	rearmLast   time.Time
)

func rearmGiven(s *Snapshot) {
	if s == nil || time.Since(rearmLast) < 4*time.Second {
		return
	}
	rearmLast = time.Now()
	givenMu.Lock()
	givenLoadLocked()
	if len(given) == 0 {
		givenMu.Unlock()
		return
	}
	type job struct {
		id, key string
		hs      []uint32
	}
	var jobs []job
	now := time.Now()
	for _, p := range s.Peds {
		if p.Dead || !p.Human {
			continue
		}
		nk := npcKeyFor(p.ID) // (2.1.12) cheap
		hs := given[nk]
		if nk == "" || len(hs) == 0 || armedPed[nk] == p.ID {
			continue
		}
		k := nk + "|" + p.ID
		if armedSeenAt[k].IsZero() {
			armedSeenAt[k] = now
			continue
		}
		if now.Sub(armedSeenAt[k]) < 5*time.Second {
			continue
		}
		armedPed[nk] = p.ID
		delete(armedSeenAt, k)
		jobs = append(jobs, job{p.ID, nk, append([]uint32(nil), hs...)})
	}
	givenMu.Unlock()
	for _, j := range jobs {
		for _, h := range j.hs {
			giveWait(j.id, h, j.key, false)
			sendCmd("ACT", "givewpn", j.id, noID, strconv.FormatUint(uint64(h), 10))
		}
		logf("givewpn: %s is back: their given gun(s) again", npcName(j.id))
	}
}

// forgetGivenAll: they don't have the guns they were given any more (dropped them).
func forgetGivenAll(key string) {
	givenMu.Lock()
	defer givenMu.Unlock()
	givenLoadLocked()
	if _, ok := given[key]; ok {
		delete(given, key)
		delete(armedPed, key)
		givenSaveLocked()
	}
}

// ---------------------------------------------------------------- the hand-over

type giveWaiting struct {
	key      string
	handed   time.Time
	announce bool // a hand-over from the player (a notice when it's confirmed); false: given back after a spawn
}

var (
	giveWMu sync.Mutex
	giveW   = map[string]giveWaiting{} // ent|hash
)

func giveWait(ent string, h uint32, key string, announce bool) {
	giveWMu.Lock()
	giveW[ent+"|"+strconv.FormatUint(uint64(h), 10)] = giveWaiting{key, time.Now(), announce}
	giveWMu.Unlock()
}

// giveRealWeapon: the player's gun h goes into to's game inventory (true: asked; the reply comes later).
func giveRealWeapon(to string, h uint32) bool {
	if to == "" || to == "player" || isUnarmedHash(h) || !gameConnected() {
		return false
	}
	n := npcSnapshot(to)
	giveWait(to, h, n.Key, true)
	sendCmd("ACT", "givewpn", to, noID, strconv.FormatUint(uint64(h), 10))
	return true
}

// onGiveWpn: {"t":"givewpn","id":..,"hash":..,"ok":..,"why":".."} from ViceNet.asi.
func onGiveWpn(line []byte) {
	var g struct {
		ID   string `json:"id"`
		Hash int64  `json:"hash"`
		OK   bool   `json:"ok"`
		Why  string `json:"why"`
	}
	if json.Unmarshal(line, &g) != nil {
		return
	}
	h := uint32(g.Hash)
	k := g.ID + "|" + strconv.FormatUint(uint64(h), 10)
	giveWMu.Lock()
	w, ok := giveW[k]
	delete(giveW, k)
	giveWMu.Unlock()
	if !ok {
		w = giveWaiting{key: npcSnapshot(g.ID).Key, handed: time.Now()}
	}
	name := firstNonEmpty(weaponName(h), "the gun")
	who := shortName(g.ID)
	if !g.OK {
		logf("givewpn: %s not given %s (%s): ViceNet's ledger only", who, name, g.Why)
		publish("item", who, fmt.Sprintf("%s couldn't be given the %s in the game (%s): it's on ViceNet's ledger only", who, name, g.Why), nil)
		if w.announce && w.key != "" {
			addMemory(w.key, "You took "+name+" from "+playerName()+" and keep it tucked away; you can't actually draw or fire it.")
		}
		return
	}
	go confirmGiven(g.ID, h, w)
}

// confirmGiven: about 6 s after the hand-over, does the game say they have it?
func confirmGiven(ent string, h uint32, w giveWaiting) {
	if d := 6*time.Second - time.Since(w.handed); d > 0 {
		time.Sleep(d)
	}
	name := firstNonEmpty(weaponName(h), "the gun")
	who := shortName(ent)
	req, ch := newReq()
	sendCmd("HASWPN", req, ent, strconv.FormatUint(uint64(h), 10))
	b, err := awaitReply(req, ch, 4*time.Second)
	var out struct {
		OK   bool     `json:"ok"`
		Have []uint64 `json:"have"`
	}
	if err != nil || json.Unmarshal(b, &out) != nil || !out.OK {
		logf("givewpn: %s's inventory couldn't be read to confirm the %s", who, name)
		return
	}
	has := false
	for _, x := range out.Have {
		if uint32(x) == h {
			has = true
		}
	}
	key := w.key
	if key == "" {
		key = npcSnapshot(ent).Key
	}
	if !has {
		logf("givewpn: the game says %s doesn't have the %s after all", who, name)
		publish("item", who, who+" doesn't have the "+name+" in the game after all: ViceNet's ledger only", nil)
		if w.announce && key != "" {
			addMemory(key, "You took "+name+" from "+playerName()+" and keep it tucked away; you can't actually draw or fire it.")
		}
		return
	}
	if key != "" {
		if n := npcSnapshot(key); n.Persistent || isCompanionNPC(n) {
			rememberGiven(key, h)
		}
		withNPC(key, func(x *NPC) {
			for _, it := range x.Items {
				if strings.EqualFold(it, name) {
					return
				}
			}
			x.Items = append(x.Items, name)
		})
		// the dashboard's weapon fields: what the game says they have
		g, _ := metaGet(key, weaponGameField)
		cur, _ := g.(string)
		if !strings.Contains(strings.ToLower(cur), strings.ToLower(name)) {
			cur = strings.TrimPrefix(cur+", "+name, ", ")
		}
		_, _ = metaSet(key, weaponGameField, cur, true)
		_, _ = metaSet(key, weaponConfField, "yes", true)
		if w.announce {
			addMemory(key, playerName()+" gave you their "+name+". It's really yours now: on you, loaded, you can draw it and use it.")
		}
	}
	sendCmd("ACT", "wpnammo", ent, noID, strconv.FormatUint(uint64(h), 10)) // ammo for it
	givenMu.Lock()
	if key != "" {
		armedPed[key] = ent
	}
	givenMu.Unlock()
	logf("givewpn: %s has the %s (confirmed)", who, name)
	if w.announce {
		uiNote("people", "ViceNet", who+" has your "+name+" now")
	}
}

// hasGameWeapon: the game says they have a gun on them (given by ViceNet, or read when they became a companion).
func hasGameWeapon(n NPC) bool {
	if n.Key != "" && len(givenTo(n.Key)) > 0 {
		return true
	}
	g, _ := metaGet(firstNonEmpty(n.Key, n.ID), weaponGameField)
	s, _ := g.(string)
	return strings.TrimSpace(s) != ""
}
