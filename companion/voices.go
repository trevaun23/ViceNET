package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// NPC voices for cloning TTS (Inworld, ElevenLabs).
//
// Every NPC needs a reference recording of its voice. ViceNet looks, in order, for:
//   voices\npc\<character key>.wav       one character (named characters: pc_XXXXXXXX.wav)
//   voices\game\<VOICE HASH>\*.wav       the game voice the NPC uses (shared by every ped with that voice)
// The game voice hash of every NPC is on the Voices page. Fill the folders by dropping WAVs in, uploading
// on the dashboard, or letting the Voice Sample Harvester record the NPCs' own vanilla lines while you play.
// The first time an NPC with a reference speaks, ViceNet clones the voice once at the provider and keeps the
// voice id in voices\clones.json.

func voicesDir() string { return filepath.Join(baseDir, "voices") }

var (
	cloneMu  sync.Mutex
	clones   = map[string]string{} // "provider|sampleKey" -> voice id
	cloning  = map[string]chan struct{}{}
	cloneErr = map[string]string{}
)

func clonesFile() string { return filepath.Join(voicesDir(), "clones.json") }

func loadVoiceClones() {
	_ = os.MkdirAll(filepath.Join(voicesDir(), "npc"), 0o755)
	_ = os.MkdirAll(filepath.Join(voicesDir(), "game"), 0o755)
	readme := filepath.Join(voicesDir(), "README.txt")
	if _, err := os.Stat(readme); os.IsNotExist(err) {
		_ = os.WriteFile(readme, []byte(`ViceNet reference voices (for Inworld / ElevenLabs voice cloning)

voices\npc\<character key>.wav     one character. Named characters have keys like pc_072B3FF4.
voices\game\<VOICE HASH>\*.wav     a game voice (every ped that uses it). The hash is on the Voices page.

Use clean speech: 16-bit PCM WAV, 5-15 seconds in total, one speaker, little music or noise.
The Voice Sample Harvester (Settings > Voice) records NPCs' vanilla lines into voices\game\ while you
play (turn "Mute vanilla NPC speech" off for it, and keep the radio down).
clones.json remembers the voices already cloned; delete a line to clone that voice again.
`), 0o644)
	}
	b, err := os.ReadFile(clonesFile())
	if err == nil {
		cloneMu.Lock()
		_ = json.Unmarshal(b, &clones)
		cloneMu.Unlock()
	}
	loadCloneTimes() // (2.1.15)
}

func saveClones() {
	cloneMu.Lock()
	b, _ := json.MarshalIndent(clones, "", "  ")
	cloneMu.Unlock()
	_ = os.WriteFile(clonesFile(), b, 0o644)
}

func npcFileKey(key string) string {
	return strings.NewReplacer(":", "_", "/", "_", "\\", "_").Replace(key)
}

func voiceHex(n NPC) string {
	if n.GameVoice == 0 {
		return ""
	}
	return fmt.Sprintf("%08X", uint32(n.GameVoice))
}

// referenceFor: the sample key and WAV files for an NPC ("" when there's none).
func referenceFor(n NPC) (string, []string) {
	if n.Key != "" {
		p := filepath.Join(voicesDir(), "npc", npcFileKey(n.Key)+".wav")
		if st, err := os.Stat(p); err == nil && st.Size() > 1000 {
			return "npc:" + n.Key, []string{p}
		}
	}
	if h := voiceHex(n); h != "" {
		files := sampleFiles(h)
		if len(files) > 0 {
			return "game:" + h, files
		}
	}
	return "", nil
}

func sampleFiles(hex string) []string {
	files, _ := filepath.Glob(filepath.Join(voicesDir(), "game", hex, "*.wav"))
	sort.Strings(files)
	return files
}

// referenceWAV: up to maxSec seconds of the files joined into one mono 16-bit WAV.
func referenceWAV(files []string, maxSec float64) ([]byte, float64, error) {
	var out *PCM
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		p, err := parseWAV(b)
		if err != nil {
			continue
		}
		if out == nil {
			out = &PCM{Rate: p.Rate}
		}
		if p.Rate != out.Rate {
			p = resample(p, out.Rate)
		}
		out.Data = append(out.Data, p.Data...)
		out.Data = append(out.Data, make([]int16, out.Rate/4)...) // a short pause between clips
		if out.Duration().Seconds() >= maxSec {
			break
		}
	}
	if out == nil || len(out.Data) == 0 {
		return nil, 0, errors.New("no readable 16-bit WAV in the reference files")
	}
	if max := int(maxSec * float64(out.Rate)); len(out.Data) > max {
		out.Data = out.Data[:max]
	}
	return makeWAV(out), out.Duration().Seconds(), nil
}

func resample(p *PCM, rate int) *PCM {
	if p.Rate == rate || len(p.Data) == 0 {
		return p
	}
	n := int(float64(len(p.Data)) * float64(rate) / float64(p.Rate))
	out := &PCM{Rate: rate, Data: make([]int16, n)}
	for i := range out.Data {
		x := float64(i) * float64(p.Rate) / float64(rate)
		j := int(x)
		f := x - float64(j)
		a := float64(p.Data[min(j, len(p.Data)-1)])
		b := float64(p.Data[min(j+1, len(p.Data)-1)])
		out.Data[i] = int16(a + (b-a)*f)
	}
	return out
}

