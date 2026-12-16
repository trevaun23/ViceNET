package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// Drunkness (2.0.13): how drunk each NPC is, 0 (sober) to 100 (wasted), as plugin metadata on them
// ("drunk.drunkness", metadata.go). The more drunk, the more talkative, louder, funnier (or so they think),
// looser and sloppier their speech, with slurred words in what they say (the AI voice reads the slurring too).
//   - Actions they can call: IncreaseDrunkness (they drank), DecreaseDrunkness (water, food, coffee, time),
//     ClearDrunkness (stone sober again), SetDrunkness (a level).
//   - Only people who've said at least one line get it; a talking NPC without the field gets it (sober).
//   - People ViceNet doesn't keep lose it when they leave the area; persistent NPCs keep it.
//   - They sober up on their own over time (a setting; 0 = never).
//   - ViceNet_DrunkPackage (a tag, no game behaviour) marks the drunk ones on the Packages page and in their
//     prompt. Their walk can't be made to stagger: GTA VI's movement-clipset natives aren't known yet.

const drunkField = "drunk.drunkness"
const DrunkPackage = "ViceNet_DrunkPackage"

func init() {
	_ = metaDefine(MetaDef{Plugin: "drunk", Key: "drunkness", Type: "number", Default: 0.0, Min: 0, Max: 100, MinLines: 1, ClearOnLeave: true, Init: func(n NPC) any { return drunkStart(n) },
		Description: "How drunk they are: 0 sober, 20 tipsy, 45 drunk, 70 very drunk, 90+ wasted."})
	pkgDescs[DrunkPackage] = "[DRUNK] you've been drinking: it shows in how you talk"
	metaHooks[drunkField] = func(id string) { drunkPackage(id) }
	registerPlugin(&Plugin{
		ID: "drunk", Name: "Drunkness", Inspired: "ViceNet",
		Description: "How drunk each NPC is (0-100). Drinking raises it, water, food and time bring it down; the drunker they are the more talkative, louder, funnier and sloppier they get, with slurred words. Only people who've said a line get it; people ViceNet doesn't keep lose it when they leave the area.",
		Settings: []PluginSetting{
			{Key: "drink", Label: "One drink adds", Help: "IncreaseDrunkness without an amount adds this much.", Type: "number", Default: 12.0, Min: 1, Max: 50, Step: 1},
			{Key: "sober_rate", Label: "Sobering up (points per real minute)", Help: "0 = they stay as drunk as they are until an action changes it.", Type: "number", Default: 0.4, Min: 0, Max: 10, Step: 0.1},
			{Key: "slur", Label: "Slurred words in what they say", Help: "Drunk people write some words slurred (shhure, whaddya, I'm finnne), so the voice says them that way too.", Type: "bool", Default: true},
			{Key: "chatter", Label: "Drunk people talk more", Help: "The drunker, the likelier they chime in and the more they say.", Type: "bool", Default: true},
		},
		Actions: drunkActions, Tick: drunkTick, Context: drunkContext, Status: drunkStatus,
		Command: func(p *Plugin, cmd string, args map[string]string) (any, error) {
			if cmd == "sober_all" {
				n := 0
				for _, x := range allNPCs() {
					if v, ok := x.Meta[drunkField].(float64); ok && v > 0 {
						_, _ = metaSet(x.Key, drunkField, 0.0, true)
						drunkPackage(x.Key)
						n++
					}
				}
				return fmt.Sprintf("%d sobered up", n), nil
			}
			return nil, fmt.Errorf("unknown command")
		},
	})
}

func drunkOf(id string) float64 {
	if !pluginEnabled("drunk") {
		return 0
	}
	return metaNum(id, drunkField)
}

func drunkWord(v float64) string {
	switch {
	case v >= 90:
		return "wasted"
	case v >= 70:
		return "very drunk"
	case v >= 45:
		return "drunk"
	case v >= 20:
		return "buzzed"
	case v > 0:
		return "tipsy"
	}
	return "sober"
}

