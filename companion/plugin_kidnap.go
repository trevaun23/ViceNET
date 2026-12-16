package main

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// Kidnap & Ransom support (2.0.21), for the VIper mod "Kidnap & Ransom" (github.com/viper-mods/mod-kidnap-ransom).
//
// Works only while that mod runs in the game (its slot on the VIper bus, viperbus.go). The mod posts no events of
// its own, so ViceNet reads what happens from two things it can see for certain:
//   - the player pressing the mod's own hotkeys (grab / shove / ransom call: 5; backseat ambush: 6 by default;
//     the same keys as in the mod's key bindings, set on this plugin's page), and
//   - the world: who is held right in front of the armed player, who sits in the player's car, who's dead,
//     who's attacking the player.
// Each step is narrated straight to the captive (and the backseat driver), so they react to it in character, and
// the captive and everyone close by get it in their context while it lasts.
// If the mod ever posts bus events, they're narrated too (any event from it, by name).

const kidnapPkg = "viper-kidnap-ransom"

type kidnapState struct {
	mu        sync.Mutex
	captive   string // ped id
	phase     string // held, car, ransom, drop, gone
	since     time.Time
	lastSeen  time.Time
	ambushed  bool
	bsDriver  string // backseat ambush: the driver who came back to the car
	bsHiding  bool
	bsSince   time.Time
	pendGrab  bool
	lastEvent string
}

var kn kidnapState

func init() {
	registerPlugin(&Plugin{
		ID: "kidnap", Name: "Kidnap & Ransom (VIper mod)", Inspired: "Kidnap & Ransom by viper-mods",
		Description: "Support for the Kidnap & Ransom mod: works only when that mod is installed and running. When you grab someone at gunpoint, shove them in a car, call in the ransom, hit the drop-off or spring a backseat ambush, the captive (and the driver in a backseat ambush) is told what's happening to them and reacts in character; people nearby know it's a kidnapping.",
		Settings: []PluginSetting{
			{Key: "key_grab", Label: "The mod's Grab / Shove / Ransom key", Help: "Same as in the mod's key bindings (default 5).", Type: "text", Default: "5"},
			{Key: "key_backseat", Label: "The mod's Backseat Ambush key", Help: "Same as in the mod's key bindings (default 6).", Type: "text", Default: "6"},
			{Key: "narrate", Label: "Narrate each step to the captive", Type: "bool", Default: true},
		},
		Tick: kidnapTick, Context: kidnapContext, Status: kidnapStatus,
	})
	registerModKeys("kidnap", func() []int {
		p := pluginByID("kidnap")
		if p == nil || !pluginEnabled("kidnap") || !viperModInstalled(kidnapPkg) {
			return nil
		}
		a, _ := parseKeyChord(p.str("key_grab"))
		b, _ := parseKeyChord(p.str("key_backseat"))
		return []int{a, b}
	})
	modKeyHandlers = append(modKeyHandlers, kidnapKey)
	onViperBusEvents(kidnapPkg, func(name string, args []any) {
		kn.mu.Lock()
		c := kn.captive
		kn.mu.Unlock()
		kidnapNarrate(c, fmt.Sprintf("Kidnap & Ransom: %s %v", name, args))
	})
}

func kidnapOn() bool { return pluginEnabled("kidnap") && viperModInstalled(kidnapPkg) }

// playerGendered: the lines say "he"; Lucia is "she".
func playerGendered(t string) string {
	if s := currentWorld(); s == nil || s.Player.Male {
		return t
	}
	r := strings.NewReplacer(" he ", " she ", "He's", "She's", " him ", " her ", " him.", " her.", " him,", " her,", " him:", " her:", " his ", " her ", "He ", "She ", " he's", " she's")
	return r.Replace(t)
}

func kidnapNarrate(target, text string) {
	text = playerGendered(text)
	p := pluginByID("kidnap")
	emitEvent("kidnap", map[string]any{"step": text}, "player", target, EmitOpts{Text: text, Importance: 4, ShortLived: true, TTL: 20 * time.Minute, Source: "plugin:kidnap"})
	docWrite("kidnap", text)
	if p != nil && p.on("narrate") && target != "" {
		directNarration(text, "player", target)
	}
}