// clonedVoiceReady: the cloned voice if it exists already; otherwise the clone is made in the background and
// this line uses a stock voice (a first clone takes seconds: no line waits for it).
var (
	sexCheckMu sync.Mutex
	sexChecked = map[string]bool{}
)

// cloneSexChecked: true when most of a clone's samples have a pitch that fits the person (checked once).
func cloneSexChecked(key string, files []string, male bool) bool {
	sexCheckMu.Lock()
	ok, done := sexChecked[key]
	sexCheckMu.Unlock()
	if done {
		return ok
	}
	bad := 0
	for _, f := range files {
		if !pitchFits(fileF0(f), male) {
			bad++
		}
	}
	ok = bad*2 <= len(files)
	if !ok {
		filterSamplesBySex(files, male, key)
	}
	sexCheckMu.Lock()
	sexChecked[key] = ok
	sexCheckMu.Unlock()
	return ok
}

func clonedVoiceReady(provider string, n NPC) string {
	sk, files := referenceFor(n)
	if sk == "" {
		return ""
	}
	cloneMu.Lock()
	id := clones[provider+"|"+sk]
	cloneMu.Unlock()
	if id != "" {
		// (1.16.2) a clone made from samples of the wrong sex (most of them) is dropped and made again
		if !cloneSexChecked(provider+"|"+sk, files, n.Male) {
			forgetClone(provider, sk)
			logf("voice clone for %s (%s) dropped: its samples sound like a %s", n.Name, sk, map[bool]string{true: "woman", false: "man"}[n.Male])
			return ""
		}
		return id
	}
	go clonedVoice(provider, n)
	_ = files
	return ""
}

// clonedVoice: the provider's voice id for this NPC's reference, cloning it the first time.
func clonedVoice(provider string, n NPC) (string, error) {
	sk, files := referenceFor(n)
	if sk == "" {
		return "", nil
	}
	if strings.HasPrefix(sk, "game:") {
		files = filterSamplesBySex(files, n.Male, n.Name) // (1.16.2) no woman's voice in a man's clone
		if filesSeconds(files) < cloneMinFor(provider) {
			return "", nil // not enough of the real voice yet: keep sampling, use a stock voice meanwhile
		}
	}
	id, err := cloneFor(provider, sk, files, n.Name)
	if err == nil {
		registerClone(provider, id, n, files) // (1.19) into the voice library, shareable by speech pattern
	}
	return id, err
}

var cloneErrAt = map[string]time.Time{}

// cloneFor: the provider's voice id for one reference (a game voice, shared by every NPC who has it, or one
// NPC's own WAV), cloned the first time. Inworld: an Instant Voice Clone (POST /voices/v1/voices:clone) whose
// voiceId every later line uses. A voice already cloned under the same name (clones.json lost) is reused.
func cloneFor(provider, sk string, files []string, who string) (string, error) {
	key := provider + "|" + sk
	cloneMu.Lock()
	if id := clones[key]; id != "" {
		cloneMu.Unlock()
		return id, nil
	}
	if e := cloneErr[key]; e != "" {
		if time.Since(cloneErrAt[key]) < cloneRetryAfter(key) {
			cloneMu.Unlock()
			return "", errors.New(e) // don't retry a failed clone every line (Voices page > Clone now)
		}
		delete(cloneErr, key)
	}
	if _, busy := cloning[key]; !busy {
		if why := cloneGateLocked(provider); why != "" {
			cloneMu.Unlock()
			return "", errors.New(why) // (2.0.31) paced / plan limit: no request, no error spam
		}
	}
	if ch, busy := cloning[key]; busy {
		cloneMu.Unlock()
		select {
		case <-ch:
		case <-time.After(60 * time.Second):
		}
		cloneMu.Lock()
		id := clones[key]
		cloneMu.Unlock()
		return id, nil
	}
	ch := make(chan struct{})
	cloning[key] = ch
	cloneMu.Unlock()
	oldName := "ViceNet_" + strings.NewReplacer(":", "_", " ", "_", "/", "_").Replace(sk)
	name := cloneVoiceName(sk) // (2.0.32) ViceNet_female_clone_05fe41e8_en_us: sex and accent in the name
	var id string
	var err error
	switch provider {
	case "inworld":
		if id, _ = inworldFindVoice(oldName); id == "" { // one made before 2.0.32 is still found
			if id, _ = inworldFindVoice(name); id == "" {
				id, err = inworldClone(name, files)
			}
		}
	case "elevenlabs":
		id, err = elevenClone(name, files)
	default:
		err = fmt.Errorf("%s has no voice cloning", provider)
	}
	cloneMu.Lock()
	delete(cloning, key)
	if err == nil && id != "" {
		clones[key] = id
		cloneAt[key] = time.Now() // (2.1.15)
		defer saveCloneTimes()
	} else if err != nil {
		cloneErr[key] = err.Error()
		cloneErrAt[key] = time.Now()
	}
	quiet := cloneResultLocked(provider, key, err)
	cloneMu.Unlock()
	close(ch)
	if err != nil {
		if !quiet {
			publish("system", "", fmt.Sprintf("Voice cloning for %s failed: %v", who, err), nil)
		}
		return "", err
	}
	saveClones()
	publish("voice", who, fmt.Sprintf("Cloned %s's voice (%s) on %s: %s. Every NPC with this voice uses it.", who, sk, provider, id), nil)
	docWrite("voice", fmt.Sprintf("cloned %s on %s -> %s", sk, provider, id))
	return id, nil
}