// drunkChange: adds (or sets) and keeps the package in step; returns the new level.
func drunkChange(n NPC, delta float64, set bool) (float64, error) {
	cur := metaNum(n.Key, drunkField)
	nv := cur + delta
	if set {
		nv = delta
	}
	got, err := metaSet(n.Key, drunkField, nv, false)
	if err != nil {
		return cur, err
	}
	drunkPackage(n.Key)
	v, _ := got.(float64)
	if drunkWord(v) != drunkWord(cur) {
		emitEvent("npc_drunkness", map[string]any{"name": n.Name, "from": drunkWord(cur), "to": drunkWord(v), "level": v}, n.Key, "",
			EmitOpts{Text: fmt.Sprintf("%s is %s now", n.Name, drunkWord(v)), ShortLived: true, Importance: 2})
	}
	return v, nil
}

// drunkPackage: the [DRUNK] tag while they're 45+.
func drunkPackage(id string) {
	n := npcSnapshot(id)
	if n.ID == "" {
		return
	}
	v := metaNum(n.Key, drunkField)
	has := hasPackage(n.ID, DrunkPackage)
	switch {
	case v >= 45 && !has:
		registerPackage(n.ID, DrunkPackage, 0, 0, false, "none", "", "plugin:drunk")
	case v < 45 && has:
		unregisterPackage(n.ID, DrunkPackage)
	}
}

func drunkActions() []*ActionDef {
	pl := pluginByID("drunk")
	spoke := func(pd Ped, n NPC, s *Snapshot) bool { return n.Spoken >= 1 && !n.Deceased }
	amount := func(prm map[string]string, def float64) float64 {
		var f float64
		if _, err := fmt.Sscanf(strings.TrimSpace(prm["amount"]), "%g", &f); err != nil || f <= 0 {
			return def
		}
		return math.Min(f, 60)
	}
	report := func(n NPC, v float64, err error, what string) string {
		if err != nil {
			return ""
		}
		return fmt.Sprintf("%s %s: %s (%.0f/100)", n.Name, what, drunkWord(v), v)
	}
	return []*ActionDef{
		{Name: "IncreaseDrunkness", Category: "Drunkness", Params: `{"amount": "optional: how much (a beer or a glass of wine 8-12, a shot or a strong cocktail 15-20, chugging/several 25-40)"}`,
			Description: "You actually drank alcohol just now (a beer, a shot, a cocktail, a swig from a bottle): you get drunker.",
			Effect:      "raises their drunkness", When: "has said a line", eligible: spoke,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				v, err := drunkChange(n, amount(prm, pl.num("drink")), false)
				return report(n, v, err, "drank")
			}},
		{Name: "DecreaseDrunkness", Category: "Drunkness", Params: `{"amount": "optional: how much (water or food 8-15, coffee or fresh air 10, throwing up 20-30)"}`,
			Description: "You sobered up a bit: water, food, coffee, fresh air, throwing up, or a good while without drinking.",
			Effect:      "lowers their drunkness", When: "has said a line and is not sober", eligible: func(pd Ped, n NPC, s *Snapshot) bool { return spoke(pd, n, s) && metaNum(n.Key, drunkField) > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				v, err := drunkChange(n, -amount(prm, 12), false)
				return report(n, v, err, "sobered up a bit")
			}},
		{Name: "ClearDrunkness", Category: "Drunkness",
			Description: "You're completely sober again (slept it off, a real shock, hours later).",
			Effect:      "sets their drunkness to 0", When: "has said a line and is not sober", eligible: func(pd Ped, n NPC, s *Snapshot) bool { return spoke(pd, n, s) && metaNum(n.Key, drunkField) > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				v, err := drunkChange(n, 0, true)
				return report(n, v, err, "is sober")
			}},
		{Name: "SetDrunkness", Category: "Drunkness", Params: `{"level": "0 sober, 20 tipsy, 45 drunk, 70 very drunk, 90+ wasted"}`,
			Description: "Set how drunk you are, when it's clearly not what it is now (you came here already wasted, you've been drinking all night).",
			Effect:      "sets their drunkness", When: "has said a line", eligible: spoke,
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				var f float64
				if _, err := fmt.Sscanf(strings.TrimSpace(prm["level"]), "%g", &f); err != nil {
					return ""
				}
				v, err := drunkChange(n, f, true)
				return report(n, v, err, "is now")
			}},
	}
}

