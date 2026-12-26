package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The bundled local Whisper: whisper.cpp's server (MIT, github.com/ggml-org/whisper.cpp) in
// ViceNet\whisper\, started together with ViceNet.exe and stopped with it. Install it with one click on
// the dashboard's Whisper page (or from install.bat): ViceNet downloads the Windows build from the latest
// whisper.cpp release and a ggml model from huggingface.co/ggerganov/whisper.cpp.
// It serves the OpenAI-compatible path, so speech-to-text uses it like any other provider ("whisper_local").

type WhisperModel struct {
	File   string `json:"file"`
	Label  string `json:"label"`
	SizeMB int    `json:"size_mb"`
	SHA256 string `json:"sha256,omitempty"`
}

var whisperModels = []WhisperModel{
	{File: "ggml-tiny.en.bin", Label: "tiny.en: fastest, least accurate (English)", SizeMB: 75},
	{File: "ggml-base.en.bin", Label: "base.en: fast, good for short commands (English) - recommended", SizeMB: 142, SHA256: "a03779c86df3323075f5e796cb2ce5029f00ec8869eee3fdfb897afe36c6d002"},
	{File: "ggml-small.en.bin", Label: "small.en: more accurate, slower (English)", SizeMB: 466},
	{File: "ggml-base.bin", Label: "base: multilingual", SizeMB: 142},
	{File: "ggml-small.bin", Label: "small: multilingual, more accurate", SizeMB: 466},
	{File: "ggml-large-v3-turbo-q5_0.bin", Label: "large-v3-turbo (q5): best accuracy, needs a fast CPU or the GPU build", SizeMB: 547},
}

var (
	whMu       sync.Mutex
	whCmd      *exec.Cmd
	whState    = "not installed"
	whErr      string
	whProgress struct {
		Step  string  `json:"step"`
		Done  int64   `json:"done"`
		Total int64   `json:"total"`
		Pct   float64 `json:"pct"`
	}
	whInstalling bool
	whFails      int
	whStarted    time.Time
)

func whisperDir() string { return filepath.Join(baseDir, "whisper") }

func whisperExe() string {
	name := "whisper-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var found string
	_ = filepath.Walk(filepath.Join(whisperDir(), "bin"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.EqualFold(info.Name(), name) && found == "" {
			found = p
		}
		return nil
	})
	return found
}

func whisperModelPath() string {
	m := C().WhisperModel
	if m == "" {
		m = "ggml-base.en.bin"
	}
	return filepath.Join(whisperDir(), "models", filepath.Base(m))
}

func whisperInstalled() bool {
	st, err := os.Stat(whisperModelPath())
	return whisperExe() != "" && err == nil && st.Size() > 10<<20
}

func whisperURL() string {
	p := C().WhisperPort
	if p == 0 {
		p = 8178
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p)
}

func whisperStatus() map[string]any {
	whMu.Lock()
	defer whMu.Unlock()
	running := whCmd != nil && whCmd.ProcessState == nil
	state := whState
	if !whInstalling {
		switch {
		case running:
			state = "running"
		case whisperInstalled():
			state = "installed, not running"
		case whisperExe() != "":
			state = "server installed, model missing"
		default:
			state = "not installed"
		}
	}
	c := C()
	return map[string]any{"state": state, "running": running, "installing": whInstalling, "error": whErr, "progress": whProgress,
		"exe": whisperExe(), "model": whisperModelPath(), "url": whisperURL() + "/v1", "auto_start": c.WhisperAutoStart,
		"models": whisperModels, "selected_model": c.WhisperModel, "gpu": c.WhisperGPU, "in_use": c.STTProvider == "whisper_local",
		"windows": runtime.GOOS == "windows", "uptime_s": int(time.Since(whStarted).Seconds())}
}