func forgetClone(provider, sampleKey string) {
	cloneMu.Lock()
	delete(clones, provider+"|"+sampleKey)
	delete(cloneErr, provider+"|"+sampleKey)
	cloneMu.Unlock()
	saveClones()
}

func cloneTable() map[string]string {
	cloneMu.Lock()
	defer cloneMu.Unlock()
	out := map[string]string{}
	for k, v := range clones {
		out[k] = v
	}
	for k, v := range cloneErr {
		out[k] = "ERROR: " + v
	}
	return out
}

func ttsKey(id string) string {
	p, ok := providerByID(id)
	if !ok {
		return ""
	}
	if p.APIKey == "" && id == "elevenlabs" {
		return C().ElevenLabsKey
	}
	return providerKey(p)
}

// ---------------------------------------------------------------- Inworld

var inworldMale = []string{"Dennis", "Alex", "Craig", "Edward", "Mark", "Ronald", "Shaun", "Theodore", "Timothy", "Hades"}
var inworldFemale = []string{"Ashley", "Deborah", "Elizabeth", "Julia", "Olivia", "Priya", "Sarah", "Wendy"}

func inworldBase() string {
	if p, ok := providerByID("inworld"); ok && p.BaseURL != "" {
		return strings.TrimRight(p.BaseURL, "/")
	}
	return "https://api.inworld.ai"
}

