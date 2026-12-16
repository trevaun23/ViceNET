package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Paired animations (2.0.21), after the Paired Anim Player mod (github.com/viper-mods/mod-paired-anim-player):
// two people line up face to face (one is moved in front of the other: forward/side offset and a heading turn) and
// each plays their half of a two-person animation on the same frame, through the game's PLAY_ENTITY_SCRIPTED_ANIM
// (the argument block that mod verified for this build). ViceNet does this itself: the mod is not needed.
//
// The list is on the Settings page, one per line: name | dict A | clip A | dict B | clip B | forward m | side m |
// heading° | loop 0/1 | ms. A is the one who starts it, B the other (the player in PairedAnimWithPlayer). Only the
// lines whose animation dictionaries this game actually has are offered (checked in the game at start).
// The Paired Anim Player mod is the way to find and test new pairs: what works there, add here.

// (2.1.16) the GTA VI 1.0.2.1 catalog from RageMC's PR #3 (tools/gta6_1021_paired_anims.txt, decoded from the game's
// anim.rpf): 32 two-person and social animations, dictionaries and clips as 0x hashes. The 2.0.21 list (GTA V
// dictionary names) is kept as oldPairedAnims, only to recognise an unchanged list when updating.
const defaultPairedAnims = `# GTA VI 1.0.2.1 catalog (RageMC, ViceNet PR #3). name | dict A | clip A | dict B | clip B | forward m | side m | heading | loop | ms
hug | 0x2534f4cb | 0x0f70aa24 | 0x2534f4cb | 0x49586478 | 0.65 | 0 | 180 | 0 | 4533
sidehug | 0x65d46c10 | 0xabb1be67 | 0x65d46c10 | 0x9f257afb | 0.65 | 0 | 0 | 0 | 4333
arm around | 0x2534f4cb | 0x728fdc11 | 0x2534f4cb | 0xcd971e5e | 0.65 | 0 | 0 | 0 | 4533
kiss | 0x2534f4cb | 0x7fe29201 | 0x2534f4cb | 0x459f350e | 0.60 | 0 | 180 | 0 | 4533
slap | 0xc59f8ec2 | 0x3f3cd86f | 0xc59f8ec2 | 0xf350115d | 0.95 | 0 | 180 | 0 | 1667
headbutt | 0x07375895 | 0x94f7e7f7 | 0x07375895 | 0x5780aa31 | 0.95 | 0 | 180 | 0 | 2333
chestbump | 0x9e4b173b | 0xc6725852 | 0x9e4b173b | 0x4eef1d9b | 0.95 | 0 | 180 | 0 | 3500
flex | 0x51cce27b | 0x008efd09 | 0x51cce27b | 0x4f479051 | 1.20 | 0 | 180 | 0 | 2533
pose | 0x65d46c10 | 0x32a9e14b | 0x65d46c10 | 0xd593a781 | 1.00 | 0 | 0 | 0 | 3400
staredown | 0x2534f4cb | 0x1007524d | 0x2534f4cb | 0x6b8f2977 | 1.00 | 0 | 180 | 0 | 4500
flip off | 0x65d46c10 | 0xaaa8d181 | 0x65d46c10 | 0xd174fc16 | 1.40 | 0 | 180 | 0 | 3400
handshake | 0x0121b1a3 | 0x2446f1b3 | 0x0121b1a3 | 0x2446f1b3 | 1.10 | 0 | 180 | 0 | 3000
thumbs up | 0x2534f4cb | 0x8c471d5b | 0x2534f4cb | 0x8c471d5b | 1.40 | 0 | 180 | 0 | 1700
peace sign | 0x2534f4cb | 0x6cf52f91 | 0x2534f4cb | 0x6cf52f91 | 1.40 | 0 | 180 | 0 | 1700
heart hands | 0x2534f4cb | 0xc19a24e5 | 0x2534f4cb | 0xc19a24e5 | 1.40 | 0 | 180 | 0 | 1700
hang ten | 0x2534f4cb | 0x24176d84 | 0x2534f4cb | 0x24176d84 | 1.40 | 0 | 180 | 0 | 1700
call me | 0x2534f4cb | 0x21814280 | 0x2534f4cb | 0x21814280 | 1.40 | 0 | 180 | 0 | 1700
wave | 0x6f5ae843 | 0xcd852836 | 0x6f5ae843 | 0xcd852836 | 1.60 | 0 | 180 | 0 | 2567
dance | 0x13dbdfb6 | 0xe2e47ff9 | 0x13dbdfb6 | 0xe2e47ff9 | 1.50 | 0 | 180 | 0 | 4867
cheer | 0x90a9c8c9 | 0x23c53301 | 0x90a9c8c9 | 0x23c53301 | 1.50 | 0 | 180 | 0 | 3133
laugh | 0x6a4221f8 | 0x1c261747 | 0x6a4221f8 | 0x1c261747 | 1.40 | 0 | 180 | 0 | 2000
flirt | 0x00bf847a | 0x7ffa8a3d | 0x00bf847a | 0x7ffa8a3d | 1.30 | 0 | 180 | 0 | 3283
shrug | 0x85205e2a | 0x228ab117 | 0x85205e2a | 0x228ab117 | 1.40 | 0 | 180 | 0 | 1667
cry | 0x5e28e226 | 0x6cb353cb | 0x5e28e226 | 0x6cb353cb | 1.40 | 0 | 180 | 0 | 4367
drink | 0x007d844d | 0x888d3326 | 0x007d844d | 0x888d3326 | 1.40 | 0 | 180 | 0 | 3400
smoke | 0x8dff3e68 | 0x6826b5a4 | 0x8dff3e68 | 0x6826b5a4 | 1.40 | 0 | 180 | 0 | 3417
greet | 0x0121b1a3 | 0x2446f1b3 | 0x0121b1a3 | 0x2446f1b3 | 1.50 | 0 | 180 | 0 | 3000
calm down | 0x019f87c0 | 0xcfddbd84 | 0x019f87c0 | 0xcfddbd84 | 1.50 | 0 | 180 | 0 | 3900
dismiss | 0x0121b1a3 | 0x678ca090 | 0x0121b1a3 | 0x678ca090 | 1.50 | 0 | 180 | 0 | 3800
agree | 0x045baf05 | 0x7004e34e | 0x045baf05 | 0x7004e34e | 1.50 | 0 | 180 | 0 | 3000
disagree | 0x045baf05 | 0xd578b374 | 0x045baf05 | 0xd578b374 | 1.50 | 0 | 180 | 0 | 4833
pushup | 0x40725f4d | 0x767f3fde | 0x40725f4d | 0x767f3fde | 1.60 | 0 | 180 | 0 | 5267`