// runWhisper starts the server with ViceNet and restarts it if it dies (while it's the speech provider).
func runWhisper() {
	time.Sleep(2 * time.Second)
	for {
		c := C()
		whMu.Lock()
		running := whCmd != nil && whCmd.ProcessState == nil
		busy := whInstalling
		fails := whFails
		whMu.Unlock()
		if !running && !busy && c.WhisperAutoStart && whisperInstalled() && fails < 3 {
			if err := startWhisper(); err != nil {
				logf("local Whisper: %v", err)
			}
		}
		time.Sleep(10 * time.Second)
	}
}

func startWhisper() error {
	exe := whisperExe()
	if exe == "" {
		return errors.New("whisper-server isn't installed (Whisper page > Install)")
	}
	model := whisperModelPath()
	if _, err := os.Stat(model); err != nil {
		return errors.New("the model " + filepath.Base(model) + " isn't downloaded")
	}
	port := C().WhisperPort
	if port == 0 {
		port = 8178
	}
	threads := runtime.NumCPU() / 2
	if threads < 2 {
		threads = 2
	}
	if threads > 8 {
		threads = 8
	}
	args := []string{"-m", model, "--host", "127.0.0.1", "--port", fmt.Sprint(port),
		"--inference-path", "/v1/audio/transcriptions", "-t", fmt.Sprint(threads)}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	hideWindow(cmd)
	lf, _ := os.OpenFile(filepath.Join(whisperDir(), "server.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if lf != nil {
		cmd.Stdout, cmd.Stderr = lf, lf
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	bindToViceNet(cmd) // closes with ViceNet even if ViceNet crashes
	whMu.Lock()
	whCmd = cmd
	whErr = ""
	whStarted = time.Now()
	whMu.Unlock()
	go func() {
		err := cmd.Wait()
		if lf != nil {
			lf.Close()
		}
		whMu.Lock()
		if whCmd == cmd {
			if time.Since(whStarted) < 20*time.Second {
				whFails++
				b, _ := os.ReadFile(filepath.Join(whisperDir(), "server.log"))
				whErr = fmt.Sprintf("whisper-server stopped (%v): %s", err, truncate(lastLines(string(b), 4), 400))
			}
		}
		whMu.Unlock()
	}()
	// wait until it answers
	for i := 0; i < 60; i++ {
		time.Sleep(500 * time.Millisecond)
		resp, err := http.Get(whisperURL() + "/")
		if err == nil {
			resp.Body.Close()
			logf("local Whisper running on %s (%s)", whisperURL(), filepath.Base(model))
			publish("system", "", "Local Whisper speech-to-text is running", nil)
			return nil
		}
		if cmd.ProcessState != nil {
			break
		}
	}
	return errors.New("whisper-server didn't start; see whisper\\server.log")
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, " | ")
}

func stopWhisper() {
	whMu.Lock()
	cmd := whCmd
	whCmd = nil
	whMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func setProgress(step string, done, total int64) {
	whMu.Lock()
	whProgress.Step, whProgress.Done, whProgress.Total = step, done, total
	if total > 0 {
		whProgress.Pct = float64(done) * 100 / float64(total)
	} else {
		whProgress.Pct = 0
	}
	whState = step
	whMu.Unlock()
}

// installWhisper downloads whisper.cpp's Windows build and a model, then starts the server.
func installWhisper(model string, gpu bool) error {
	whMu.Lock()
	if whInstalling {
		whMu.Unlock()
		return errors.New("already installing")
	}
	whInstalling = true
	whErr = ""
	whFails = 0
	whMu.Unlock()
	if model != "" {
		updateConfig(func(c *Config) { c.WhisperModel = filepath.Base(model); c.WhisperGPU = gpu })
	}
	go func() {
		err := doInstallWhisper(gpu)
		whMu.Lock()
		whInstalling = false
		if err != nil {
			whErr = err.Error()
			whState = "install failed"
		}
		whMu.Unlock()
		if err != nil {
			logf("Whisper install failed: %v", err)
			publish("system", "", "Whisper install failed: "+err.Error(), nil)
			return
		}
		updateConfig(func(c *Config) {
			c.WhisperAutoStart = true
			c.STTProvider = "whisper_local"
		})
		stopWhisper()
		if err := startWhisper(); err != nil {
			whMu.Lock()
			whErr = err.Error()
			whMu.Unlock()
		}
	}()
	return nil
}

func doInstallWhisper(gpu bool) error {
	if runtime.GOOS != "windows" && os.Getenv("VICENET_WHISPER_TEST") == "" {
		return errors.New("the bundled Whisper is for Windows")
	}
	_ = os.MkdirAll(filepath.Join(whisperDir(), "bin"), 0o755)
	_ = os.MkdirAll(filepath.Join(whisperDir(), "models"), 0o755)
	if whisperExe() == "" || gpu != (C().WhisperGPU) {
		setProgress("finding a whisper.cpp release with a Windows build", 0, 0)
		url, name, err := whisperAssetURL(gpu)
		if err != nil {
			return err
		}
		zipPath := filepath.Join(whisperDir(), name)
		if err := download(url, zipPath, "downloading "+name, ""); err != nil {
			pin := whisperPinned + "whisper-bin-x64.zip"
			if url == pin {
				return fmt.Errorf("%v. Manual install: download whisper-bin-x64.zip from github.com/ggml-org/whisper.cpp/releases (v1.8.2 has it) and unzip it into %s", err, filepath.Join(whisperDir(), "bin"))
			}
			logf("whisper: %v; trying the pinned v1.8.2 build", err)
			name = "whisper-bin-x64.zip"
			zipPath = filepath.Join(whisperDir(), name)
			if err2 := download(pin, zipPath, "downloading "+name+" (v1.8.2)", ""); err2 != nil {
				return fmt.Errorf("%v. Manual install: download whisper-bin-x64.zip from github.com/ggml-org/whisper.cpp/releases (v1.8.2 has it) and unzip it into %s", err2, filepath.Join(whisperDir(), "bin"))
			}
		}
		setProgress("unpacking "+name, 0, 0)
		stopWhisper()
		if err := unzip(zipPath, filepath.Join(whisperDir(), "bin")); err != nil {
			return err
		}
		_ = os.Remove(zipPath)
		if whisperExe() == "" {
			return errors.New(name + " has no whisper-server.exe (the release layout changed?)")
		}
	}
	mp := whisperModelPath()
	if st, err := os.Stat(mp); err != nil || st.Size() < 10<<20 {
		want := ""
		for _, m := range whisperModels {
			if m.File == filepath.Base(mp) {
				want = m.SHA256
			}
		}
		u := "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/" + filepath.Base(mp)
		if err := download(u, mp, "downloading the "+filepath.Base(mp)+" model", want); err != nil {
			return err
		}
	}
	setProgress("installed", 1, 1)
	logf("local Whisper installed: %s + %s", whisperExe(), mp)
	return nil
}

// whisperAssetURL: the Windows zip of the latest release (CPU, or CUDA for gpu).
// whisperPinned is a release known to ship Windows builds. Newer whisper.cpp releases don't always carry the
// Windows zips (1.3.0 and older asked for /releases/latest/download/whisper-bin-x64.zip and got HTTP 404).
const whisperPinned = "https://github.com/ggml-org/whisper.cpp/releases/download/v1.8.2/"

// whisperAssetURL walks the recent whisper.cpp releases, newest first, and takes the first one that has a
// Windows x64 zip (CUDA 12 when gpu is set and one exists, else the CPU build).
func whisperAssetURL(gpu bool) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/ggml-org/whisper.cpp/releases?per_page=30", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ViceNet/"+version)
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		defer resp.Body.Close()
		var rels []struct {
			TagName    string `json:"tag_name"`
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
			Assets     []struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&rels) == nil {
			for _, rel := range rels {
				if rel.Draft || rel.Prerelease {
					continue
				}
				if u, n := pickWhisperAsset(rel.Assets, gpu); u != "" {
					logf("whisper.cpp %s: %s", rel.TagName, n)
					return u, n, nil
				}
			}
		}
	}
	n := "whisper-bin-x64.zip"
	if gpu {
		n = "whisper-cublas-12.4.0-bin-x64.zip"
	}
	logf("whisper.cpp: GitHub's release list wasn't usable; using the pinned v1.8.2 %s", n)
	return whisperPinned + n, n, nil
}