var drunkLastTick time.Time

// drunkTick: sobering up over time (every 10 s).
func drunkTick(p *Plugin) {
	if time.Since(drunkLastTick) < 10*time.Second {
		return
	}
	el := time.Since(drunkLastTick)
	if drunkLastTick.IsZero() {
		el = 10 * time.Second
	}
	drunkLastTick = time.Now()
	rate := p.num("sober_rate")
	if rate <= 0 {
		return
	}
	drop := rate * el.Minutes()
	var changed []string
	npcMu.Lock()
	for _, x := range npcs {
		v, ok := x.Meta[drunkField].(float64)
		if !ok || v <= 0 {
			continue
		}
		nv := math.Max(0, math.Round((v-drop)*100)/100)
		x.Meta[drunkField] = nv
		if (v >= 45) != (nv >= 45) {
			changed = append(changed, x.Key)
		}
	}
	npcMu.Unlock()
	for _, k := range changed {
		drunkPackage(k)
	}
}

// drunkContext: how being drunk changes how they talk.
func drunkContext(p *Plugin, id string) []string {
	v := metaNum(id, drunkField)
	if v <= 0 {
		return nil
	}
	slur := p.on("slur")
	var t string
	switch {
	case v >= 90:
		t = "You're WASTED (drunkness %.0f/100): barely holding it together. Short, messy, rambling lines; you lose the thread, repeat yourself, laugh at nothing or get weepy, overshare wildly."
		if slur {
			t += " Slur heavily: stretch and mash words (\"I'm finnnne\", \"shhhut up\", \"whaddya\", \"yer my besht friend\")."
		}
	case v >= 70:
		t = "You're very drunk (drunkness %.0f/100): loud, sloppy, overly friendly or emotional, you think you're hilarious and sometimes you are; you overshare and say things you'd keep to yourself sober."
		if slur {
			t += " Slur a lot of words (\"shhure\", \"whaddya\", \"gonna\", \"I'm totally fiiine\")."
		}
	case v >= 45:
		t = "You're drunk (drunkness %.0f/100): much more talkative and funnier than usual, quick to laugh, bolder and flirtier, a bit loose with what you say."
		if slur {
			t += " Slur a few words now and then (\"shhure\", \"whaddya\")."
		}
	case v >= 20:
		t = "You're buzzed (drunkness %.0f/100): chattier, louder and quicker to laugh than usual, a little bolder."
	default:
		t = "You've had a drink (drunkness %.0f/100): a little looser and chattier than usual."
	}
	return []string{fmt.Sprintf(t, v) + " If you drink more, call IncreaseDrunkness; if you sober up (water, food, coffee, time), DecreaseDrunkness."}
}

// drunkChatter: a chattiness factor (1 sober, up to ~2.2 wasted).
func drunkChatter(id string) float64 {
	pl := pluginByID("drunk")
	if pl == nil || !pluginEnabled("drunk") || !pl.on("chatter") {
		return 1
	}
	return 1 + 1.2*math.Min(100, metaNum(id, drunkField))/100
}

func drunkStatus(p *Plugin) map[string]any {
	var rows []map[string]any
	for _, x := range allNPCs() {
		if v, ok := x.Meta[drunkField].(float64); ok && v > 0 {
			rows = append(rows, map[string]any{"name": x.Name, "level": math.Round(v), "state": drunkWord(v), "kept": x.VNID != ""})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i]["level"].(float64) > rows[j]["level"].(float64) })
	return map[string]any{"drinking": rows}
}
