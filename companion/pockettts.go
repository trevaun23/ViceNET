package main

import (
	"bytes"
	"crypto/sha1"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Pocket-TTS (2.1.14): Kyutai's small text-to-speech model (MIT, github.com/kyutai-labs/pocket-tts). It runs on the
// CPU, so it needs no GPU and leaves the video card to the game, and it can clone a voice from a short recording.
//
//   - Picking it as the voice engine sets everything up: ViceNet downloads uv (Astral's Python installer) into
//     ViceNet\pockettts, which fetches its own Python 3.12, then the CPU build of PyTorch and the pocket-tts
//     package. The model is fetched from Hugging Face during the setup too, so the first line doesn't wait for it.
//   - Then ViceNet listens to each of Pocket TTS's own English voices once and measures its pitch, so men get
//     men's voices and women get women's voices (Kyutai doesn't say which is which).
//   - The server (pockettts_server.py, written next to it) runs on 127.0.0.1 while Pocket-TTS is the voice engine,
//     uses 2 CPU cores by default, and stops with ViceNet.
//   - "Clone voices" on: someone with a reference recording (voices\npc\<key>.wav, or their recorded game voice)
//     speaks in a clone of it; ViceNet records samples in the background for the rest. Off, or no recording yet:
//     one of Pocket TTS's own voices, matched to them, and it stays theirs.
//   - Nothing is installed anywhere else on the PC; deleting ViceNet\pockettts removes it.

//go:embed pockettts_server.py
var pocketServerPy []byte

// Pocket TTS's own English voices (the docs list them; 6 more are for other languages and aren't used).
var pocketStockVoices = []string{"alba", "anna", "azelma", "bill_boerst", "caro_davy", "charles", "cosette", "eponine",
	"eve", "fantine", "george", "jane", "jean", "javert", "marius", "mary", "michael", "paul", "peter_yearsley",
	"stuart_bell", "vera"}

var (
	ptMu         sync.Mutex
	ptCmd        *exec.Cmd
	ptErr        string
	ptInstalling bool
	ptFails      int
	ptProgress   struct {
		Step  string `json:"step"`
		Done  int64  `json:"done"`
		Total int64  `json:"total"`
	}
	ptPitch   map[string]float64 // stock voice -> median pitch (Hz), measured once
	ptMeasure bool
	ptCloning bool // the running server has the voice-cloning weights
)

// pocketCloneOn: cloning is wanted and the server can do it.
func pocketCloneOn() bool {
	ptMu.Lock()
	defer ptMu.Unlock()
	return C().PocketTTSClone && ptCloning
}

func pocketEnv(dir string) []string {
	env := []string{"HF_HOME=" + filepath.Join(dir, "hf"), "PYTHONUNBUFFERED=1", "PYTHONIOENCODING=utf-8"}
	if t := strings.TrimSpace(C().HFToken); t != "" {
		env = append(env, "HF_TOKEN="+t)
	}
	return env
}

func pocketDir() string        { return filepath.Join(baseDir, "pockettts") }
func pocketPython() string     { return filepath.Join(pocketDir(), "venv", "Scripts", "python.exe") }
func pocketServerPath() string { return filepath.Join(pocketDir(), "server.py") }
func pocketPitchPath() string  { return filepath.Join(pocketDir(), "voices.json") }

// pocketUV: Qwen3-TTS's copy of uv when it's there, otherwise Pocket-TTS's own.
func pocketUV() string {
	if fileExists(qwenUV()) {
		return qwenUV()
	}
	return filepath.Join(pocketDir(), "uv", "uv.exe")
}

func pocketInstalled() bool {
	_, err := os.Stat(filepath.Join(pocketDir(), "installed.ok"))
	return err == nil && fileExists(pocketPython())
}

func pocketURL() string {
	p := C().PocketTTSPort
	if p == 0 {
		p = 8891
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p)
}

func pocketSetProgress(step string, done, total int64) {
	ptMu.Lock()
	ptProgress.Step, ptProgress.Done, ptProgress.Total = step, done, total
	ptMu.Unlock()
}

func pocketHealth() map[string]any {
	cl := &http.Client{Timeout: 2 * time.Second}
	resp, err := cl.Get(pocketURL() + "/health")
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

func pocketReady() bool {
	h := pocketHealth()
	return h != nil && h["ready"] == true
}

func pocketStatus() map[string]any {
	c := C()
	ptMu.Lock()
	running := ptCmd != nil && ptCmd.ProcessState == nil
	out := map[string]any{"installed": pocketInstalled(), "installing": ptInstalling, "running": running, "error": ptErr,
		"progress": ptProgress, "url": pocketURL(), "windows": runtimeIsWindows, "clone": c.PocketTTSClone,
		"threads": c.PocketTTSThreads, "measuring": ptMeasure, "voices_measured": len(ptPitch), "has_token": c.HFToken != "", "harvest": c.HarvestSamples, "library": len(pocketLibrary())}
	ptMu.Unlock()
	if h := pocketHealth(); h != nil {
		out["ready"], out["server"] = h["ready"], h
		if e, _ := h["error"].(string); e != "" {
			out["error"] = e
		}
	}
	state := "not installed"
	switch {
	case out["installing"] == true:
		state = "setting up"
	case out["ready"] == true:
		state = "ready"
	case running:
		state = "loading the model"
	case pocketInstalled():
		state = "installed (starts when Pocket-TTS is the voice engine)"
	}
	out["state"] = state
	return out
}

// installPocket: the whole setup, in the background.
func installPocket() error {
	ptMu.Lock()
	if ptInstalling {
		ptMu.Unlock()
		return errors.New("already setting up")
	}
	ptInstalling, ptErr = true, ""
	ptMu.Unlock()
	go func() {
		err := doInstallPocket()
		ptMu.Lock()
		ptInstalling = false
		ptFails = 0
		if err != nil {
			ptErr = err.Error()
		}
		ptMu.Unlock()
		pocketSetProgress("", 0, 0)
		if err != nil {
			logf("Pocket-TTS setup: %v", err)
			publish("system", "", "Pocket-TTS setup failed: "+err.Error(), nil)
		} else {
			publish("system", "", "Pocket-TTS is set up", nil)
		}
	}()
	return nil
}

func doInstallPocket() error {
	if !runtimeIsWindows {
		return errors.New("the installer is for Windows")
	}
	dir := pocketDir()
	_ = os.MkdirAll(dir, 0o755)
	lf, _ := os.Create(filepath.Join(dir, "install.log"))
	if lf != nil {
		defer lf.Close()
	}
	uv := pocketUV()
	if !fileExists(uv) {
		zipPath := filepath.Join(dir, "uv.zip")
		if err := downloadP("https://github.com/astral-sh/uv/releases/latest/download/uv-x86_64-pc-windows-msvc.zip",
			zipPath, "Downloading uv (Python installer)", "", pocketSetProgress); err != nil {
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
			return errors.New("uv.exe wasn't in the download")
		}
	}
	env := append(append(os.Environ(),
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(dir, "python"),
		"UV_CACHE_DIR="+filepath.Join(dir, "uv-cache"),
		"UV_LINK_MODE=copy"), pocketEnv(dir)...)
	logged := func(step string, cmd *exec.Cmd) (string, error) {
		pocketSetProgress(step, 0, 0)
		cmd.Dir, cmd.Env = dir, env
		hideWindow(cmd)
		var out bytes.Buffer
		w := io.Writer(&out)
		if lf != nil {
			fmt.Fprintf(lf, "\n> %s\n", strings.Join(cmd.Args, " "))
			w = io.MultiWriter(&out, lf)
		}
		cmd.Stdout, cmd.Stderr = w, w
		err := cmd.Run()
		if err != nil {
			return out.String(), fmt.Errorf("%s: %v: %s", step, err, truncate(lastLines(out.String(), 4), 500))
		}
		return out.String(), nil
	}
	if !fileExists(pocketPython()) {
		if _, err := logged("Getting Python 3.12", exec.Command(uv, "venv", "--python", "3.12", filepath.Join(dir, "venv"))); err != nil {
			return err
		}
	}
	// the CPU build of PyTorch (the game keeps the GPU), then Pocket TTS
	_, err := logged("Installing PyTorch (CPU) and Pocket-TTS (about 1 GB)",
		exec.Command(uv, "pip", "install", "--python", pocketPython(), "--torch-backend", "cpu", "pocket-tts", "numpy", "soundfile"))
	if err != nil {
		// an older uv without --torch-backend
		if _, err2 := logged("Installing PyTorch (CPU) and Pocket-TTS (about 1 GB)", exec.Command(uv, "pip", "install", "--python", pocketPython(),
			"pocket-tts", "numpy", "soundfile", "--extra-index-url", "https://download.pytorch.org/whl/cpu", "--index-strategy", "unsafe-best-match")); err2 != nil {
			return err2
		}
	}
	// the model, now, so the first line in game doesn't wait for the download
	out, err := logged("Downloading the Pocket-TTS model",
		exec.Command(pocketPython(), "-c", "import torch;from pocket_tts import TTSModel;m=TTSModel.load_model();m.get_state_for_audio_prompt('alba');print('ok',torch.__version__,m.sample_rate)"))
	if err != nil {
		return err
	}
	if !strings.Contains(out, "ok ") {
		return fmt.Errorf("Pocket-TTS didn't load: %s", truncate(lastLines(out, 4), 400))
	}
	_ = os.WriteFile(filepath.Join(dir, "installed.ok"), []byte(strings.TrimSpace(lastLines(out, 1))+"\n"), 0o644)
	logf("Pocket-TTS installed: %s", strings.TrimSpace(lastLines(out, 1)))
	return nil
}

// runPocket: the server runs while Pocket-TTS is the voice engine (restarted if it dies, 3 tries). Picking the
// engine before it's set up starts the setup.
func runPocket() {
	time.Sleep(3 * time.Second)
	loadPocketPitch()
	for {
		c := C()
		ptMu.Lock()
		running := ptCmd != nil && ptCmd.ProcessState == nil
		busy, fails := ptInstalling, ptFails
		ptMu.Unlock()
		on := c.TTSEngine == "pockettts"
		ptMu.Lock()
		failed := ptErr != ""
		ptMu.Unlock()
		if on && !pocketInstalled() && !busy && fails == 0 && !failed && runtimeIsWindows {
			_ = installPocket()
		}
		want := on && pocketInstalled()
		if want && !running && !busy && fails < 3 {
			if err := startPocket(); err != nil {
				logf("Pocket-TTS: %v", err)
			}
		}
		if want && running {
			h := pocketHealth()
			ptMu.Lock()
			ptCloning = h != nil && h["ready"] == true && h["cloning"] == true
			ptMu.Unlock()
			measurePocketVoices()
		} else {
			ptMu.Lock()
			ptCloning = false
			ptMu.Unlock()
		}
		if !want && running {
			stopPocket()
		}
		time.Sleep(10 * time.Second)
	}
}

// pocketRepair (2.1.17): soundfile, which Pocket TTS needs for any recording that isn't a 16-bit WAV (2.1.14's
// setup didn't install it: "soundfile is required to read non-WAV or non-16-bit WAV audio files"). Once.
func pocketRepair() {
	dir := pocketDir()
	mark := filepath.Join(dir, "soundfile.ok")
	if fileExists(mark) || !fileExists(pocketUV()) {
		return
	}
	pocketSetProgress("Adding soundfile to Pocket-TTS", 0, 0)
	defer pocketSetProgress("", 0, 0)
	cmd := exec.Command(pocketUV(), "pip", "install", "--python", pocketPython(), "soundfile")
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "UV_PYTHON_INSTALL_DIR="+filepath.Join(dir, "python"),
		"UV_CACHE_DIR="+filepath.Join(dir, "uv-cache"), "UV_LINK_MODE=copy"), pocketEnv(dir)...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if lf, e := os.OpenFile(filepath.Join(dir, "install.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); e == nil {
		fmt.Fprintf(lf, "\n> repair: uv pip install soundfile\n%s\n", out)
		lf.Close()
	}
	if err != nil {
		logf("Pocket-TTS: adding soundfile failed: %v: %s", err, truncate(lastLines(string(out), 3), 300))
		return
	}
	_ = os.WriteFile(mark, []byte("ok\n"), 0o644)
	logf("Pocket-TTS: soundfile added")
}

func startPocket() error {
	pocketRepair()
	dir := pocketDir()
	if err := os.WriteFile(pocketServerPath(), pocketServerPy, 0o644); err != nil {
		return err
	}
	c := C()
	port := c.PocketTTSPort
	if port == 0 {
		port = 8891
	}
	th := c.PocketTTSThreads
	if th <= 0 {
		th = 2
	}
	cmd := exec.Command(pocketPython(), pocketServerPath(), "--port", fmt.Sprint(port), "--threads", fmt.Sprint(th))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), pocketEnv(dir)...)
	hideWindow(cmd)
	lf, _ := os.OpenFile(filepath.Join(dir, "server.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if lf != nil {
		cmd.Stdout, cmd.Stderr = lf, lf
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	bindToViceNet(cmd)
	ptMu.Lock()
	ptCmd, ptErr = cmd, ""
	ptMu.Unlock()
	logf("Pocket-TTS starting on %s (%d CPU threads)", pocketURL(), th)
	go func() {
		err := cmd.Wait()
		if lf != nil {
			lf.Close()
		}
		ptMu.Lock()
		if ptCmd == cmd {
			ptFails++
			b, _ := os.ReadFile(filepath.Join(dir, "server.log"))
			ptErr = fmt.Sprintf("the Pocket-TTS server stopped (%v): %s", err, truncate(lastLines(string(b), 4), 400))
			ptCmd = nil
		}
		ptMu.Unlock()
	}()
	return nil
}

func stopPocket() {
	ptMu.Lock()
	cmd := ptCmd
	ptCmd = nil
	ptMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// ---- the stock voices: which are men's and which are women's (measured, not guessed)

func loadPocketPitch() {
	b, err := os.ReadFile(pocketPitchPath())
	if err != nil {
		return
	}
	var m map[string]float64
	if json.Unmarshal(b, &m) == nil {
		ptMu.Lock()
		ptPitch = m
		ptMu.Unlock()
	}
}

// measurePocketVoices: once, when the server is ready: a short line in each stock voice, and its pitch.
func measurePocketVoices() {
	ptMu.Lock()
	if ptMeasure || len(ptPitch) >= len(pocketStockVoices) {
		ptMu.Unlock()
		return
	}
	ptMeasure = true
	ptMu.Unlock()
	go func() {
		defer func() { ptMu.Lock(); ptMeasure = false; ptMu.Unlock() }()
		if !pocketReady() {
			return
		}
		m := map[string]float64{}
		ptMu.Lock()
		for k, v := range ptPitch {
			m[k] = v
		}
		ptMu.Unlock()
		for i, v := range pocketStockVoices {
			if _, ok := m[v]; ok {
				continue
			}
			pocketSetProgress(fmt.Sprintf("Listening to Pocket-TTS's voices (%d of %d)", i+1, len(pocketStockVoices)), int64(i), int64(len(pocketStockVoices)))
			p, err := pocketSpeak("Hey, how's it going? I was just about to head out for the night.", v)
			if err != nil {
				logf("Pocket-TTS voice %s: %v", v, err)
				continue
			}
			m[v] = medianF0(p)
			ptMu.Lock()
			ptPitch = m
			ptMu.Unlock()
		}
		pocketSetProgress("", 0, 0)
		if b, err := json.MarshalIndent(m, "", " "); err == nil {
			_ = os.WriteFile(pocketPitchPath(), b, 0o644)
		}
		logf("Pocket-TTS: measured %d voices", len(m))
	}()
}

// pocketPool: the stock voices for a man or a woman. Until they're measured: all of them.
func pocketPool(male bool) []string {
	ptMu.Lock()
	defer ptMu.Unlock()
	var out []string
	for _, v := range pocketStockVoices {
		f0, ok := ptPitch[v]
		if !ok || f0 <= 0 {
			continue
		}
		if (male && f0 < 160) || (!male && f0 >= 160) {
			out = append(out, "pvoice:"+v)
		}
	}
	if len(out) == 0 {
		for _, v := range pocketStockVoices {
			out = append(out, "pvoice:"+v)
		}
	}
	sort.Strings(out)
	return out
}

// pocketVoiceFor: someone's Pocket-TTS voice: a clone of their recording (when cloning is on and there is one),
// otherwise a stock voice picked from their key, the same every time.
func pocketVoiceFor(n NPC) string {
	sex := map[bool]string{true: "m", false: "f"}[n.Male]
	if pocketCloneOn() {
		if sk, _ := referenceFor(n); sk != "" {
			return "pref:" + sex + ":" + sk
		}
		// (2.1.19) not recorded yet: a clone of one of ViceNet's bundled voice recordings (American voices made for
		// Vice City people) of their sex and near their age, not one of Pocket TTS's own voices, which are almost
		// all British (they come from UK speech recordings): everyone a friend brought sounded British
		if id := pocketLibraryFor(n); id != "" {
			return "pref:" + sex + ":lib:" + id
		}
	}
	pool := pocketPool(n.Male)
	h := fnv.New32a()
	h.Write([]byte(firstNonEmpty(n.Key, n.Name)))
	return pool[int(h.Sum32()%uint32(len(pool)))]
}

// pocketLibrary (2.1.19): the bundled voice recordings (voices\bundled\designed.json and its WAVs) Pocket-TTS
// can clone for people who haven't been recorded yet. Accents that aren't from around here are left out.
type pocketLibVoice struct {
	ID   string
	Male bool
	Age  int
	Path string
}

var (
	ptLibOnce sync.Once
	ptLib     []pocketLibVoice
)

func pocketLibrary() []pocketLibVoice {
	ptLibOnce.Do(func() {
		b, err := os.ReadFile(filepath.Join(voicesDir(), "bundled", "designed.json"))
		if err != nil {
			return
		}
		var d struct {
			Voices []struct {
				VoiceID string `json:"voice_id"`
				Male    bool   `json:"male"`
				Age     int    `json:"age"`
				Accent  string `json:"accent"`
			} `json:"voices"`
		}
		if json.Unmarshal(b, &d) != nil {
			return
		}
		for _, v := range d.Voices {
			switch strings.ToLower(v.Accent) {
			case "", "southern", "cuban", "valley girl", "miami", "florida", "latino", "hispanic", "new york":
			default:
				continue // british, polish...: not the people of Leonida
			}
			p := filepath.Join(voicesDir(), "bundled", "library", filepath.Base(v.VoiceID)+".wav")
			if fileExists(p) {
				ptLib = append(ptLib, pocketLibVoice{v.VoiceID, v.Male, v.Age, p})
			}
		}
		sort.Slice(ptLib, func(i, j int) bool { return ptLib[i].ID < ptLib[j].ID })
	})
	return ptLib
}

// pocketLibraryFor: one of the bundled voices for this person: their sex, one of the three closest in age,
// picked from their key (the same one every time).
func pocketLibraryFor(n NPC) string {
	var same []pocketLibVoice
	for _, v := range pocketLibrary() {
		if v.Male == n.Male {
			same = append(same, v)
		}
	}
	if len(same) == 0 {
		return ""
	}
	age := ageOf(n)
	if age <= 0 {
		age = 35
	}
	sort.SliceStable(same, func(i, j int) bool { return absInt(same[i].Age-age) < absInt(same[j].Age-age) })
	if len(same) > 3 {
		same = same[:3]
	}
	h := fnv.New32a()
	h.Write([]byte(firstNonEmpty(n.Key, n.Name)))
	return same[int(h.Sum32()%uint32(len(same)))].ID
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// pocketVoiceRank: their own recording (2) beats a bundled voice (1) beats a Pocket TTS stock voice (0).
func pocketVoiceRank(v string) int {
	switch {
	case strings.Contains(v, ":lib:"):
		return 1
	case strings.HasPrefix(v, "pref:"):
		return 2
	}
	return 0
}

// pocketRefWAV: up to 12 s of someone's recordings in one WAV (cached in pockettts\refs).
func pocketRefWAV(sk string) (string, error) {
	files := qwenRefFiles(sk)
	if id, ok := strings.CutPrefix(sk, "lib:"); ok {
		files = nil
		for _, v := range pocketLibrary() {
			if v.ID == id {
				files = []string{v.Path}
			}
		}
	}
	if len(files) == 0 {
		return "", errors.New("no reference recording for " + sk)
	}
	h := sha1.New()
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			fmt.Fprintf(h, "%s|%d|%d;", f, st.Size(), st.ModTime().UnixNano())
		}
	}
	refs := filepath.Join(pocketDir(), "refs")
	_ = os.MkdirAll(refs, 0o755)
	wav := filepath.Join(refs, hex.EncodeToString(h.Sum(nil))[:16]+".wav")
	if !fileExists(wav) {
		b, _, err := referenceWAV(files, 12)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(wav, b, 0o644); err != nil {
			return "", err
		}
	}
	return wav, nil
}

// pocketSpeech: one line. "pref:<m|f>:<sample key>" clones their recording (a stock voice if that fails),
// "pvoice:<name>" is a stock voice; anything else (a voice you set by hand) is passed on as it is.
func pocketSpeech(text, voice string) (*PCM, error) {
	if rest, ok := strings.CutPrefix(voice, "pref:"); ok {
		male, sk := !strings.HasPrefix(rest, "f:"), rest
		if len(rest) > 2 && rest[1] == ':' {
			sk = rest[2:]
		}
		wav, err := pocketRefWAV(sk)
		if err == nil {
			var p *PCM
			if p, err = pocketSpeak(text, wav); err == nil {
				return p, nil
			}
		}
		logf("Pocket-TTS clone of %s: %v (a stock voice for this line)", sk, err)
		pool := pocketPool(male)
		hh := fnv.New32a()
		hh.Write([]byte(sk))
		voice = pool[int(hh.Sum32()%uint32(len(pool)))]
	}
	name := strings.TrimPrefix(voice, "pvoice:")
	if !isPocketStock(name) && !fileExists(name) {
		// (2.1.17) a voice from another engine (an override like "Ashley", a Windows voice): not something Pocket
		// TTS has. A stock voice instead, the same one for that name every time.
		pool := pocketPool(pocketMale(voice))
		hh := fnv.New32a()
		hh.Write([]byte(name))
		name = strings.TrimPrefix(pool[int(hh.Sum32()%uint32(len(pool)))], "pvoice:")
	}
	return pocketSpeak(text, name)
}

// pocketUsable: a voice Pocket-TTS can speak with (a stock voice, a clone, or a WAV file).
func pocketUsable(voice string) bool {
	if strings.HasPrefix(voice, "pref:") {
		return true
	}
	v := strings.TrimPrefix(voice, "pvoice:")
	return isPocketStock(v) || fileExists(v)
}

func isPocketStock(name string) bool {
	for _, v := range pocketStockVoices {
		if v == name {
			return true
		}
	}
	return false
}

// pocketMale: whether a Pocket-TTS voice is a man's (for the Windows voice used while it isn't ready).
func pocketMale(voice string) bool {
	if rest, ok := strings.CutPrefix(voice, "pref:"); ok {
		return !strings.HasPrefix(rest, "f:")
	}
	ptMu.Lock()
	f0, ok := ptPitch[strings.TrimPrefix(voice, "pvoice:")]
	ptMu.Unlock()
	return !ok || f0 <= 0 || f0 < 160
}

var errPocketNotUp = errors.New("Pocket-TTS isn't ready yet")

func pocketSpeak(text, voice string) (*PCM, error) {
	if voice == "" {
		voice = "alba"
	}
	body, _ := json.Marshal(map[string]any{"text": text, "voice": voice})
	cl := &http.Client{Timeout: 60 * time.Second}
	resp, err := cl.Post(pocketURL()+"/speak", "application/json", bytes.NewReader(body))
	if err != nil {
		if !pocketInstalled() {
			return nil, fmt.Errorf("%w: it's still being set up (LLM Roles & Providers > Text-to-speech shows the progress)", errPocketNotUp)
		}
		return nil, fmt.Errorf("%w: the server isn't answering (%v)", errPocketNotUp, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode != 200 {
		var e struct{ Error string }
		_ = json.Unmarshal(b, &e)
		if resp.StatusCode == 503 {
			return nil, fmt.Errorf("%w: %s", errPocketNotUp, e.Error)
		}
		return nil, fmt.Errorf("Pocket-TTS HTTP %d: %s", resp.StatusCode, firstNonEmpty(e.Error, truncate(string(b), 200)))
	}
	return parseWAV(b)
}

func webPocket(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/pockettts", func(w http.ResponseWriter, r *http.Request) { ok(w, pocketStatus()) })
	mux.HandleFunc("POST /api/fw/pockettts/install", func(w http.ResponseWriter, r *http.Request) {
		ptMu.Lock()
		ptErr, ptFails = "", 0
		ptMu.Unlock()
		if err := installPocket(); err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, pocketStatus())
	})
	mux.HandleFunc("POST /api/fw/pockettts/settings", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Clone   *bool   `json:"clone"`
			Threads int     `json:"threads"`
			HFToken *string `json:"hf_token"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		was, wasTok := C().PocketTTSThreads, C().HFToken
		updateConfig(func(c *Config) {
			if in.HFToken != nil && !strings.Contains(*in.HFToken, "••••") {
				c.HFToken = strings.TrimSpace(*in.HFToken)
			}
			if in.Clone != nil {
				c.PocketTTSClone = *in.Clone
			}
			if in.Threads >= 1 && in.Threads <= 16 {
				c.PocketTTSThreads = in.Threads
			}
		})
		if C().PocketTTSThreads != was || C().HFToken != wasTok {
			stopPocket() // started again with the new thread count, or to fetch the cloning weights with the token
			ptMu.Lock()
			ptFails = 0
			ptMu.Unlock()
		}
		ok(w, pocketStatus())
	})
	mux.HandleFunc("POST /api/fw/pockettts/restart", func(w http.ResponseWriter, r *http.Request) {
		stopPocket()
		ptMu.Lock()
		ptFails, ptErr = 0, ""
		ptMu.Unlock()
		ok(w, pocketStatus())
	})
}