func pickWhisperAsset(assets []struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}, gpu bool) (string, string) {
	pick := func(ok func(n string) bool) (string, string) {
		for _, a := range assets {
			n := strings.ToLower(a.Name)
			if strings.HasSuffix(n, ".zip") && strings.Contains(n, "x64") && strings.Contains(n, "bin") && ok(n) {
				return a.URL, a.Name
			}
		}
		return "", ""
	}
	var u, n string
	if gpu {
		if u, n = pick(func(n string) bool { return strings.Contains(n, "cublas-12") }); u == "" {
			u, n = pick(func(n string) bool { return strings.Contains(n, "cublas") })
		}
	}
	if u == "" {
		u, n = pick(func(n string) bool { return n == "whisper-bin-x64.zip" })
	}
	if u == "" {
		u, n = pick(func(n string) bool { return !strings.Contains(n, "cublas") && !strings.Contains(n, "arm") })
	}
	return u, n
}

func download(url, dest, step, sha string) error {
	return downloadP(url, dest, step, sha, setProgress)
}

func downloadP(url, dest, step, sha string, setProgress func(string, int64, int64)) error {
	setProgress(step, 0, 0)
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "ViceNet/"+version)
	cl := &http.Client{Timeout: 30 * time.Minute}
	resp, err := cl.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %v", step, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: HTTP %d from %s", step, resp.StatusCode, url)
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	var done int64
	buf := make([]byte, 256<<10)
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			h.Write(buf[:n])
			done += int64(n)
			if time.Since(last) > 300*time.Millisecond {
				setProgress(step, done, resp.ContentLength)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return fmt.Errorf("%s: %v", step, rerr)
		}
	}
	f.Close()
	if sha != "" && hex.EncodeToString(h.Sum(nil)) != sha {
		os.Remove(tmp)
		return fmt.Errorf("%s: the download is damaged (checksum mismatch)", step)
	}
	setProgress(step, done, done)
	return os.Rename(tmp, dest)
}

