package main

import (
	"bytes"
	"crypto/sha1"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Qwen3-TTS (2.0.71): a local voice engine that clones every person from their own reference recording, on your
// GPU. Qwen3-TTS is Apache-2.0 (github.com/QwenLM/Qwen3-TTS). No account, no per-line cost, no voice limit
// (Inworld stops at 100 custom voices on a plan).
//
//   - Install (Voices > Qwen3-TTS, or LLM Roles & Providers > Text-to-speech): ViceNet downloads uv (Astral's
//     Python installer, MIT/Apache-2.0) into ViceNet\qwen3tts, which fetches its own Python 3.12, then PyTorch for
//     your NVIDIA GPU and the qwen-tts package (several GB). The model itself (0.6B or 1.7B Base) comes from
//     Hugging Face the first time the server starts.
//   - The server (qwen3tts_server.py, written next to it) runs on 127.0.0.1 while Qwen3-TTS is the voice engine,
//     and stops with ViceNet.
//   - Each person's reference is what the other cloning engines use (voices\npc\<key>.wav, or the recorded game
//     voice in voices\game\<voice>\), joined into up to 12 s. Its transcript, which Qwen3-TTS uses for the best
//     clone, is written once by your speech-to-text (the local Whisper); without one, the speaker embedding alone.
//   - No reference yet for someone: that line is spoken with a Windows voice, and a sample is recorded in the
//     background so the next lines are theirs.

//go:embed qwen3tts_server.py
var qwenServerPy []byte

var (
	qwMu         sync.Mutex
	qwCmd        *exec.Cmd
	qwErr        string
	qwInstalling bool
	qwFails      int
	qwStarted    time.Time
	qwProgress   struct {
		Step  string `json:"step"`
		Done  int64  `json:"done"`
		Total int64  `json:"total"`
	}
	qwTranscribing = map[string]bool{}
)

func qwenDir() string        { return filepath.Join(baseDir, "qwen3tts") }
func qwenPython() string     { return filepath.Join(qwenDir(), "venv", "Scripts", "python.exe") }
func qwenUV() string         { return filepath.Join(qwenDir(), "uv", "uv.exe") }
func qwenServerPath() string { return filepath.Join(qwenDir(), "server.py") }

func qwenInstalled() bool {
	_, err := os.Stat(filepath.Join(qwenDir(), "installed.ok"))
	return err == nil && fileExists(qwenPython())
}

func qwenModelID() string {
	if strings.Contains(C().Qwen3TTSModel, "1.7") {
		return "Qwen/Qwen3-TTS-12Hz-1.7B-Base"
	}
	return "Qwen/Qwen3-TTS-12Hz-0.6B-Base"
}

func qwenURL() string {
	p := C().Qwen3TTSPort
	if p == 0 {
		p = 8890
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p)
}

func qwenSetProgress(step string, done, total int64) {
	qwMu.Lock()
	qwProgress.Step, qwProgress.Done, qwProgress.Total = step, done, total
	qwMu.Unlock()
}

// qwenHealth: the server's own status (nil when it doesn't answer).
func qwenHealth() map[string]any {
	cl := &http.Client{Timeout: 2 * time.Second}
	resp, err := cl.Get(qwenURL() + "/health")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var m map[string]any
	if json.NewDecoder(resp.Body).Decode(&m) != nil {
		return nil
	}
	return m
}

func qwenStatus() map[string]any {
	qwMu.Lock()
	running := qwCmd != nil && qwCmd.ProcessState == nil
	out := map[string]any{"installed": qwenInstalled(), "installing": qwInstalling, "running": running, "error": qwErr,
		"progress": qwProgress, "model": qwenModelID(), "url": qwenURL(), "windows": runtimeIsWindows}
	qwMu.Unlock()
	if h := qwenHealth(); h != nil {
		out["ready"], out["server"] = h["ready"], h
		if e, _ := h["error"].(string); e != "" {
			out["error"] = e
		}
	}
	state := "not installed"
	switch {
	case out["installing"] == true:
		state = "installing"
	case out["ready"] == true:
		state = "ready"
	case running:
		state = "loading the model (the first start downloads it)"
	case qwenInstalled():
		state = "installed (starts when Qwen3-TTS is the voice engine)"
	}
	out["state"] = state
	return out
}

// installQwen: uv, its own Python 3.12, PyTorch for the GPU and qwen-tts, all inside ViceNet\qwen3tts.
func installQwen() error {
	qwMu.Lock()
	if qwInstalling {
		qwMu.Unlock()
		return errors.New("already installing")
	}
	qwInstalling, qwErr = true, ""
	qwMu.Unlock()
	go func() {
		err := doInstallQwen()
		qwMu.Lock()
		qwInstalling = false
		if err != nil {
			qwErr = err.Error()
		}
		qwMu.Unlock()
		if err != nil {
			logf("Qwen3-TTS install: %v", err)
			publish("system", "", "Qwen3-TTS install failed: "+err.Error(), nil)
		} else {
			publish("system", "", "Qwen3-TTS is installed", nil)
		}
	}()
	return nil
}

func doInstallQwen() error {
	if !runtimeIsWindows {
		return errors.New("the installer is for Windows")
	}
	dir := qwenDir()
	_ = os.MkdirAll(dir, 0o755)
	logPath := filepath.Join(dir, "install.log")
	lf, _ := os.Create(logPath)
	if lf != nil {
		defer lf.Close()
	}
	if !fileExists(qwenUV()) {
		zipPath := filepath.Join(dir, "uv.zip")
		if err := downloadP("https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip",
			zipPath, "Downloading uv (Python installer)", "", qwenSetProgress); err != nil {
			return err
		}
		if err := unzip(zipPath, filepath.Join(dir, "uv")); err != nil {
			return fmt.Errorf("unpacking uv: %v", err)
		}
		os.Remove(zipPath)
		if !fileExists(qwenUV()) { // some releases put it in a subfolder
			if m, _ := filepath.Glob(filepath.Join(dir, "uv", "*", "uv.exe")); len(m) > 0 {
				_ = os.Rename(m[0], qwenUV())
			}
		}
		if !fileExists(qwenUV()) {
			return errors.New("uv.exe wasn't in the download")
		}
	}
	env := append(os.Environ(),
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(dir, "python"),
		"UV_CACHE_DIR="+filepath.Join(dir, "uv-cache"),
		"UV_LINK_MODE=copy")
	run := func(step string, args ...string) error {
		qwenSetProgress(step, 0, 0)
		cmd := exec.Command(qwenUV(), args...)
		cmd.Dir, cmd.Env = dir, env
		hideWindow(cmd)
		var out bytes.Buffer
		w := io.Writer(&out)
		if lf != nil {
			fmt.Fprintf(lf, "\n> uv %s\n", strings.Join(args, " "))
			w = io.MultiWriter(&out, lf)
		}
		cmd.Stdout, cmd.Stderr = w, w
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %v: %s", step, err, truncate(lastLines(out.String(), 4), 500))
		}
		return nil
	}
	venv := filepath.Join(dir, "venv")
	if !fileExists(qwenPython()) {
		if err := run("Getting Python 3.12", "venv", "--python", "3.12", venv); err != nil {
			return err
		}
	}
	// PyTorch built for this PC's NVIDIA driver (uv picks the CUDA build), then Qwen3-TTS
	err := run("Installing PyTorch for your GPU and Qwen3-TTS (several GB, takes a while)",
		"pip", "install", "--python", qwenPython(), "--torch-backend", "auto", "torch", "qwen-tts", "soundfile", "numpy")
	if err != nil {
		// an older uv without --torch-backend: the CUDA 12.8 build of PyTorch first, then the rest
		if err2 := run("Installing PyTorch (CUDA 12.8)", "pip", "install", "--python", qwenPython(), "torch",
			"--index-url", "https://download.pytorch.org/whl/cu128"); err2 != nil {
			return err
		}
		if err2 := run("Installing Qwen3-TTS", "pip", "install", "--python", qwenPython(), "qwen-tts", "soundfile", "numpy"); err2 != nil {
			return err2
		}
	}
	// check that PyTorch sees the GPU
	qwenSetProgress("Checking the GPU", 0, 0)
	chk := exec.Command(qwenPython(), "-c", "import torch,sys;print(torch.__version__, torch.cuda.is_available(), torch.cuda.get_device_name(0) if torch.cuda.is_available() else '')")
	hideWindow(chk)
	out, err := chk.CombinedOutput()
	if lf != nil {
		fmt.Fprintf(lf, "\n> GPU check\n%s\n", out)
	}
	if err != nil {
		return fmt.Errorf("PyTorch didn't load: %s", truncate(string(out), 400))
	}
	if !strings.Contains(string(out), "True") {
		return fmt.Errorf("PyTorch is installed but doesn't see an NVIDIA GPU (%s). Qwen3-TTS needs one; update the NVIDIA driver and install again", strings.TrimSpace(string(out)))
	}
	_ = os.WriteFile(filepath.Join(dir, "installed.ok"), []byte(strings.TrimSpace(string(out))+"\n"), 0o644)
	logf("Qwen3-TTS installed: %s", strings.TrimSpace(string(out)))
	return nil
}

