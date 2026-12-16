package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// VIper mods running next to ViceNet (2.0.21).
//
// VIper mods are linked into the game executable and run inside the same process as ViceNet.asi. They share a
// "bus" (a block of memory at a fixed address, documented in VIper's docs/architecture.md): every running mod has a
// slot there with its package name, version and a heartbeat, and mods post events into a ring on it. ViceNet.asi
// reads that block (never writes it) and reports {"t":"vmods"} once a second and {"t":"vev"} for each event.
//
// So ViceNet knows for certain whether a mod such as Kidnap & Ransom or Crime Syndicate is installed and running,
// and the integrations for them switch on only then.

type viperMod struct {
	Name, Version string
	HB            uint64
	HBChanged     time.Time
	Seen          time.Time
}

var (
	vbMu      sync.Mutex
	vbBus     bool
	vbSeen    time.Time
	vbMods    = map[string]*viperMod{}
	vbHandler = map[string]func(name string, args []any){} // by mod package name
	gameExe   string
	vkMine    = map[int]time.Time{} // keys ViceNet pressed itself (VKEY), so they aren't read as the player's
)

func setGameExe(p string) {
	vbMu.Lock()
	gameExe = p
	vbMu.Unlock()
}

// gameDirs: the game executable's folder and the folders above it (a VIper mod's files are in <game>\mods\<package>).
func gameDirs() []string {
	vbMu.Lock()
	ex := gameExe
	vbMu.Unlock()
	var out []string
	if ex != "" {
		d := filepath.Dir(strings.ReplaceAll(ex, "\\", string(filepath.Separator)))
		for i := 0; i < 4 && d != "" && d != "." && d != string(filepath.Separator); i++ {
			out = append(out, d)
			nd := filepath.Dir(d)
			if nd == d {
				break
			}
			d = nd
		}
	}
	return out
}

