package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Piper: free, offline neural text-to-speech (rhasspy/piper, MIT; voices from huggingface.co/rhasspy/piper-voices,
// each under its own license). Installed with one click into mods\ViceNet\piper\ (bin\ and voices\).
// Voice names: "en_US-joe-medium", or "en_US-l2arctic-medium#EBVS" for one speaker of a multi-speaker model.

const piperZipURL = "https://github.com/rhasspy/piper/releases/download/2023.11.14-2/piper_windows_amd64.zip"

// The starter set: four US voices and L2-ARCTIC (24 speakers of English with Spanish, Arabic, Mandarin, Hindi,
// Korean and Vietnamese accents).
var piperStarter = []string{"en_US-ryan-medium", "en_US-joe-medium", "en_US-amy-medium", "en_US-kristin-medium", "en_US-l2arctic-medium"}

// More voices offered on the dashboard (any piper-voices name can be typed too).
var piperMore = []string{"en_US-john-medium", "en_US-bryce-medium", "en_US-norman-medium", "en_US-kusal-medium", "en_US-hfc_male-medium",
	"en_US-hfc_female-medium", "en_US-lessac-medium", "en_US-ljspeech-medium", "en_US-libritts_r-medium", "en_GB-alan-medium", "en_GB-northern_english_male-medium",
	"en_GB-southern_english_female-low", "en_GB-jenny_dioco-medium"}

// L2-ARCTIC speakers by accent and gender (the speaker codes of the corpus).
var l2Speakers = map[string]map[bool][]string{
	"latino": {true: {"EBVS", "ERMS"}, false: {"MBMPS", "NJS"}},
	"arab":   {true: {"ABA", "YBAA"}, false: {"SKA", "ZHAA"}},
	"asian":  {true: {"BWC", "TXHC", "HKK", "YKWK", "HQTV", "TLV"}, false: {"LXC", "NCC", "HJK", "YDCK", "PNV", "THV"}},
	"indian": {true: {"ASI", "RRBI"}, false: {"SVBI", "TNI"}},
}

var piperMaleModels = map[string]bool{"ryan": true, "joe": true, "john": true, "bryce": true, "norman": true, "kusal": true, "hfc_male": true, "alan": true, "northern_english_male": true}
var piperFemaleModels = map[string]bool{"amy": true, "kristin": true, "hfc_female": true, "lessac": true, "ljspeech": true, "southern_english_female": true, "jenny_dioco": true}

var (
	pipMu       sync.Mutex
	pipBusy     bool
	pipErr      string
	pipProgress struct {
		Step        string
		Done, Total int64
	}
)

func piperDir() string { return filepath.Join(baseDir, "piper") }

func piperExe() string {
	var found string
	_ = filepath.Walk(filepath.Join(piperDir(), "bin"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && (info.Name() == "piper.exe" || (runtime.GOOS != "windows" && info.Name() == "piper")) {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// piperModels: installed voice models (file names without .onnx).
func piperModels() []string {
	files, _ := filepath.Glob(filepath.Join(piperDir(), "voices", "*.onnx"))
	var out []string
	for _, f := range files {
		if _, err := os.Stat(f + ".json"); err == nil {
			out = append(out, strings.TrimSuffix(filepath.Base(f), ".onnx"))
		}
	}
	sort.Strings(out)
	return out
}

type piperConfig struct {
	Audio struct {
		SampleRate int `json:"sample_rate"`
	} `json:"audio"`
	NumSpeakers  int            `json:"num_speakers"`
	SpeakerIDMap map[string]int `json:"speaker_id_map"`
}

var piperCfgCache sync.Map

func piperModelConfig(model string) (piperConfig, error) {
	if v, ok := piperCfgCache.Load(model); ok {
		return v.(piperConfig), nil
	}
	var pc piperConfig
	b, err := os.ReadFile(filepath.Join(piperDir(), "voices", model+".onnx.json"))
	if err != nil {
		return pc, fmt.Errorf("Piper voice %s isn't installed (dashboard: LLM Roles & Providers > Text-to-speech)", model)
	}
	if err := json.Unmarshal(b, &pc); err != nil {
		return pc, err
	}
	if pc.Audio.SampleRate == 0 {
		pc.Audio.SampleRate = 22050
	}
	piperCfgCache.Store(model, pc)
	return pc, nil
}

// piperVoicePool: every installed voice of this gender (multi-speaker models count each speaker).
func piperVoicePool(male bool) []string {
	var out []string
	for _, m := range piperModels() {
		name := piperModelName(m)
		switch {
		case name == "l2arctic":
			for _, acc := range []string{"latino", "arab", "asian", "indian"} {
				for _, sp := range l2Speakers[acc][male] {
					out = append(out, m+"#"+sp)
				}
			}
		case male && piperMaleModels[name], !male && piperFemaleModels[name]:
			out = append(out, m)
		}
	}
	return out
}

// piperModelName: "en_US-joe-medium" -> "joe".
func piperModelName(m string) string {
	parts := strings.Split(m, "-")
	if len(parts) >= 3 {
		return strings.Join(parts[1:len(parts)-1], "-")
	}
	return m
}

// piperAccentVoice: an L2-ARCTIC speaker with the NPC's accent, when its look says where it's from.
func piperAccentVoice(n NPC) string {
	acc := npcAccent(n)
	if acc == "" {
		return ""
	}
	for _, m := range piperModels() {
		if piperModelName(m) == "l2arctic" {
			sp := l2Speakers[acc][n.Male]
			if len(sp) > 0 {
				return m + "#" + sp[seeded(n.Key, "piper-accent")%uint32(len(sp))]
			}
		}
	}
	return ""
}

func piperSpeech(text, voice string) (*PCM, error) {
	exe := piperExe()
	if exe == "" {
		return nil, errors.New("Piper isn't installed: dashboard > LLM Roles & Providers > Text-to-speech > Install Piper")
	}
	lengthScale := ""
	if i := strings.Index(voice, "|ls="); i >= 0 {
		lengthScale, voice = voice[i+4:], voice[:i]
	}
	model, speaker := voice, ""
	if i := strings.Index(voice, "#"); i >= 0 {
		model, speaker = voice[:i], voice[i+1:]
	}
	if model == "" {
		if ms := piperModels(); len(ms) > 0 {
			model = ms[0]
		}
	}
	pc, err := piperModelConfig(model)
	if err != nil {
		return nil, err
	}
	args := []string{"--model", filepath.Join(piperDir(), "voices", model+".onnx"), "--output-raw", "--quiet"}
	if speaker != "" && pc.NumSpeakers > 1 {
		id, ok := pc.SpeakerIDMap[speaker]
		if !ok {
			id, ok = pc.SpeakerIDMap[strings.ToLower(speaker)]
		}
		if !ok {
			if n, err := strconv.Atoi(speaker); err == nil {
				id, ok = n, true
			}
		}
		if ok {
			args = append(args, "--speaker", strconv.Itoa(id))
		}
	}
	if lengthScale != "" {
		args = append(args, "--length_scale", lengthScale)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe) // espeak-ng-data sits next to piper.exe
	hideWindow(cmd)
	cmd.Stdin = strings.NewReader(strings.ReplaceAll(text, "\n", " ") + "\n")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return nil, fmt.Errorf("piper: %v %s", err, truncate(errb.String(), 200))
		}
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		return nil, errors.New("piper took over 60 s")
	}
	raw := out.Bytes()
	if len(raw) < 100 {
		return nil, fmt.Errorf("piper made no audio %s", truncate(errb.String(), 200))
	}
	pcm := &PCM{Rate: pc.Audio.SampleRate, Data: make([]int16, len(raw)/2)}
	_ = binary.Read(bytes.NewReader(raw[:len(pcm.Data)*2]), binary.LittleEndian, pcm.Data)
	return pcm, nil
}

func piperVoiceURL(model string) (string, error) {
	// en_US-joe-medium -> en/en_US/joe/medium/en_US-joe-medium.onnx
	parts := strings.Split(model, "-")
	if len(parts) < 3 || !strings.Contains(parts[0], "_") {
		return "", fmt.Errorf("%q isn't a piper voice name (like en_US-joe-medium)", model)
	}
	lang := parts[0]
	family := strings.SplitN(lang, "_", 2)[0]
	name := strings.Join(parts[1:len(parts)-1], "-")
	q := parts[len(parts)-1]
	return fmt.Sprintf("https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/%s/%s/%s/%s/%s.onnx", family, lang, name, q, model), nil
}

func piperStatus() map[string]any {
	pipMu.Lock()
	defer pipMu.Unlock()
	state := "not installed"
	switch {
	case pipBusy:
		state = "installing"
	case piperExe() != "" && len(piperModels()) > 0:
		state = "installed"
	case piperExe() != "":
		state = "installed, no voices"
	}
	return map[string]any{"state": state, "installing": pipBusy, "error": pipErr, "voices": piperModels(), "starter": piperStarter, "more": piperMore,
		"progress": map[string]any{"step": pipProgress.Step, "done": pipProgress.Done, "total": pipProgress.Total}, "windows": runtime.GOOS == "windows"}
}

// installPiper downloads piper.exe (once) and the voices that are missing, in the background.
func installPiper(voices []string) error {
	pipMu.Lock()
	if pipBusy {
		pipMu.Unlock()
		return errors.New("already installing")
	}
	pipBusy, pipErr = true, ""
	pipMu.Unlock()
	if len(voices) == 0 {
		voices = piperStarter
	}
	prog := func(step string, done, total int64) {
		pipMu.Lock()
		pipProgress.Step, pipProgress.Done, pipProgress.Total = step, done, total
		pipMu.Unlock()
	}
	go func() {
		err := func() error {
			if runtime.GOOS != "windows" && os.Getenv("VICENET_PIPER_TEST") == "" {
				return errors.New("the bundled Piper is for Windows")
			}
			_ = os.MkdirAll(filepath.Join(piperDir(), "bin"), 0o755)
			_ = os.MkdirAll(filepath.Join(piperDir(), "voices"), 0o755)
			if piperExe() == "" {
				zp := filepath.Join(piperDir(), "piper_windows_amd64.zip")
				if err := downloadP(piperZipURL, zp, "downloading Piper (about 22 MB)", "", prog); err != nil {
					return err
				}
				prog("unpacking Piper", 0, 0)
				if err := unzip(zp, filepath.Join(piperDir(), "bin")); err != nil {
					return err
				}
				_ = os.Remove(zp)
			}
			for _, v := range voices {
				v = strings.TrimSpace(strings.TrimSuffix(v, ".onnx"))
				if v == "" {
					continue
				}
				dst := filepath.Join(piperDir(), "voices", v+".onnx")
				if st, err := os.Stat(dst); err == nil && st.Size() > 1<<20 {
					if _, err := os.Stat(dst + ".json"); err == nil {
						continue
					}
				}
				u, err := piperVoiceURL(v)
				if err != nil {
					return err
				}
				if err := downloadP(u+".json", dst+".json", "downloading "+v+" (settings)", "", prog); err != nil {
					return err
				}
				if err := downloadP(u, dst, "downloading voice "+v, "", prog); err != nil {
					_ = os.Remove(dst + ".json")
					return err
				}
			}
			return nil
		}()
		pipMu.Lock()
		pipBusy = false
		if err != nil {
			pipErr = err.Error()
		}
		pipProgress.Step = ""
		pipMu.Unlock()
		if err != nil {
			logf("Piper install: %v", err)
			publish("system", "", "Piper install failed: "+err.Error(), nil)
			return
		}
		publish("system", "", "Piper installed with "+strconv.Itoa(len(piperModels()))+" voice models", nil)
	}()
	return nil
}

// npcAccent: "latino", "arab", "asian", "indian" or "" from what ViceNet knows of the NPC's look and bio.
// (Black and white American NPCs use the US voices; there is no Piper voice with an African American accent.)
func npcAccent(n NPC) string {
	t := strings.ToLower(n.Appearance.Heritage + " " + n.Appearance.Skin + " " + n.Appearance.Description)
	if n.Bio != nil {
		t += " " + strings.ToLower(n.Bio.Appearance+" "+n.Bio.Background)
	}
	has := func(ws ...string) bool {
		for _, w := range ws {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("latino", "latina", "hispanic", "cuban", "mexican", "puerto ric", "dominican", "colombian", "venezuelan"):
		return "latino"
	case has("arab", "middle eastern", "lebanese", "syrian"):
		return "arab"
	case has("south asian", "indian", "pakistani", "bangladeshi"):
		return "indian"
	case has("east asian", "chinese", "korean", "vietnamese", "japanese", "filipino", "asian"):
		return "asian"
	}
	return ""
}