const oldPairedAnims = `hug | mp_ped_interaction | hugs_guy_a | mp_ped_interaction | hugs_guy_b | 1.0 | 0 | 180 | 0 | 0
handshake | mp_ped_interaction | handshake_guy_a | mp_ped_interaction | handshake_guy_b | 1.0 | 0 | 180 | 0 | 0
high five | mp_ped_interaction | highfive_guy_a | mp_ped_interaction | highfive_guy_b | 1.0 | 0 | 180 | 0 | 0
kiss | mp_ped_interaction | kisses_guy_a | mp_ped_interaction | kisses_guy_b | 0.9 | 0 | 180 | 0 | 0
hand something over | mp_common | givetake1_a | mp_common | givetake1_b | 1.0 | 0 | 180 | 0 | 0
headbutt | melee@unarmed@streamed_variations | plyr_takedown_front_headbutt | melee@unarmed@streamed_variations | victim_takedown_front_headbutt | 1.0 | 0 | 180 | 0 | 0
slap | melee@unarmed@streamed_variations | plyr_takedown_front_slap | melee@unarmed@streamed_variations | victim_takedown_front_slap | 1.0 | 0 | 180 | 0 | 0`

type pairedAnim struct {
	Name           string
	DictA, ClipA   string
	DictB, ClipB   string
	Fwd, Side, Hdg float64
	Loop           bool
	Ms             int
}

var (
	paMu    sync.Mutex
	paHave  = map[uint32]bool{} // dictionaries the game has
	paAsked time.Time
	paKnown bool
)

func pairedAnims() []pairedAnim {
	txt := C().PairedAnims
	if strings.TrimSpace(txt) == "" {
		txt = defaultPairedAnims
	}
	var out []pairedAnim
	for _, line := range strings.Split(txt, "\n") {
		line = pairedFromCatalogLine(line)
		f := strings.Split(line, "|")
		if len(f) < 5 || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		num := func(i int, d float64) float64 {
			if i < len(f) {
				if v, err := strconv.ParseFloat(f[i], 64); err == nil {
					return v
				}
			}
			return d
		}
		a := pairedAnim{Name: strings.ToLower(f[0]), DictA: f[1], ClipA: f[2], DictB: f[3], ClipB: f[4], Fwd: num(5, 1), Side: num(6, 0), Hdg: num(7, 180), Loop: num(8, 0) != 0, Ms: int(num(9, 0))}
		if a.DictB == "" {
			a.DictB = a.DictA
		}
		if a.Name != "" && a.DictA != "" && a.ClipA != "" && a.ClipB != "" {
			out = append(out, a)
		}
	}
	return out
}

// animHash: a name (joaat) or 0x... hash, like the Paired Anim Player's fields.
func animHash(s string) uint32 {
	if strings.HasPrefix(strings.ToLower(s), "0x") {
		v, _ := strconv.ParseUint(s[2:], 16, 32)
		return uint32(v)
	}
	return joaat(s)
}

