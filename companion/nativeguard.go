package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Native guard: ViceHook catches a native that crashes (access violation) and logs it in mods\ViceHook.log.
// A native that faults half-way can leave the game in a bad state (the 1.2 black screen came with
// GET_PED_MONEY faulting). ViceNet reads that log while the game runs; any native of its own that faulted is
// switched off in ViceNet.asi at once (NATOFF) and remembered in config.json, so it is never called again.

var nativeFaultRe = regexp.MustCompile(`native (0x[0-9A-Fa-f]{16}): faulted`)

func viceHookLogPath() string {
	// 1.15: under VISE the plugin log is vise.log next to the runner (ViceNet is in bin\plugins\ViceNet)
	if p := filepath.Join(baseDir, "..", "..", "vise.log"); fileExists(p) {
		return p
	}
	return filepath.Join(baseDir, "..", "ViceHook.log")
}

func runNativeGuard() {
	var off int64 // read the whole log once: a fault from earlier in this game session counts too
	for {
		time.Sleep(3 * time.Second)
		f, err := os.Open(viceHookLogPath())
		if err != nil {
			continue
		}
		st, _ := f.Stat()
		if st != nil && st.Size() < off {
			off = 0 // a new log (game restarted)
		}
		_, _ = f.Seek(off, io.SeekStart)
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if m := nativeFaultRe.FindStringSubmatch(line); m != nil {
				disableNative(strings.ToUpper(m[1][2:]), line)
			}
		}
		if p, err := f.Seek(0, io.SeekCurrent); err == nil {
			off = p
		}
		f.Close()
	}
}

func disableNative(id, line string) {
	id = "0x" + strings.ToUpper(id)
	for _, n := range C().DisabledNatives {
		if strings.EqualFold(n, id) {
			return
		}
	}
	updateConfig(func(c *Config) { c.DisabledNatives = append(c.DisabledNatives, id) })
	sendCmd("NATOFF", id)
	logf("native guard: %s crashed in this game build (%s); ViceNet won't call it again", id, strings.TrimSpace(line))
	publish("system", "", "A game function ("+id+") crashed and was switched off for good (see Settings > Game safety)", nil)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