func kidnapKey(vk int) {
	p := pluginByID("kidnap")
	if p == nil || !kidnapOn() {
		return
	}
	grab, _ := parseKeyChord(p.str("key_grab"))
	bs, _ := parseKeyChord(p.str("key_backseat"))
	s := currentWorld()
	if s == nil {
		return
	}
	me := playerName()
	switch vk {
	case grab:
		kn.mu.Lock()
		c, ph, drv := kn.captive, kn.phase, kn.bsDriver
		kn.mu.Unlock()
		switch {
		case c == "" && s.Player.Veh && drv != "":
			// backseat ambush at the destination: the driver is taken hostage
			kidnapSet(drv, "car")
			kidnapNarrate(drv, fmt.Sprintf("At the end of the drive, %s, still in your back seat with the gun on you, takes you hostage: you're his captive now and you're not getting out of this car.", me))
		case c == "" && !s.Player.Veh && s.Player.Armed:
			best, bd := "", 2.7
			for _, q := range s.Peds {
				if !q.Human || q.Dead || q.Veh || q.Follower || q.ID == s.Player.ID {
					continue
				}
				if d := s.distToPlayer(q); d < bd {
					best, bd = q.ID, d
				}
			}
			if best == "" {
				return
			}
			time.Sleep(1300 * time.Millisecond)
			s2 := currentWorld()
			q, ok := s2.ped(best)
			if !ok || q.Dead {
				return
			}
			if q.Combat && q.Tgt == "player" {
				kidnapNarrate(best, fmt.Sprintf("%s tried to grab you at gunpoint, but you fought back.", me))
				return
			}
			if s2.distToPlayer(q) > 1.9 {
				return
			}
			kidnapSet(best, "held")
			kidnapNarrate(best, fmt.Sprintf("%s grabs you from behind at gunpoint and holds you tight in front of him, gun on you: you're his captive. You can't get away.", me))
		case c != "" && ph == "held":
			time.Sleep(3 * time.Second)
			if q, ok := currentWorld().ped(c); ok && (q.Veh || q.Inpv) {
				kidnapSet(c, "car")
				kidnapNarrate(c, fmt.Sprintf("%s shoves you into the back of a car at gunpoint. You're sitting there, his captive, with nowhere to go.", me))
			}
		case c != "" && ph == "car":
			kidnapSet(c, "ransom")
			kidnapNarrate(c, fmt.Sprintf("%s calls your family and demands a ransom for you. They've named a drop-off point and he's taking you there: you're being traded for money.", me))
		}
	case bs:
		if s.Player.Veh {
			return
		}
		time.Sleep(2500 * time.Millisecond)
		if s2 := currentWorld(); s2 != nil && s2.Player.Veh && !s2.Player.Drv {
			kn.mu.Lock()
			kn.bsHiding, kn.bsSince, kn.bsDriver = true, time.Now(), ""
			kn.mu.Unlock()
			docWrite("kidnap", "backseat ambush: the player hides in the back seat")
		}
	}
}

func kidnapSet(id, phase string) {
	kn.mu.Lock()
	if kn.captive != id {
		kn.ambushed = false
		kn.since = time.Now()
	}
	kn.captive, kn.phase, kn.lastSeen = id, phase, time.Now()
	kn.mu.Unlock()
}

func kidnapClear() {
	kn.mu.Lock()
	kn.captive, kn.phase, kn.ambushed = "", "", false
	kn.mu.Unlock()
}