// pairedAvailable: the pairs whose dictionaries the game has (asks the game once a while).
func pairedAvailable() []pairedAnim {
	all := pairedAnims()
	paMu.Lock()
	ask := time.Since(paAsked) > 90*time.Second
	if ask {
		paAsked = time.Now()
	}
	known := paKnown
	paMu.Unlock()
	if ask && gameActive() {
		var hs []string
		seen := map[uint32]bool{}
		for _, a := range all {
			for _, d := range []string{a.DictA, a.DictB} {
				if h := animHash(d); h != 0 && !seen[h] {
					seen[h] = true
					hs = append(hs, strconv.FormatUint(uint64(h), 10))
				}
			}
		}
		if len(hs) > 0 {
			sendCmd("ANIMDICTS", strings.Join(hs, ","))
		}
	}
	if !known {
		return nil
	}
	paMu.Lock()
	defer paMu.Unlock()
	var out []pairedAnim
	for _, a := range all {
		if paHave[animHash(a.DictA)] && paHave[animHash(a.DictB)] {
			out = append(out, a)
		}
	}
	return out
}

func onAnimDicts(line []byte) {
	var r struct {
		Have []uint32 `json:"have"`
	}
	if json.Unmarshal(line, &r) != nil {
		return
	}
	paMu.Lock()
	for _, h := range r.Have {
		paHave[h] = true
	}
	first := !paKnown
	paKnown = true
	paMu.Unlock()
	// the AI is offered only the ones this game has
	if names := pairedNames(); names != "" {
		for _, d := range actionDefs {
			switch d.Name {
			case "PairedAnimWithPlayer":
				d.Params = `{"anim": "one of: ` + names + `"}`
			case "PairedAnimWithPerson":
				d.Params = `{"anim": "one of: ` + names + `", "target": "who, someone right next to you (not the player)"}`
			}
		}
	}
	if first {
		var names []string
		for _, a := range pairedAvailable() {
			names = append(names, a.Name)
		}
		logf("paired animations this game has: %s", strings.Join(names, ", "))
	}
}

func pairedNames() string {
	var n []string
	for _, a := range pairedAvailable() {
		n = append(n, a.Name)
	}
	return strings.Join(n, ", ")
}

func findPaired(name string) (pairedAnim, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	av := pairedAvailable()
	for _, a := range av {
		if a.Name == name {
			return a, true
		}
	}
	for _, a := range av {
		if name != "" && (strings.Contains(a.Name, name) || strings.Contains(name, a.Name)) {
			return a, true
		}
	}
	return pairedAnim{}, false
}

// playPaired: mover is lined up in front of anchor; mover plays the A half (they start it), anchor the B half.
func playPaired(a pairedAnim, anchor, mover string) error {
	req, ch := newReq()
	loop := "0"
	if a.Loop {
		loop = "1"
	}
	sendCmd("PAIR", req, anchor, mover,
		strconv.FormatUint(uint64(animHash(a.DictB)), 10), strconv.FormatUint(uint64(animHash(a.ClipB)), 10),
		strconv.FormatUint(uint64(animHash(a.DictA)), 10), strconv.FormatUint(uint64(animHash(a.ClipA)), 10),
		strconv.Itoa(int(a.Fwd*100)), strconv.Itoa(int(a.Side*100)), strconv.Itoa(int(a.Hdg)), loop, strconv.Itoa(a.Ms))
	b, err := awaitReply(req, ch, 5*time.Second)
	if err != nil {
		return err
	}
	var r struct {
		OK  bool   `json:"ok"`
		Why string `json:"why"`
	}
	_ = json.Unmarshal(b, &r)
	if !r.OK {
		return fmt.Errorf("%s", r.Why)
	}
	return nil
}

