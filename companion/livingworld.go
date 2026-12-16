package main

import (
	"embed"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Leonida Living World (2.1.21): RageMC's extension pack (ViceNet PR #5, tools/leonida_living_world), built on
// ViceNet's own mod API.
//
//   - Its 15 triggers are put in ViceNet\triggers once (a trigger you've changed or deleted isn't put back). Six
//     are off by default, each with the reason in its description: they double ViceNet's own reactions (town,
//     district and weather changes, bystanders at fights and explosions), or could write a grudge against you
//     into a companion's bio. Switch any of them on the Triggers page.
//   - Its script (leonida_living_world.py: drama director, nemesis system, street rumors and reputation, voice
//     GPS, voice tone from your microphone's loudness) runs only when you turn it on (Settings > Leonida Living
//     World). ViceNet starts it with uv (Astral's Python runner, downloaded into ViceNet\pockettts\uv if it isn't
//     there already, as for Pocket-TTS), which fetches its own Python; the script needs nothing else. It stops
//     with ViceNet. Changed for ViceNet: a fight with one of your companions never makes them a nemesis.
//   - Its prompt snippet is part of the world_awareness prompt, guarded: it only shows while the script runs
//     (its values are there). The PR's snippet called the values as functions (street_rumors()), which errors in
//     ViceNet's templates once they're set; here they're plain values.

//go:embed llw/triggers/*.yaml llw/leonida_living_world.py llw/README.md
var llwFiles embed.FS

var (
	llwMu    sync.Mutex
	llwCmd   *exec.Cmd
	llwErr   string
	llwFails int
	llwBusy  bool
)

func llwDir() string { return filepath.Join(baseDir, "extras", "leonida_living_world") }

// seedLivingWorldTriggers: the pack's triggers, once.
func seedLivingWorldTriggers() {
	dir := triggersDir()
	mark := filepath.Join(dir, ".leonida_living_world_added")
	if fileExists(mark) {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	ents, _ := llwFiles.ReadDir("llw/triggers")
	n := 0
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if fileExists(p) {
			continue
		}
		b, err := llwFiles.ReadFile("llw/triggers/" + e.Name())
		if err != nil {
			continue
		}
		if os.WriteFile(p, b, 0o644) == nil {
			n++
		}
	}
	_ = os.WriteFile(mark, []byte("The Leonida Living World triggers (RageMC) were added here once; delete this file to add any missing ones again.\n"), 0o644)
	if n > 0 {
		logf("Leonida Living World: %d triggers added (Triggers page)", n)
	}
}

func llwUV() string { return pocketUV() }

func llwEnsureUV() error {
	uv := llwUV()
	if fileExists(uv) {
		return nil
	}
	dir := pocketDir()
	_ = os.MkdirAll(dir, 0o755)
	zipPath := filepath.Join(dir, "uv.zip")
	if err := downloadP("https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip",
		zipPath, "Downloading uv (Python runner)", "", func(string, int64, int64) {}); err != nil {
		return err
	}
	if err := unzip(zipPath, filepath.Join(dir, "uv")); err != nil {
		return fmt.Errorf("unpacking uv: %v", err)
	}
	os.Remove(zipPath)
	if !fileExists(uv) {
		if m, _ := filepath.Glob(filepath.Join(dir, "uv", "*", "uv.exe")); len(m) > 0 {
			_ = os.Rename(m[0], uv)
		}
	}
	if !fileExists(uv) {
		return fmt.Errorf("uv.exe wasn't in the download")
	}
	return nil
}

// runLivingWorld: the script runs while the setting is on (restarted if it stops, 3 tries).
func runLivingWorld() {
	time.Sleep(5 * time.Second)
	for {
		on := C().LivingWorld && runtimeIsWindows
		llwMu.Lock()
		running := llwCmd != nil && llwCmd.ProcessState == nil
		fails, busy := llwFails, llwBusy
		llwMu.Unlock()
		if on && !running && !busy && fails < 3 {
			llwMu.Lock()
			llwBusy = true
			llwMu.Unlock()
			err := startLivingWorld()
			llwMu.Lock()
			llwBusy = false
			if err != nil {
				llwErr, llwFails = err.Error(), llwFails+1
			}
			llwMu.Unlock()
			if err != nil {
				logf("Leonida Living World: %v", err)
			}
		}
		if !on && running {
			stopLivingWorld()
		}
		time.Sleep(10 * time.Second)
	}
}

func startLivingWorld() error {
	if err := llwEnsureUV(); err != nil {
		return err
	}
	dir := llwDir()
	_ = os.MkdirAll(dir, 0o755)
	for _, f := range []string{"leonida_living_world.py", "README.md"} {
		b, _ := llwFiles.ReadFile("llw/" + f)
		_ = os.WriteFile(filepath.Join(dir, f), b, 0o644)
	}
	port := C().Port
	if port == 0 {
		port = 8080
	}
	cmd := exec.Command(llwUV(), "run", "--no-project", "--python", "3.12", filepath.Join(dir, "leonida_living_world.py"),
		"--vicenet-dir", baseDir, "--api-url", fmt.Sprintf("http://127.0.0.1:%d/api/v1", port))
	cmd.Dir = dir
	pd := pocketDir()
	cmd.Env = append(os.Environ(), "UV_PYTHON_INSTALL_DIR="+filepath.Join(pd, "python"), "UV_CACHE_DIR="+filepath.Join(pd, "uv-cache"),
		"PYTHONUNBUFFERED=1", "PYTHONIOENCODING=utf-8")
	hideWindow(cmd)
	lf, _ := os.OpenFile(filepath.Join(dir, "runner.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if lf != nil {
		cmd.Stdout, cmd.Stderr = lf, lf
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	bindToViceNet(cmd)
	llwMu.Lock()
	llwCmd, llwErr = cmd, ""
	llwMu.Unlock()
	logf("Leonida Living World started")
	go func() {
		err := cmd.Wait()
		if lf != nil {
			lf.Close()
		}
		llwMu.Lock()
		if llwCmd == cmd {
			b, _ := os.ReadFile(filepath.Join(dir, "runner.log"))
			llwErr = fmt.Sprintf("the script stopped (%v): %s", err, truncate(lastLines(string(b), 4), 400))
			llwFails++
			llwCmd = nil
		}
		llwMu.Unlock()
	}()
	return nil
}

func stopLivingWorld() {
	llwMu.Lock()
	cmd := llwCmd
	llwCmd = nil
	llwMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func livingWorldStatus() map[string]any {
	llwMu.Lock()
	running := llwCmd != nil && llwCmd.ProcessState == nil
	out := map[string]any{"on": C().LivingWorld, "running": running, "starting": llwBusy, "error": llwErr}
	llwMu.Unlock()
	if b, err := os.ReadFile(filepath.Join(baseDir, "leonida_living_world.log")); err == nil {
		out["log"] = lastLines(string(b), 8)
	}
	n, on := 0, 0
	trigMu.Lock()
	for _, t := range triggers {
		if strings.HasPrefix(t.Name, "leonida_") {
			n++
			if t.Enabled {
				on++
			}
		}
	}
	trigMu.Unlock()
	out["triggers"], out["triggers_on"] = n, on
	return out
}

func webLivingWorld(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/livingworld", func(w http.ResponseWriter, r *http.Request) { ok(w, livingWorldStatus()) })
	mux.HandleFunc("POST /api/fw/livingworld", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On bool `json:"on"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) { c.LivingWorld = in.On })
		llwMu.Lock()
		llwFails, llwErr = 0, ""
		llwMu.Unlock()
		if !in.On {
			stopLivingWorld()
		}
		ok(w, livingWorldStatus())
	})
}