// viperModFile: the first existing <dir>\mods\<pkg>\<rel> (an override path first, when set).
func viperModFile(override, pkg, rel string) string {
	if override = strings.TrimSpace(override); override != "" {
		if st, err := os.Stat(override); err == nil {
			if st.IsDir() {
				return filepath.Join(override, rel)
			}
			return override
		}
	}
	for _, d := range gameDirs() {
		p := filepath.Join(d, "mods", pkg, rel)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func onViperMods(line []byte) {
	var m struct {
		Bus  bool `json:"bus"`
		Mods []struct {
			N  string `json:"n"`
			V  string `json:"v"`
			HB uint64 `json:"hb"`
		} `json:"mods"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	now := time.Now()
	go pairedAvailable() // (asks the game which two-person animations it has, at most every 90 s)
	vbMu.Lock()
	defer vbMu.Unlock()
	if m.Bus && !vbBus {
		logf("VIper bus found: %d mod(s) running next to ViceNet", len(m.Mods))
	}
	vbBus, vbSeen = m.Bus, now
	for _, x := range m.Mods {
		v := vbMods[x.N]
		if v == nil {
			v = &viperMod{Name: x.N}
			vbMods[x.N] = v
			logf("VIper mod running: %s %s", x.N, x.V)
		}
		if x.HB != v.HB {
			v.HB, v.HBChanged = x.HB, now
		}
		v.Version, v.Seen = x.V, now
	}
}

func onViperEvent(line []byte) {
	var e struct {
		From string `json:"from"`
		Name string `json:"name"`
		Args []any  `json:"args"`
	}
	if json.Unmarshal(line, &e) != nil || e.Name == "" {
		return
	}
	docWrite("viper", e.From+": "+e.Name)
	vbMu.Lock()
	h := vbHandler[e.From]
	vbMu.Unlock()
	if h != nil {
		h(e.Name, e.Args)
	}
}

func onViperBusEvents(pkg string, f func(name string, args []any)) {
	vbMu.Lock()
	vbHandler[pkg] = f
	vbMu.Unlock()
}

// viperModInstalled: the mod has a slot on the bus in this game session (it was linked in and started).
func viperModInstalled(pkg string) bool {
	vbMu.Lock()
	defer vbMu.Unlock()
	v := vbMods[pkg]
	return v != nil && time.Since(v.Seen) < 15*time.Second
}

// viperModRunning: installed and its heartbeat moved in the last few seconds (it is ticking right now).
func viperModRunning(pkg string) bool {
	vbMu.Lock()
	defer vbMu.Unlock()
	v := vbMods[pkg]
	return v != nil && time.Since(v.Seen) < 15*time.Second && time.Since(v.HBChanged) < 8*time.Second
}

func viperStatus() map[string]any {
	vbMu.Lock()
	defer vbMu.Unlock()
	var mods []map[string]any
	for _, v := range vbMods {
		mods = append(mods, map[string]any{"name": v.Name, "version": v.Version, "running": time.Since(v.HBChanged) < 8*time.Second, "present": time.Since(v.Seen) < 15*time.Second})
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i]["name"].(string) < mods[j]["name"].(string) })
	return map[string]any{"bus": vbBus && time.Since(vbSeen) < 15*time.Second, "mods": mods, "game_exe": gameExe}
}

// --- another mod's hotkeys ------------------------------------------------------------------------------

// parseKeyChord: "5", "O", "F7", "Ctrl+O", "Alt+Shift+K" -> virtual key and modifier bits (1 ctrl, 2 shift, 4 alt).
func parseKeyChord(s string) (vk, mods int) {
	for _, part := range strings.Split(strings.TrimSpace(s), "+") {
		p := strings.ToUpper(strings.TrimSpace(part))
		switch {
		case p == "CTRL" || p == "CONTROL":
			mods |= 1
		case p == "SHIFT":
			mods |= 2
		case p == "ALT":
			mods |= 4
		case len(p) == 1 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= '0' && p[0] <= '9')):
			vk = int(p[0])
		case len(p) >= 2 && p[0] == 'F':
			n := 0
			for _, c := range p[1:] {
				if c < '0' || c > '9' {
					n = -1
					break
				}
				n = n*10 + int(c-'0')
			}
			if n >= 1 && n <= 24 {
				vk = 0x70 + n - 1
			}
		case strings.HasPrefix(p, "NUM") && len(p) == 4 && p[3] >= '0' && p[3] <= '9':
			vk = 0x60 + int(p[3]-'0')
		}
	}
	return
}

// pressModKey: presses another mod's hotkey for the player (delay ms from now, held ~160 ms).
func pressModKey(chord string, delayMs int) bool {
	vk, md := parseKeyChord(chord)
	if vk == 0 {
		return false
	}
	vbMu.Lock()
	vkMine[vk] = time.Now().Add(time.Duration(delayMs+800) * time.Millisecond)
	vbMu.Unlock()
	sendCmd("VKEY", itoa(vk), itoa(md), itoa(delayMs), "160")
	return true
}

// pressedByViceNet: a key event that ViceNet's own VKEY made.
func pressedByViceNet(vk int) bool {
	vbMu.Lock()
	defer vbMu.Unlock()
	return time.Now().Before(vkMine[vk])
}

// modHotkeys: extra keys ViceNet.asi forwards (so ViceNet sees when the player presses another mod's hotkey).
var (
	modKeyMu sync.Mutex
	modKeyFn = map[string]func() []int{}
)

func registerModKeys(id string, f func() []int) {
	modKeyMu.Lock()
	modKeyFn[id] = f
	modKeyMu.Unlock()
}

func modWatchKeys() []int {
	modKeyMu.Lock()
	defer modKeyMu.Unlock()
	var out []int
	for _, f := range modKeyFn {
		out = append(out, f()...)
	}
	sort.Ints(out)
	return out
}

var lastModKeys string

// refreshModKeys: re-sends the watched keys when a mod's hotkey setting changed.
func refreshModKeys() {
	c := C()
	keys := fmt.Sprintf("%d,%d,%d,%d,%d,%d", c.KeyMenu, c.KeyTalk, c.KeyPTT, c.KeyPhone, c.KeyContinue, c.KeyGameMenu)
	for i, k := range modWatchKeys() {
		if i < 10 && k > 0 {
			keys += "," + itoa(k)
		}
	}
	if keys != lastModKeys && lastModKeys != "" {
		sendGameSettings()
	}
}

// modKeyHandlers: told about every key the player presses (down only).
var modKeyHandlers []func(vk int)

func modKeyDown(vk int) {
	if pressedByViceNet(vk) {
		return
	}
	uiMu.Lock()
	open := menuOpen
	uiMu.Unlock()
	if open { // typing in ViceNet's text box
		return
	}
	for _, h := range modKeyHandlers {
		go h(vk)
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}
