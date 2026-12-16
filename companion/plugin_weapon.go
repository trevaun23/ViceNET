package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Carried weapon (2.0.53): metadata weapon.carried - what someone carries on them, kept on their ViceNet record.
// Most people of the middle class and up carry something that fits on their person (a pistol or a revolver,
// sometimes a knife); fewer below that. It goes into their ViceNet inventory (Items) and their prompt says
// they have it (so they know what they can do if a fight starts).
//
// The game's own inventory: read with HAS_PED_GOT_WEAPON (ViceNet.asi's HASWPN) when someone becomes a
// companion. What the game says they really carry wins: it's written to weapon.game, and weapon.confirmed says
// whether the weapon on record is really on them. A person whose game inventory doesn't have it is told they
// don't have it on them today - they don't threaten to shoot when the game would have them punch. (2.1.3) A gun
// the player hands someone goes into their game inventory for real (weapongive.go).

const (
	weaponField     = "weapon.carried"
	weaponGameField = "weapon.game"
	weaponConfField = "weapon.confirmed" // yes | no | "" (not checked / couldn't be)
)

func init() {
	_ = metaDefine(MetaDef{Plugin: "weapon", Key: "carried", Type: "text", Default: "", ClearOnLeave: true, Init: weaponStart,
		Description: "What they carry on them (\"a pistol\", \"a revolver\", \"a pocketknife\"; empty = nothing)."})
	_ = metaDefine(MetaDef{Plugin: "weapon", Key: "game", Type: "text", ClearOnLeave: true,
		Description: "The weapons the game says they really have (read when they become a companion)."})
	_ = metaDefine(MetaDef{Plugin: "weapon", Key: "confirmed", Type: "text", ClearOnLeave: true,
		Description: "yes: the weapon on record is in their game inventory; no: it isn't; empty: not checked."})
	registerPlugin(&Plugin{
		ID: "weapon", Name: "Carried weapons", Inspired: "ViceNet",
		Description: "Each person's weapon on their ViceNet record: most middle-class and wealthier people carry a pistol or revolver (sometimes a knife), fewer below that. It's in their inventory and they know they have it if a fight starts. When someone becomes your companion, their game inventory is checked (HAS_PED_GOT_WEAPON): what the game says they carry wins. A gun you hand them goes into their game inventory for real (2.1.3).",
		Settings: []PluginSetting{
			{Key: "middle_share", Label: "Middle class and up: share who carry (%)", Type: "number", Default: 70.0, Min: 0, Max: 100, Step: 5},
			{Key: "low_share", Label: "Working class and poorer: share who carry (%)", Type: "number", Default: 20.0, Min: 0, Max: 100, Step: 5},
		},
		Context: weaponContext,
	})
}

// weaponStart: the first value for this person (under the NPC lock: no locking). Same person, same answer.
func weaponStart(n NPC) any {
	if n.Police || isAnimalModel(n.ModelName) {
		return ""
	}
	p := pluginByID("weapon")
	mid, low := 70.0, 20.0
	if p != nil {
		mid, low = p.num("middle_share"), p.num("low_share")
	}
	r := float64(seeded(n.Key, "weapon")%1000) / 10 // 0-99.9
	k := float64(seeded(n.Key, "weapon-kind") % 100)
	switch wealthOf(n, 0) {
	case "mid", "high":
		if r >= mid {
			return ""
		}
		switch {
		case k < 65:
			return "a pistol"
		case k < 85:
			return "a revolver"
		}
		return "a pocketknife"
	default:
		if r >= low {
			return ""
		}
		switch {
		case k < 55:
			return "a pocketknife"
		case k < 75:
			return "a hunting knife"
		}
		return "a cheap pistol"
	}
}

func weaponOf(id string) string {
	v, _ := metaGet(id, weaponField)
	s, _ := v.(string)
	return s
}