// runQwen: the server runs while Qwen3-TTS is the voice engine (restarted if it dies, 3 tries).
func runQwen() {
	time.Sleep(3 * time.Second)
	for {
		c := C()
		qwMu.Lock()
		running := qwCmd != nil && qwCmd.ProcessState == nil
		busy, fails := qwInstalling, qwFails
		qwMu.Unlock()
		want := c.TTSEngine == "qwen3tts" && qwenInstalled()
		if want && !running && !busy && fails < 3 {
			if err := startQwen(); err != nil {
				logf("Qwen3-TTS: %v", err)
			}
		}
		if !want && running {
			stopQwen()
		}
		time.Sleep(10 * time.Second)
	}
}

func startQwen() error {
	dir := qwenDir()
	if err := os.WriteFile(qwenServerPath(), qwenServerPy, 0o644); err != nil {
		return err
	}
	port := C().Qwen3TTSPort
	if port == 0 {
		port = 8890
	}
	cmd := exec.Command(qwenPython(), qwenServerPath(), "--port", fmt.Sprint(port), "--model", qwenModelID())
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HF_HOME="+filepath.Join(dir, "hf"), "PYTHONUNBUFFERED=1", "PYTHONIOENCODING=utf-8")
	hideWindow(cmd)
	lf, _ := os.OpenFile(filepath.Join(dir, "server.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if lf != nil {
		cmd.Stdout, cmd.Stderr = lf, lf
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	bindToViceNet(cmd)
	qwMu.Lock()
	qwCmd, qwErr, qwStarted = cmd, "", time.Now()
	qwMu.Unlock()
	logf("Qwen3-TTS starting (%s on %s)", qwenModelID(), qwenURL())
	go func() {
		err := cmd.Wait()
		if lf != nil {
			lf.Close()
		}
		qwMu.Lock()
		if qwCmd == cmd {
			qwFails++
			b, _ := os.ReadFile(filepath.Join(dir, "server.log"))
			qwErr = fmt.Sprintf("the Qwen3-TTS server stopped (%v): %s", err, truncate(lastLines(string(b), 4), 400))
			qwCmd = nil
		}
		qwMu.Unlock()
	}()
	return nil
}

func stopQwen() {
	qwMu.Lock()
	cmd := qwCmd
	qwCmd = nil
	qwMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// ---- references

// qwenRefFiles: the WAV files behind a sample key ("npc:<key>" or "game:<voice>").
func qwenRefFiles(sk string) []string {
	switch {
	case strings.HasPrefix(sk, "npc:"):
		p := filepath.Join(voicesDir(), "npc", npcFileKey(strings.TrimPrefix(sk, "npc:"))+".wav")
		if fileExists(p) {
			return []string{p}
		}
	case strings.HasPrefix(sk, "game:"):
		return sampleFiles(strings.TrimPrefix(sk, "game:"))
	}
	return nil
}

// qwenReference: one joined reference WAV (up to 12 s) for the sample key, and its transcript ("" while there's
// none: the speaker embedding alone). Both are cached in qwen3tts\refs, named by the files they come from.
func qwenReference(sk string) (string, string, error) {
	files := qwenRefFiles(sk)
	if len(files) == 0 {
		return "", "", errors.New("no reference recording for " + sk)
	}
	h := sha1.New()
	for _, f := range files {
		st, err := os.Stat(f)
		if err == nil {
			fmt.Fprintf(h, "%s|%d|%d;", f, st.Size(), st.ModTime().UnixNano())
		}
	}
	id := hex.EncodeToString(h.Sum(nil))[:16]
	refs := filepath.Join(qwenDir(), "refs")
	_ = os.MkdirAll(refs, 0o755)
	wav := filepath.Join(refs, id+".wav")
	if !fileExists(wav) {
		b, _, err := referenceWAV(files, 12)
		if err != nil {
			return "", "", err
		}
		if err := os.WriteFile(wav, b, 0o644); err != nil {
			return "", "", err
		}
	}
	txt := filepath.Join(refs, id+".txt")
	if b, err := os.ReadFile(txt); err == nil {
		return wav, strings.TrimSpace(string(b)), nil
	}
	// the transcript, once, in the background (this line goes out with the speaker embedding alone)
	qwMu.Lock()
	busy := qwTranscribing[id]
	qwTranscribing[id] = true
	qwMu.Unlock()
	if !busy {
		go func() {
			b, err := os.ReadFile(wav)
			if err != nil {
				return
			}
			p, err := parseWAV(b)
			if err != nil {
				return
			}
			t, err := transcribe(resample(p, 16000))
			if err == nil && len(strings.TrimSpace(t)) >= 4 {
				_ = os.WriteFile(txt, []byte(strings.TrimSpace(t)+"\n"), 0o644)
			} else {
				qwMu.Lock()
				delete(qwTranscribing, id) // retried on a later line
				qwMu.Unlock()
			}
		}()
	}
	return wav, "", nil
}

// qwenFirstReference: any reference there is (for the test line).
func qwenFirstReference() string {
	if m, _ := filepath.Glob(filepath.Join(voicesDir(), "npc", "*.wav")); len(m) > 0 {
		return "npc:" + strings.TrimSuffix(filepath.Base(m[0]), ".wav")
	}
	dirs, _ := os.ReadDir(filepath.Join(voicesDir(), "game"))
	for _, d := range dirs {
		if d.IsDir() && len(sampleFiles(d.Name())) > 0 {
			return "game:" + d.Name()
		}
	}
	return ""
}

// qwenSpeech: one line in the voice of the reference behind sk.
func qwenSpeech(text, sk string) (*PCM, error) {
	wav, refText, err := qwenReference(sk)
	if err != nil {
		return nil, err
	}
	lang := strings.TrimSpace(C().Qwen3TTSLanguage)
	if lang == "" {
		lang = "English"
	}
	body, _ := json.Marshal(map[string]any{"text": text, "ref_audio": wav, "ref_text": refText, "language": lang, "key": sk})
	cl := &http.Client{Timeout: 60 * time.Second}
	resp, err := cl.Post(qwenURL()+"/clone", "application/json", bytes.NewReader(body))
	if err != nil {
		if !qwenInstalled() {
			return nil, errors.New("Qwen3-TTS isn't installed (Voices page > Qwen3-TTS > Install)")
		}
		return nil, fmt.Errorf("the Qwen3-TTS server isn't answering yet: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		_ = json.Unmarshal(b, &e)
		return nil, fmt.Errorf("Qwen3-TTS HTTP %d: %s", resp.StatusCode, firstNonEmpty(e.Error, truncate(string(b), 200)))
	}
	return parseWAV(b)
}