func pairedActions() []*ActionDef {
	return []*ActionDef{
		{Name: "PairedAnimWithPlayer", Category: "Gestures", DefaultOn: true, Params: `{"anim": "which one (the list in the description)"}`,
			Description: "Do a two-person animation with the player, face to face: a hug, a handshake, a high five, a kiss, handing something over, a slap or a headbutt (only the ones this game has). You step up to them and you both do it.",
			Effect:      "both play the paired animation, lined up face to face", When: "on foot, right next to the player",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !s.Player.Veh && !p.Combat },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				a, ok := findPaired(prm["anim"])
				me, here := s.ped(n.ID)
				if !ok || !here || s.distToPlayer(me) > 4 {
					return ""
				}
				if err := playPaired(a, "player", n.ID); err != nil {
					docWrite("paired", a.Name+" with the player failed: "+err.Error())
					return ""
				}
				return n.Name + ": " + a.Name
			}},
		{Name: "PairedAnimWithPerson", Category: "Gestures", DefaultOn: true, Params: `{"anim": "which one (the list in the description)", "target": "who, someone right next to you (not the player)"}`,
			Description: "Do a two-person animation with someone else nearby (not the player): a hug, a handshake, a high five, a kiss, handing something over, a slap or a headbutt (only the ones this game has).",
			Effect:      "both play the paired animation, lined up face to face", When: "on foot, next to that person",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Combat },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				a, ok := findPaired(prm["anim"])
				if !ok {
					return ""
				}
				t, ok := findPedByDescription(s, n.ID, strings.ToLower(prm["target"]))
				if !ok || t.ID == n.ID || t.Veh || t.Dead {
					return ""
				}
				me, _ := s.ped(n.ID)
				if dx, dy := me.X-t.X, me.Y-t.Y; dx*dx+dy*dy > 16 {
					return ""
				}
				if err := playPaired(a, t.ID, n.ID); err != nil {
					docWrite("paired", a.Name+" failed: "+err.Error())
					return ""
				}
				return n.Name + " and " + npcName(t.ID) + ": " + a.Name
			}},
	}
}

func init() { actionDefs = append(actionDefs, pairedActions()...) }

// --- visitors take an ordinary car's place in the traffic -----------------------------------------------------

type takenCar struct {
	X, Y, Z, H, Sp float64
	MK             string
}

// takeTrafficCar (2.0.21): asks the game for an ordinary traffic car out of sight, min-max metres away; it is taken
// out of the world and its spot (position, heading, speed) comes back for the visitor's own car.
func takeTrafficCar(minD, maxD float64) (takenCar, bool) {
	req, ch := newReq()
	sendCmd("TAKECAR", req, fmt.Sprintf("%.0f", minD), fmt.Sprintf("%.0f", maxD), "1")
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return takenCar{}, false
	}
	var r struct {
		Cars []struct {
			X, Y, Z, H, Sp float64
			MK             string `json:"mk"`
		} `json:"cars"`
	}
	if json.Unmarshal(b, &r) != nil || len(r.Cars) == 0 {
		return takenCar{}, false
	}
	c := r.Cars[0]
	return takenCar{X: c.X, Y: c.Y, Z: c.Z, H: c.H, Sp: c.Sp, MK: c.MK}, true
}

// pairedFromCatalogLine (2.1.16): a line in the format of tools/gta6_1021_paired_anims.txt
// ("name = dict, clip A, clip B, ms, distance m, heading") turned into ViceNet's own format, so that file can be
// pasted into Settings as it is. Any other line comes back unchanged.
func pairedFromCatalogLine(line string) string {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") || strings.Contains(t, "|") {
		return line
	}
	name, rest, ok := strings.Cut(t, "=")
	if !ok {
		return line
	}
	f := strings.Split(rest, ",")
	if len(f) < 6 {
		return line
	}
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	return fmt.Sprintf("%s | %s | %s | %s | %s | %s | 0 | %s | 0 | %s", strings.TrimSpace(name), f[0], f[1], f[0], f[2], f[4], f[5], f[3])
}

// mergePairedCatalog (2.1.16): the catalog added to a list you changed yourself (entries whose name is already
// there are left as you have them).
func mergePairedCatalog(cur string) string {
	have := map[string]bool{}
	for _, line := range strings.Split(cur, "\n") {
		line = pairedFromCatalogLine(line)
		if f := strings.Split(line, "|"); len(f) >= 5 && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			have[strings.ToLower(strings.TrimSpace(f[0]))] = true
		}
	}
	var add []string
	for _, line := range strings.Split(defaultPairedAnims, "\n") {
		f := strings.Split(line, "|")
		if strings.HasPrefix(strings.TrimSpace(line), "#") || len(f) < 5 || !have[strings.ToLower(strings.TrimSpace(f[0]))] {
			add = append(add, line)
		}
	}
	return strings.TrimRight(cur, "\n") + "\n" + strings.Join(add, "\n")
}

// webPairedCatalog (2.1.16): Settings > Two-person animations: put in the GTA VI 1.0.2.1 catalog (replace the list,
// or add what's missing to yours).
func webPairedCatalog(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/fw/pairedanims/catalog", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Replace bool `json:"replace"`
		}
		_ = readJSON(r, &in)
		updateConfig(func(c *Config) {
			if in.Replace || strings.TrimSpace(c.PairedAnims) == "" {
				c.PairedAnims = defaultPairedAnims
			} else {
				c.PairedAnims = mergePairedCatalog(c.PairedAnims)
			}
		})
		paMu.Lock()
		paAsked = time.Time{} // the game is asked again which dictionaries it has
		paMu.Unlock()
		ok(w, map[string]any{"paired_anims": C().PairedAnims, "count": len(pairedAnims())})
	})
}