// weaponContext: what they carry, for their prompt; it also puts it in their ViceNet inventory.
func weaponContext(p *Plugin, id string) []string {
	w := weaponOf(id)
	g, _ := metaGet(id, weaponGameField)
	game, _ := g.(string)
	c, _ := metaGet(id, weaponConfField)
	conf, _ := c.(string)
	if w == "" && game == "" {
		return nil
	}
	item := strings.TrimPrefix(strings.TrimPrefix(w, "a "), "an ")
	if w != "" && conf != "no" {
		withNPC(id, func(x *NPC) {
			for _, it := range x.Items {
				if strings.EqualFold(it, item) {
					return
				}
			}
			x.Items = append(x.Items, item)
		})
	}
	switch {
	case game != "":
		return []string{"You have on you: " + game + ". You know it's there: if a fight starts you can draw it (only when it really comes to that)."}
	case conf == "no":
		return []string{"You usually carry " + w + ", but you don't have it on you today."}
	}
	return []string{"You carry " + w + " on you (concealed). You know it's there: if a fight starts you can draw it (only when it really comes to that)."}
}

// weaponCheck: someone became a companion - their game inventory is read (HAS_PED_GOT_WEAPON for every weapon
// in the game's own list) and compared with the record.
func weaponCheck(id string) {
	if !pluginEnabled("weapon") {
		return
	}
	time.Sleep(2 * time.Second)
	metaEnsure(id)
	n := npcSnapshot(id)
	if n.ID == "" {
		return
	}
	loadRuntimeData()
	var hs []string
	names := map[uint32]string{}
	for h, name := range rtWeapons {
		low := strings.ToLower(name)
		if name == "" || low == "desarmado" || low == "unarmed" || strings.Contains(low, "vara de pesca") || strings.Contains(low, "fishing") {
			continue
		}
		hs = append(hs, strconv.FormatUint(uint64(h), 10))
		names[h] = name
	}
	sort.Strings(hs)
	req, ch := newReq()
	sendCmd("HASWPN", req, n.ID, strings.Join(hs, ","))
	b, err := awaitReply(req, ch, 4*time.Second)
	if err != nil {
		docWrite("weapon", n.Name+": game inventory not read ("+err.Error()+")")
		return
	}
	var out struct {
		OK   bool     `json:"ok"`
		Have []uint64 `json:"have"`
	}
	if json.Unmarshal(b, &out) != nil || !out.OK {
		docWrite("weapon", n.Name+": game inventory can't be read in this game build (HAS_PED_GOT_WEAPON missing): the record stands")
		return
	}
	var got []string
	for _, h := range out.Have {
		if nm := names[uint32(h)]; nm != "" {
			got = append(got, nm)
		}
	}
	rec := weaponOf(id)
	switch {
	case len(got) > 0:
		_, _ = metaSet(n.Key, weaponGameField, strings.Join(got, ", "), true)
		_, _ = metaSet(n.Key, weaponConfField, "yes", true)
		withNPC(n.Key, func(x *NPC) {
			for _, g := range got {
				have := false
				for _, it := range x.Items {
					if strings.EqualFold(it, g) {
						have = true
					}
				}
				if !have {
					x.Items = append(x.Items, g)
				}
			}
		})
		publish("action", n.Name, fmt.Sprintf("%s's game inventory: %s (on record: %s)", n.Name, strings.Join(got, ", "), firstNonEmpty(rec, "nothing")), nil)
	case rec != "":
		_, _ = metaSet(n.Key, weaponGameField, "", true)
		_, _ = metaSet(n.Key, weaponConfField, "no", true)
		item := strings.TrimPrefix(strings.TrimPrefix(rec, "a "), "an ")
		withNPC(n.Key, func(x *NPC) {
			for i, it := range x.Items {
				if strings.EqualFold(it, item) {
					x.Items = append(x.Items[:i], x.Items[i+1:]...)
					break
				}
			}
		})
		publish("action", n.Name, fmt.Sprintf("%s: %s on record, but not in their game inventory (hand them a gun to arm them): they know they don't have it on them", n.Name, rec), nil)
	default:
		_, _ = metaSet(n.Key, weaponConfField, "yes", true)
	}
}