func inworldPost(path string, body any) ([]byte, error) {
	key := ttsKey("inworld")
	if key == "" {
		return nil, errors.New("no Inworld API key (API Keys page)")
	}
	bb, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", inworldBase()+path, bytes.NewReader(bb))
	req.Header.Set("Content-Type", "application/json")
	auth := key
	if !strings.HasPrefix(auth, "Basic ") {
		auth = "Basic " + auth
	}
	req.Header.Set("Authorization", auth)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

func inworldSpeech(c Config, text, voice string, t *toneDef) (*PCM, error) {
	if voice == "" {
		voice = "Dennis"
	}
	model := c.InworldModel
	if model == "" {
		model = "inworld-tts-2-flash"
	}
	ac := map[string]any{"audioEncoding": "LINEAR16", "sampleRateHertz": 24000}
	if t != nil {
		// emotion/delivery markup at the start of the text, and the speaking rate
		if t.Inworld != "" {
			text = t.Inworld + " " + text
		}
		if t.Rate > 0 && t.Rate != 1 {
			ac["speakingRate"] = t.Rate
		}
	}
	req := map[string]any{"text": text, "voiceId": voice, "modelId": model, "audioConfig": ac}
	if C().Visemes {
		req["timestampType"] = "WORD" // word timing (and mouth shapes) with the audio: mouths follow it
	}
	raw, err := inworldPost("/tts/v1/voice", req)
	if err != nil {
		return nil, err
	}
	var out struct {
		AudioContent  string `json:"audioContent"`
		TimestampInfo struct {
			WordAlignment struct {
				Words     []string  `json:"words"`
				WordStart []float64 `json:"wordStartTimeSeconds"`
				WordEnd   []float64 `json:"wordEndTimeSeconds"`
				Phonetic  []struct {
					WordIndex int `json:"wordIndex"`
					Phones    []struct {
						Viseme string `json:"visemeSymbol"`
					} `json:"phones"`
				} `json:"phoneticDetails"`
			} `json:"wordAlignment"`
		} `json:"timestampInfo"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AudioContent == "" {
		return nil, errors.New("Inworld returned no audio")
	}
	b, err := base64.StdEncoding.DecodeString(out.AudioContent)
	if err != nil {
		return nil, err
	}
	var pcm *PCM
	if len(b) > 12 && string(b[:4]) == "RIFF" {
		if pcm, err = parseWAV(b); err != nil {
			return nil, err
		}
	} else {
		pcm = &PCM{Rate: 24000, Data: make([]int16, len(b)/2)}
		_ = binary.Read(bytes.NewReader(b[:len(pcm.Data)*2]), binary.LittleEndian, pcm.Data)
	}
	wa := out.TimestampInfo.WordAlignment
	for i, w := range wa.Words {
		if i < len(wa.WordStart) && i < len(wa.WordEnd) {
			pcm.Words = append(pcm.Words, WordTime{Text: w, Start: wa.WordStart[i], End: wa.WordEnd[i]})
		}
	}
	for _, d := range wa.Phonetic {
		if d.WordIndex >= 0 && d.WordIndex < len(pcm.Words) {
			for _, ph := range d.Phones {
				if ph.Viseme != "" {
					pcm.Words[d.WordIndex].Visemes = append(pcm.Words[d.WordIndex].Visemes, ph.Viseme)
				}
			}
		}
	}
	return pcm, nil
}

func inworldGet(path string) ([]byte, error) {
	key := ttsKey("inworld")
	if key == "" {
		return nil, errors.New("no Inworld API key (API Keys page)")
	}
	req, _ := http.NewRequest("GET", inworldBase()+path, nil)
	auth := key
	if !strings.HasPrefix(auth, "Basic ") {
		auth = "Basic " + auth
	}
	req.Header.Set("Authorization", auth)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

// inworldFindVoice: a voice in your Inworld workspace with this display name (made by ViceNet before).
func inworldFindVoice(name string) (string, error) {
	raw, err := inworldGet("/voices/v1/voices")
	if err != nil {
		return "", err
	}
	var out struct {
		Voices []struct {
			VoiceID     string `json:"voiceId"`
			DisplayName string `json:"displayName"`
		} `json:"voices"`
	}
	_ = json.Unmarshal(raw, &out)
	for _, v := range out.Voices {
		if v.DisplayName == name && v.VoiceID != "" {
			return v.VoiceID, nil
		}
	}
	return "", nil
}

func inworldClone(name string, files []string) (string, error) {
	wav, secs, err := referenceWAV(files, 15)
	if err != nil {
		return "", err
	}
	if secs < 3 {
		return "", fmt.Errorf("only %.1f s of reference audio (Inworld needs 5-15 s)", secs)
	}
	raw, err := inworldPost("/voices/v1/voices:clone", map[string]any{
		"displayName": name, "langCode": "EN_US", "description": "Cloned by ViceNet from GTA VI reference audio",
		"voiceSamples":          []map[string]any{{"audioData": base64.StdEncoding.EncodeToString(wav)}},
		"audioProcessingConfig": map[string]any{"removeBackgroundNoise": true},
	})
	rec := &AICall{Time: time.Now(), Kind: "tts", Role: "voice_clone", Provider: "inworld", Model: name, Input: fmt.Sprintf("%.1f s reference", secs)}
	if err != nil && (strings.Contains(err.Error(), "access level") || strings.Contains(err.Error(), "HTTP 403")) {
		err = fmt.Errorf("your Inworld API key can't create voices (it needs Write access to voices: make a key with read/write access in the Inworld Portal, API Keys). %v", err)
	}
	if err != nil {
		rec.Error = err.Error()
		recordCall(rec)
		return "", err
	}
	var out struct {
		Voice struct {
			VoiceID string `json:"voiceId"`
		} `json:"voice"`
		VoiceID string `json:"voiceId"`
	}
	_ = json.Unmarshal(raw, &out)
	id := firstNonEmpty(out.Voice.VoiceID, out.VoiceID)
	rec.Response, rec.Status = id, 200
	recordCall(rec)
	if id == "" {
		return "", fmt.Errorf("Inworld didn't return a voice id: %s", truncate(string(raw), 200))
	}
	return id, nil
}

// ---------------------------------------------------------------- ElevenLabs

// premade voices (male, female) used when an NPC has no reference yet
var elevenMale = []string{"pNInz6obpgDQGcFmaJgB", "ErXwobaYiN019PkySvjV", "VR6AewLTigWG4xSOukaG", "TxGEqnHWrfWFTfGW9XjX", "yoZ06aMxZJJ28mfd3POQ"}
var elevenFemale = []string{"21m00Tcm4TlvDq8ikWAM", "EXAVITQu4vr4xnJyEdVr", "MF3mGyEYCl7XYWbV9V6O", "AZnzlk1XvdvUeBnXmlld"}

func elevenBase() string {
	if p, ok := providerByID("elevenlabs"); ok && p.BaseURL != "" {
		return strings.TrimRight(p.BaseURL, "/")
	}
	return "https://api.elevenlabs.io/v1"
}

func elevenClone(name string, files []string) (string, error) {
	key := ttsKey("elevenlabs")
	if key == "" {
		return "", errors.New("no ElevenLabs API key (API Keys page)")
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("name", name)
	_ = w.WriteField("description", "Cloned by ViceNet from GTA VI reference audio")
	_ = w.WriteField("remove_background_noise", "true")
	n := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		fw, _ := w.CreateFormFile("files", filepath.Base(f))
		_, _ = fw.Write(b)
		if n++; n >= 8 {
			break
		}
	}
	w.Close()
	if n == 0 {
		return "", errors.New("no reference files")
	}
	req, _ := http.NewRequest("POST", elevenBase()+"/voices/add", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("xi-api-key", key)
	rec := &AICall{Time: time.Now(), Kind: "tts", Role: "voice_clone", Provider: "elevenlabs", Model: name, Input: fmt.Sprintf("%d files", n)}
	resp, err := httpClient.Do(req)
	if err != nil {
		rec.Error = err.Error()
		recordCall(rec)
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rec.Status = resp.StatusCode
	var out struct {
		VoiceID string `json:"voice_id"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode/100 != 2 || out.VoiceID == "" {
		rec.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	rec.Response = out.VoiceID
	recordCall(rec)
	return out.VoiceID, nil
}

// ---------------------------------------------------------------- NPC synthesis

// synthesizeNPC: TTS for one NPC line, with its cloned voice when the engine clones.
func synthesizeNPC(text string, n NPC, fallback, tone string) (*PCM, error) {
	if err := aiGate(""); err != nil {
		return nil, err
	}
	c := C()
	// (2.0.76) the voice they were first heard in stays theirs: being made persistent re-keyed their record, which
	// dropped their voice match and design, and their new bio got them a different voice. Unless the setting says a
	// new voice on becoming persistent (then the lock is cleared there), or you set a voice for them yourself.
	if c.KeepFirstVoice && !hasVoiceOverride(n) {
		if eng, v, ok := strings.Cut(n.FirstVoice, "|"); ok && eng == c.TTSEngine && v != "" {
			if eng == "pockettts" { // (2.1.19) a better voice for them now (their recording, or a bundled one): it's theirs
				if best := pocketVoiceFor(n); pocketVoiceRank(best) > pocketVoiceRank(v) {
					v = best
					withNPC(n.Key, func(x *NPC) { x.FirstVoice = eng + "|" + best })
				}
			}
			pcm, err := synthesizeTone(text, v, tone)
			if err == nil {
				return pcm, nil
			}
			docWrite("voice", n.Name+": their first voice failed ("+err.Error()+"): picking again")
			withNPC(n.Key, func(x *NPC) { x.FirstVoice = "" })
		}
	}
	voice := fallback
	if needsSample(n) {
		// (1.8) never wait for a sample: the line goes out now with a stock voice, the sample is asked for in
		// the background and the cloned voice is used from a later line on
		if id := npcPedID(n); id != "" {
			go requestSample(n, id)
		}
	}
	if c.TTSEngine == "qwen3tts" && !hasVoiceOverride(n) {
		if sk, _ := referenceFor(n); sk != "" {
			voice = "qref:" + sk // (2.0.71) their own voice, cloned locally from their reference
		}
	}
	if c.TTSEngine == "pockettts" && (!hasVoiceOverride(n) || !pocketUsable(voice)) {
		voice = pocketVoiceFor(n) // (2.1.14); (2.1.17) also when their override is another engine's voice
	}
	if c.TTSEngine == "piper" && !hasVoiceOverride(n) {
		if v := piperAccentVoice(n); v != "" {
			voice = v
		}
	}
	if (c.TTSEngine == "inworld" || c.TTSEngine == "elevenlabs") && !hasVoiceOverride(n) {
		// 1.15.1: a voice designed from their speech style, or a clone of their game voice (whichever comes first
		// in the settings and is ready; the other is the fallback)
		designed := designedVoiceReady(c.TTSEngine, n)
		if designed == "" && c.VoiceDesignFirst && designBusy(c.TTSEngine, n) && !talkUrgent(npcPedID(n)) {
			designed = waitDesigned(c.TTSEngine, n, 7*time.Second) // (1.18) their own voice, not a stock one
		}
		cloned := ""
		if c.VoiceCloning && (designed == "" || !c.VoiceDesignFirst) {
			cloned = clonedVoiceReady(c.TTSEngine, n)
		}
		if c.VoiceDesignFirst {
			voice = firstNonEmpty(designed, cloned, voice)
		} else {
			voice = firstNonEmpty(cloned, designed, voice)
		}
		if designed == "" && cloned == "" {
			// (1.21.1) their own voice isn't ready yet: the closest voice in the library, not a stock one
			if v := interimVoice(c.TTSEngine, n); v != "" {
				voice = v
			}
		}
	}
	pcm, err := synthesizeTone(text, voice, tone)
	if err != nil && c.TTSEngine == "inworld" && isLibraryVoice(voice) && voiceRefused(err) {
		// (1.23) a library voice this Inworld account can't use (a bundled voice made on another account):
		// cloned here from its sample, or dropped so a new one is designed
		if nv := rescueVoice(voice); nv != "" {
			voice = nv
		} else {
			voice = fallback
		}
		pcm, err = synthesizeTone(text, voice, tone)
	}
	if err == nil && voice != "" && c.KeepFirstVoice && !hasVoiceOverride(n) && n.FirstVoice == "" && n.Key != "" {
		lock := c.TTSEngine + "|" + voice
		withNPC(n.Key, func(x *NPC) {
			if x.FirstVoice == "" {
				x.FirstVoice = lock
			}
		})
	}
	return pcm, err
}

func hasVoiceOverride(n NPC) bool {
	h := voiceHex(n)
	if h == "" {
		return false
	}
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg.VoiceOverrides[h] != ""
}

// ---------------------------------------------------------------- Voice Sample Harvester

type harvestTrack struct {
	start   time.Time
	overlap bool
	player  bool
}

var (
	harvMu     sync.Mutex
	harvActive = map[string]*harvestTrack{}
	harvStats  struct {
		Saved, Discarded int
		Last             string
	}
	lastAISpeech time.Time
	harvErr      string
)

func harvestWanted() bool {
	c := C()
	return c.HarvestSamples && c.VanillaMute != "all" && runtimeIsWindows
}

// harvestFor: record this ped's vanilla line? Yes while harvesting everyone, or when ViceNet asked the ped to
// speak so it can sample its voice (that works with vanilla speech muted too).
func harvestFor(id string) bool {
	return harvestWanted() || sampleRequested(id) || voiceNeedsSample(id)
}

func harvestStart(id string, player bool) {
	if !harvestFor(id) && !transcribeWanted() {
		return
	}
	harvMu.Lock()
	defer harvMu.Unlock()
	for _, t := range harvActive {
		t.overlap = true // two voices at once: neither clip is clean
	}
	harvActive[id] = &harvestTrack{start: time.Now(), overlap: len(harvActive) > 0 || time.Now().Before(lastAISpeech.Add(300*time.Millisecond)), player: player}
}

func harvestEnd(id string) {
	harvMu.Lock()
	t := harvActive[id]
	delete(harvActive, id)
	harvMu.Unlock()
	if t == nil {
		return
	}
	end := time.Now()
	d := end.Sub(t.start)
	camDist := 0.0 // how far the line was from the listener (the camera), for the loudness curve
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(id); ok {
			camDist = dist(p.X, p.Y, p.Z+0.6, w.Cam.X, w.Cam.Y, w.Cam.Z)
		}
	}
	clean := !t.overlap && d >= 500*time.Millisecond && d <= 15*time.Second && time.Since(lastAISpeech) >= d+time.Second
	// what to do with the clip: a voice sample (NPCs only), and/or writing down what was said
	n := npcSnapshot(id)
	h := voiceHex(n)
	wantSample := !t.player && harvestFor(id) && h != "" && clean && d >= 700*time.Millisecond
	if wantSample {
		files := sampleFiles(h)
		total := 0.0
		for _, f := range files {
			if st, err := os.Stat(f); err == nil {
				total += float64(st.Size()) / 48000 // 24 kHz 16-bit mono
			}
		}
		if len(files) >= 10 || total >= 40 {
			wantSample = false // enough for this voice
		}
	}
	// the words: also when two NPCs overlap (speech-to-text picks the louder one), not while an AI voice plays,
	// and only for speakers near enough to be heard
	wantText := transcribeWanted() && d >= 400*time.Millisecond && d <= 15*time.Second &&
		time.Since(lastAISpeech) >= d+time.Second && speakerNear(id) && sttSlot()
	if !wantSample && !wantText {
		if !clean && harvestFor(id) {
			harvMu.Lock()
			harvStats.Discarded++
			harvMu.Unlock()
		}
		vanillaUnheard(id)
		return
	}
	go func() {
		time.Sleep(400 * time.Millisecond) // the tail of the line reaches the loopback buffer
		raw := loopbackClip(t.start.Add(-150*time.Millisecond), end.Add(250*time.Millisecond))
		if raw == nil || rms(raw) < 300 {
			if wantSample {
				harvMu.Lock()
				harvStats.Discarded++
				harvMu.Unlock()
				sampleDone(id, false)
			}
			vanillaUnheard(id)
			return
		}
		if clean {
			noteVanillaLevel(raw, camDist) // how loud the game plays dialogue at that distance: AI voices follow it
		}
		pcm := resample(normalizePCM(raw, 0.7), 24000)
		if wantText {
			go transcribeVanilla(id, h, n.Name, t.player, pcm)
		} else {
			vanillaUnheard(id)
		}
		if !wantSample {
			return
		}
		if f0 := medianF0(pcm); !pitchFits(f0, n.Male) {
			harvMu.Lock()
			harvStats.Discarded++
			harvMu.Unlock()
			sampleDone(id, false)
			docWrite("voice", fmt.Sprintf("sample of %s dropped: pitch %.0f Hz is the other sex's (someone else talking?)", n.Name, f0))
			return
		}
		dir := filepath.Join(voicesDir(), "game", h)
		_ = os.MkdirAll(dir, 0o755)
		p := filepath.Join(dir, fmt.Sprintf("harvest-%d.wav", time.Now().UnixMilli()))
		if err := os.WriteFile(p, makeWAV(pcm), 0o644); err != nil {
			return
		}
		harvMu.Lock()
		harvStats.Saved++
		harvStats.Last = fmt.Sprintf("%s (%s, %.1f s)", n.Name, h, pcm.Duration().Seconds())
		harvMu.Unlock()
		publish("voice", n.Name, fmt.Sprintf("Recorded a %.1f s voice sample of %s (voice %s)", pcm.Duration().Seconds(), n.Name, h), nil)
		sampleDone(id, true)
		docWrite("voice", "harvested "+p)
	}()
}

func rms(p *PCM) float64 {
	if len(p.Data) == 0 {
		return 0
	}
	var s float64
	for _, v := range p.Data {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(len(p.Data)))
}

func harvestStatus() map[string]any {
	harvMu.Lock()
	defer harvMu.Unlock()
	c := C()
	why := ""
	switch {
	case !runtimeIsWindows:
		why = "needs Windows"
	case !c.HarvestSamples:
		why = "off (Settings > Voice)"
	case c.VanillaMute == "all":
		why = "only lines ViceNet asks for (voice sampling): vanilla NPC speech is muted"
	}
	if harvErr != "" && !loopbackRunning() {
		why = "can't record the game's audio: " + harvErr
	}
	return map[string]any{"active": harvestWanted(), "enabled": c.HarvestSamples, "why": why, "source": "the game's audio only (not other programs)", "saved": harvStats.Saved, "discarded": harvStats.Discarded, "last": harvStats.Last, "capturing": loopbackRunning()}
}

// runHarvester keeps the loopback recorder running while harvesting or voice sampling is wanted.
func runHarvester() {
	for {
		want := harvestWanted() || samplingWanted() || transcribeWanted()
		if want && !loopbackRunning() {
			if err := loopbackStart(); err != nil {
				harvMu.Lock()
				harvErr = err.Error()
				harvMu.Unlock()
				logf("voice harvester: %v", err)
				time.Sleep(30 * time.Second)
			}
		} else if !want && loopbackRunning() {
			loopbackStop()
		}
		time.Sleep(2 * time.Second)
	}
}

type VoiceSampleRow struct {
	Key     string            `json:"key"` // game:HEX or npc:KEY
	Files   []string          `json:"files"`
	Seconds float64           `json:"seconds"`
	Names   []string          `json:"names"`
	Male    bool              `json:"male"`
	Clones  map[string]string `json:"clones"`
	Errors  map[string]string `json:"errors,omitempty"` // provider -> why the last clone failed
	Busy    map[string]bool   `json:"busy,omitempty"`   // provider -> cloning right now
	Need    float64           `json:"need"`             // seconds the current engine needs before it clones
	// (2.1.15) when: each recording (its file time), the first and the latest, and each clone
	FileAt  map[string]time.Time `json:"file_at"`
	FirstAt time.Time            `json:"first_at"`
	LastAt  time.Time            `json:"last_at"`
	CloneAt map[string]time.Time `json:"clone_at"`
}

func voiceSampleTable() []VoiceSampleRow {
	rows := map[string]*VoiceSampleRow{}
	dirs, _ := os.ReadDir(filepath.Join(voicesDir(), "game"))
	for _, d := range dirs {
		if d.IsDir() {
			rows["game:"+d.Name()] = &VoiceSampleRow{Key: "game:" + d.Name()}
		}
	}
	npcFiles, _ := filepath.Glob(filepath.Join(voicesDir(), "npc", "*.wav"))
	for _, f := range npcFiles {
		k := "npc:" + strings.TrimSuffix(filepath.Base(f), ".wav")
		rows[k] = &VoiceSampleRow{Key: k}
	}
	for _, n := range allNPCs() {
		if h := voiceHex(n); h != "" {
			r := rows["game:"+h]
			if r == nil {
				r = &VoiceSampleRow{Key: "game:" + h}
				rows["game:"+h] = r
			}
			r.Male = n.Male
			if len(r.Names) < 4 {
				r.Names = append(r.Names, n.Name)
			}
		}
		if r := rows["npc:"+npcFileKey(n.Key)]; r != nil && len(r.Names) == 0 {
			r.Names = []string{n.Name}
			r.Male = n.Male
		}
	}
	cl := cloneTable()
	out := []VoiceSampleRow{}
	for _, r := range rows {
		var files []string
		if strings.HasPrefix(r.Key, "game:") {
			files = sampleFiles(strings.TrimPrefix(r.Key, "game:"))
		} else {
			files = []string{filepath.Join(voicesDir(), "npc", strings.TrimPrefix(r.Key, "npc:")+".wav")}
		}
		for _, f := range files {
			if st, err := os.Stat(f); err == nil {
				r.Files = append(r.Files, filepath.Base(f))
				if b, err := os.ReadFile(f); err == nil {
					if p, err := parseWAV(b); err == nil {
						r.Seconds += p.Duration().Seconds()
					}
				}
				_ = st
			}
		}
		r.FileAt, r.FirstAt, r.LastAt = fileTimes(files)
		r.Seconds = math.Round(r.Seconds*10) / 10
		r.Clones = map[string]string{}
		r.Errors, r.Busy = map[string]string{}, map[string]bool{}
		r.Need = cloneMinFor(C().TTSEngine)
		cloneMu.Lock()
		for _, pv := range []string{"inworld", "elevenlabs"} {
			if e := cloneErr[pv+"|"+r.Key]; e != "" {
				r.Errors[pv] = e
			}
			if _, b := cloning[pv+"|"+r.Key]; b {
				r.Busy[pv] = true
			}
		}
		cloneMu.Unlock()
		for k, v := range cl {
			if strings.HasSuffix(k, "|"+r.Key) || (strings.HasPrefix(r.Key, "npc:") && strings.HasSuffix(k, "|npc:"+strings.Replace(strings.TrimPrefix(r.Key, "npc:"), "_", ":", 1))) {
				r.Clones[strings.SplitN(k, "|", 2)[0]] = v
			}
		}
		r.CloneAt = map[string]time.Time{}
		cloneMu.Lock()
		for _, pv := range []string{"inworld", "elevenlabs"} {
			for _, kk := range refKeyVariants(r.Key) {
				if t, ok := cloneAt[pv+"|"+kk]; ok {
					r.CloneAt[pv] = t
				}
			}
		}
		cloneMu.Unlock()
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if (len(out[i].Files) > 0) != (len(out[j].Files) > 0) {
			return len(out[i].Files) > 0
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// ---------------------------------------------------------------- what this game voice actually says
// Each recorded vanilla line is also transcribed (speech-to-text) into voices\game\<VOICE>\lines.txt. NPCs
// with that voice get those lines in their prompt as examples of how they really talk: the game's own writing
// sets their slang, rhythm and attitude.

var linesMu sync.Mutex

func saveVoiceLine(hex, who, text string) {
	if hex == "" {
		return
	}
	linesMu.Lock()
	defer linesMu.Unlock()
	p := filepath.Join(voicesDir(), "game", hex, "lines.txt")
	old, _ := os.ReadFile(p)
	for _, l := range strings.Split(string(old), "\n") {
		if strings.EqualFold(strings.TrimSpace(l), text) {
			return
		}
	}
	lines := strings.Split(strings.TrimSpace(string(old)), "\n")
	if len(old) == 0 {
		lines = nil
	}
	lines = append(lines, text)
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	publish("voice", who, fmt.Sprintf("Voice %s says: %q (style example for NPCs with this voice)", hex, text), nil)
}

// voiceLines: up to max lines this NPC's game voice has said (newest first).
func voiceLines(n NPC, max int) []string {
	h := voiceHex(n)
	if h == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(voicesDir(), "game", h, "lines.txt"))
	if err != nil {
		return nil
	}
	var out []string
	ls := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(ls) - 1; i >= 0 && len(out) < max; i-- {
		if t := strings.TrimSpace(ls[i]); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// ---- voice cloning limits (2.0.31): progressive, like voice design's. Inworld allows 2 clone requests a minute
// and a plan has a voice cap (100); ViceNet kept asking for 6 voices every 10 s and got 429s and "maximum number
// of custom voices" back each time.
var (
	cloneFull      = map[string]bool{}      // provider -> the plan's voice cap is reached (no more clones this session)
	clonePause     = map[string]time.Time{} // provider -> no request before this (429 back-off)
	clone429s      = map[string]int{}       // provider -> 429s in a row
	cloneSent      = map[string][]time.Time{}
	cloneFailCount = map[string]int{} // clone key -> failures
)

// cloneGap: the wait between two clone requests: 35 s for the first 5 in an hour, then 2 min, then 10 min after 15.
func cloneGap(n int) time.Duration {
	switch {
	case n >= 15:
		return 10 * time.Minute
	case n >= 5:
		return 2 * time.Minute
	}
	return 35 * time.Second
}

// cloneGateLocked (cloneMu held): why no clone request may go out now ("" = it may; the slot is taken).
func cloneGateLocked(provider string) string {
	if cloneFull[provider] || dvFullFor(provider) {
		return provider + ": the plan's custom voice limit is reached (no new clones this session)"
	}
	now := time.Now()
	if now.Before(clonePause[provider]) {
		return provider + ": voice cloning paused (rate limit) until " + clonePause[provider].Format("15:04:05")
	}
	var hour []time.Time
	for _, t := range cloneSent[provider] {
		if now.Sub(t) < time.Hour {
			hour = append(hour, t)
		}
	}
	cloneSent[provider] = hour
	if len(hour) > 0 && now.Sub(hour[len(hour)-1]) < cloneGap(len(hour)) {
		return provider + ": voice cloning is paced (next one shortly)"
	}
	cloneSent[provider] = append(hour, now)
	return ""
}

// cloneResultLocked: book what a clone request answered; true = don't announce the error (a limit, said once).
func cloneResultLocked(provider, key string, err error) bool {
	if err == nil {
		clone429s[provider] = 0
		delete(cloneFailCount, key)
		return false
	}
	msg := err.Error()
	cloneFailCount[key]++
	switch {
	case strings.Contains(msg, "maximum number of custom voices") || strings.Contains(msg, "voice limit"):
		was := cloneFull[provider]
		cloneFull[provider] = true
		if !was {
			go publish("system", "", fmt.Sprintf("%s: your plan's custom voice limit is reached. No more voice clones this session; people use the closest voice there is. Delete voices you don't need in your %s account to free slots.", provider, provider), nil)
		}
		return true
	case strings.Contains(msg, "HTTP 429"):
		clone429s[provider]++
		sec := 60
		if m := retryInRe.FindStringSubmatch(msg); m != nil {
			fmt.Sscanf(m[1], "%d", &sec)
		}
		d := time.Duration(sec+5) * time.Second << uint(min(clone429s[provider]-1, 5)) // doubles each time, up to 32x
		if d > 30*time.Minute {
			d = 30 * time.Minute
		}
		clonePause[provider] = time.Now().Add(d)
		return clone429s[provider] > 1
	}
	return false
}

// cloneRetryAfter: a failed clone of the same voice is tried again after 10 min, then 30 min, then 2 hours.
func cloneRetryAfter(key string) time.Duration {
	switch n := cloneFailCount[key]; {
	case n >= 3:
		return 2 * time.Hour
	case n == 2:
		return 30 * time.Minute
	}
	return 10 * time.Minute
}