func unzip(src, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		p := filepath.Join(dest, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(filepath.Clean(p), filepath.Clean(dest)+string(os.PathSeparator)) {
			continue // no paths outside the folder
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(p, 0o755)
			continue
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(p)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// uninstallWhisper (2.2.51): the local Whisper stopped, auto-start off, and its folder (whisper.cpp and the
// models) deleted. Push-to-talk stays set to local Whisper until another speech-to-text is picked (the To-do list
// says it's not installed, with the install button).
func uninstallWhisper() (int64, error) {
	whMu.Lock()
	busy := whInstalling
	whMu.Unlock()
	if busy {
		return 0, errors.New("it's being installed right now: wait for that to finish")
	}
	updateConfig(func(c *Config) { c.WhisperAutoStart = false })
	stopWhisper()
	dir := whisperDir()
	if filepath.Base(dir) != "whisper" || filepath.Dir(dir) != baseDir {
		return 0, errors.New("unexpected Whisper folder: " + dir)
	}
	var size int64
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	var err error
	for try := 0; try < 5; try++ { // the server can take a moment to let go of its files
		if err = os.RemoveAll(dir); err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return 0, err
	}
	whMu.Lock()
	whErr = ""
	whMu.Unlock()
	logf("local Whisper uninstalled: %s deleted (%.0f MB)", dir, float64(size)/1048576)
	return size, nil
}