func kidnapTick(p *Plugin) {
	refreshModKeys()
	if !viperModInstalled(kidnapPkg) {
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	me := playerName()
	kn.mu.Lock()
	c, ph := kn.captive, kn.phase
	hiding, drv, bsSince := kn.bsHiding, kn.bsDriver, kn.bsSince
	kn.mu.Unlock()

	// backseat ambush: the owner gets in and finds someone with a gun behind them
	if hiding && drv == "" {
		if !s.Player.Veh || s.Player.Drv || time.Since(bsSince) > 3*time.Minute {
			kn.mu.Lock()
			kn.bsHiding = false
			kn.mu.Unlock()
		} else {
			for _, q := range s.Peds {
				if q.Inpv && q.Veh && q.Human && !q.Dead && q.ID != s.Player.ID {
					kn.mu.Lock()
					kn.bsDriver = q.ID
					kn.mu.Unlock()
					kidnapNarrate(q.ID, fmt.Sprintf("You got into your car and %s was hiding in your back seat. He's got a gun on you and tells you to drive where he says. You do what he says.", me))
					break
				}
			}
		}
	}
	if drv != "" && !s.Player.Veh {
		kn.mu.Lock()
		if kn.captive != drv {
			kn.bsDriver, kn.bsHiding = "", false
		}
		kn.mu.Unlock()
	}

	if c == "" {
		return
	}
	q, ok := s.ped(c)
	if !ok {
		kn.mu.Lock()
		lost := time.Since(kn.lastSeen) > 25*time.Second
		kn.mu.Unlock()
		if lost {
			kidnapClear()
		}
		return
	}
	kn.mu.Lock()
	kn.lastSeen = time.Now()
	kn.mu.Unlock()
	d := s.distToPlayer(q)
	switch {
	case q.Dead:
		kidnapNarrate("", fmt.Sprintf("%s's captive, %s, is dead.", me, npcName(c)))
		kidnapClear()
		return
	case ph == "held" && d > 9 && !q.Veh:
		kidnapNarrate(c, fmt.Sprintf("%s let you go (or you got loose): you're free, away from him now.", me))
		kidnapClear()
		return
	case (ph == "car" || ph == "ransom" || ph == "drop") && !q.Inpv && d > 12:
		if ph == "ransom" || ph == "drop" {
			kidnapNarrate(c, fmt.Sprintf("The ransom exchange is done: you're out of %s's car and free, handed back for the money.", me))
		} else {
			kidnapNarrate(c, fmt.Sprintf("You're out of %s's car and away from him: free.", me))
		}
		kidnapClear()
		return
	}
	// the drop-off turning into a double-cross: several people attacking the player while the ransom's on
	if ph == "ransom" || ph == "drop" {
		n := 0
		for _, x := range s.Peds {
			if x.Combat && x.Tgt == "player" && !x.Dead && s.distToPlayer(x) < 70 {
				n++
			}
		}
		kn.mu.Lock()
		amb := kn.ambushed
		if n >= 2 && !amb {
			kn.ambushed = true
		}
		kn.mu.Unlock()
		if n >= 2 && !amb {
			kidnapNarrate(c, fmt.Sprintf("The ransom drop is a double-cross: armed men open fire on %s. Bullets are flying around you.", me))
		}
	}
	_ = math.Abs
}

func kidnapPhaseText(ph string) string {
	switch ph {
	case "held":
		return "holding them at gunpoint, right in front of him"
	case "car":
		return "has them in the back of a car"
	case "ransom", "drop":
		return "is driving them to a ransom drop-off: their family is paying to get them back"
	}
	return "has them captive"
}

func kidnapContext(p *Plugin, id string) []string {
	if !viperModInstalled(kidnapPkg) {
		return nil
	}
	kn.mu.Lock()
	c, ph, drv, since := kn.captive, kn.phase, kn.bsDriver, kn.since
	kn.mu.Unlock()
	me := playerName()
	var out []string
	if c != "" && id == c {
		out = append(out, fmt.Sprintf("[KIDNAPPED] %s has kidnapped you (%s ago) and %s. You're his captive: scared, desperate, bargaining, begging or defiant, as fits you. You can't just walk away.", me, ago(since), kidnapPhaseText(ph)))
	} else if c != "" {
		if s := currentWorld(); s != nil {
			if q, ok := s.ped(c); ok {
				if me2, ok2 := s.ped(id); ok2 && math.Hypot(me2.X-q.X, me2.Y-q.Y) < 30 {
					out = append(out, fmt.Sprintf("You can see %s kidnapping %s: he %s.", me, npcName(c), kidnapPhaseText(ph)))
				}
			}
		}
	}
	if drv != "" && id == drv && c != drv {
		out = append(out, fmt.Sprintf("[HELD UP] %s is in your back seat with a gun on you, making you drive him where he wants.", me))
	}
	for i := range out {
		out[i] = playerGendered(out[i])
	}
	return out
}

func kidnapStatus(p *Plugin) map[string]any {
	kn.mu.Lock()
	defer kn.mu.Unlock()
	m := map[string]any{"mod_installed": viperModInstalled(kidnapPkg), "mod_running": viperModRunning(kidnapPkg), "phase": kn.phase}
	if kn.captive != "" {
		m["captive"] = npcName(kn.captive)
	}
	if kn.bsDriver != "" {
		m["backseat_driver"] = npcName(kn.bsDriver)
	}
	return m
}
