package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 1.18: more people get their own Inworld/ElevenLabs voice, and get it before they speak.
//   - people near the player who have a speech style (quick bio or bio) get a voice designed ahead of time,
//     closest first (the hourly cap still applies; similar people share a voice);
//   - a line from someone whose design is being made waits for it (up to 7 s, not in fights) instead of going out
//     in a stock voice.

func runVoicePrep() {
	t := time.NewTicker(4 * time.Second)
	for range t.C {
		c := C()
		s := currentWorld()
		if s == nil || !gameActive() || !c.VoiceDesign || (c.TTSEngine != "inworld" && c.TTSEngine != "elevenlabs") {
			continue
		}
		var ps []Ped
		for _, p := range s.Peds {
			if p.Human && !p.Dead && p.PC == 0 && s.distToPlayer(p) <= nearbyR() {
				ps = append(ps, p)
			}
		}
		sort.Slice(ps, func(i, j int) bool { return s.distToPlayer(ps[i]) < s.distToPlayer(ps[j]) })
		started := 0
		for _, p := range ps {
			if started >= 2 {
				break
			}
			n := npcSnapshot(p.ID)
			if n.Key == "" || hasVoiceOverride(n) {
				continue
			}
			if designedVoiceReady(c.TTSEngine, n) == "" && designBusy(c.TTSEngine, n) {
				started++
			}
		}
	}
}

func designBusy(provider string, n NPC) bool {
	dvMu.Lock()
	defer dvMu.Unlock()
	return dvBusy[provider+"|"+n.Key]
}

// waitDesigned: their voice is being designed right now: wait for it (max d).
func waitDesigned(provider string, n NPC, d time.Duration) string {
	for t0 := time.Now(); time.Since(t0) < d; {
		if !designBusy(provider, n) {
			return designedVoiceReady(provider, n)
		}
		time.Sleep(250 * time.Millisecond)
	}
	return ""
}

// fallbackSpeechStyle (1.19): a speech style for someone without a quick bio or bio yet, from where they are,
// their group and their ped model (the same hints the first line of dialogue uses).
func fallbackSpeechStyle(n NPC) string {
	st := strings.TrimSpace(speechStyleFor(n, npcPedID(n)))
	if st != "" {
		return st
	}
	parts := []string{"a Vice City local, casual American street talk"}
	if n.PedType != "" {
		parts = append(parts, n.PedType)
	}
	return strings.Join(parts, "; ")
}

// savePreview: the new voice saying its preview line, kept next to the library (voices\library\<id>.wav).
func savePreview(provider, id string, n NPC) {
	pcm, err := synthesizeT(previewLine(n), id, "", false)
	if err != nil || pcm == nil || len(pcm.Data) == 0 {
		return
	}
	dir := filepath.Join(voicesDir(), "library")
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, strings.NewReplacer(":", "_", "/", "_", "\\", "_").Replace(id)+".wav")
	if os.WriteFile(path, makeWAV(pcm), 0o644) != nil {
		return
	}
	dvMu.Lock()
	for i := range dvVoices {
		if dvVoices[i].VoiceID == id && dvVoices[i].Provider == provider {
			dvVoices[i].Preview = path
		}
	}
	saveDesignedLocked()
	dvMu.Unlock()
}

// registerClone (1.19): a cloned voice joins the library with the speech pattern of who it was cloned for and
// the samples it was made from, so people who talk like them can share it too.
func registerClone(provider, id string, n NPC, files []string) {
	if id == "" {
		return
	}
	style := strings.TrimSpace(speechStyleOf(n))
	if style == "" {
		style = fallbackSpeechStyle(n)
	}
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	for i, v := range dvVoices {
		if v.VoiceID == id && v.Provider == provider {
			if len(dvVoices[i].Samples) == 0 {
				dvVoices[i].Samples = files
				saveDesignedLocked()
			}
			return
		}
	}
	dvVoices = append(dvVoices, DesignedVoice{Provider: provider, VoiceID: id, Prompt: "cloned from the game voice of " + n.Name, Male: n.Male,
		Age: ageOf(n), Accent: accentOf(style), Words: styleWords(style), For: n.Name, Made: time.Now(), Kind: "cloned", Style: style, Samples: files})
	saveDesignedLocked()
}

// interimVoice (1.21.1): while their own voice is still being designed (or the design failed), the closest
// designed or cloned voice of the same sex in the library, instead of a stock voice. Not kept.
func interimVoice(provider string, n NPC) string {
	if !C().VoiceDesign {
		return ""
	}
	style := speechStyleOf(n)
	if strings.TrimSpace(style) == "" {
		style = fallbackSpeechStyle(n)
	}
	male, age, accent, words := n.Male, ageOf(n), accentOf(style), styleWords(style)
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	best, id := 0.0, ""
	for _, v := range dvVoices {
		if v.Provider != provider || v.Male != male {
			continue
		}
		if sc := voiceScore(v, male, age, accent, words); sc > best {
			best, id = sc, v.VoiceID
		}
	}
	if best >= 0.4 {
		return id
	}
	return ""
}

// effectiveVoice (1.21.1): the voice their next line is said in and where it comes from, worked out the way
// synthesizeNPC does it but without designing or cloning anything (for the dashboard).
func effectiveVoice(n NPC) (string, string) {
	c := C()
	stock := voiceFor(n)
	if hasVoiceOverride(n) {
		return stock, "override"
	}
	if c.TTSEngine != "inworld" && c.TTSEngine != "elevenlabs" {
		return stock, "stock"
	}
	designed := ""
	if c.VoiceDesign {
		if a, ok := designedFor(c.TTSEngine, n.Key); ok {
			designed = a.VoiceID
		}
	}
	cloned := ""
	if c.VoiceCloning {
		if sk, _ := referenceFor(n); sk != "" {
			cloneMu.Lock()
			cloned = clones[c.TTSEngine+"|"+sk]
			cloneMu.Unlock()
		}
	}
	order := [][2]string{{designed, "designed"}, {cloned, "cloned"}}
	if !c.VoiceDesignFirst {
		order[0], order[1] = order[1], order[0]
	}
	for _, o := range order {
		if o[0] != "" {
			return o[0], o[1]
		}
	}
	if v := interimVoice(c.TTSEngine, n); v != "" {
		return v, "matched (own voice pending)"
	}
	return stock, "stock"
}

// samplesOrPreview (1.23): a designed voice has no source samples: its sample is the preview line it was
// saved with (made now for voices that never got one).
func samplesOrPreview(v DesignedVoice) []string {
	if len(v.Samples) > 0 {
		return v.Samples
	}
	if v.Preview != "" && v.Preview != "-" {
		return []string{v.Preview}
	}
	return nil
}

// runVoiceSamples: every voice in the library without a sample gets its preview recorded, one every 20 s.
func runVoiceSamples() {
	for {
		time.Sleep(20 * time.Second)
		c := C()
		if c.TTSEngine != "inworld" && c.TTSEngine != "elevenlabs" {
			continue
		}
		dvMu.Lock()
		loadDesigned()
		var pick *DesignedVoice
		for i := range dvVoices {
			v := dvVoices[i]
			if v.Provider == c.TTSEngine && v.Preview == "" && len(v.Samples) == 0 {
				pick = &v
				break
			}
		}
		dvMu.Unlock()
		if pick == nil {
			continue
		}
		n := NPC{Name: pick.For, Male: pick.Male, Age: pick.Age}
		savePreview(pick.Provider, pick.VoiceID, n)
		dvMu.Lock()
		for i := range dvVoices {
			if dvVoices[i].VoiceID == pick.VoiceID && dvVoices[i].Preview == "" {
				dvVoices[i].Preview = "-" // failed: don't retry every 20 s
			}
		}
		dvMu.Unlock()
	}
}

func isLibraryVoice(id string) bool {
	dvMu.Lock()
	defer dvMu.Unlock()
	for _, v := range dvVoices {
		if v.VoiceID == id {
			return true
		}
	}
	return false
}

// voiceRefused: the TTS said the voice doesn't exist or isn't this account's.
func voiceRefused(err error) bool {
	l := strings.ToLower(err.Error())
	return strings.Contains(l, "http 404") || strings.Contains(l, "http 403") || (strings.Contains(l, "http 400") && strings.Contains(l, "voice")) ||
		strings.Contains(l, "not found") || strings.Contains(l, "permission")
}

var rescued = map[string]string{}

// rescueVoice: clone an unusable library voice from its sample on this account and swap it in everywhere;
// without a sample it leaves the library (its people get a new design). Returns the new voice id or "".
func rescueVoice(id string) string {
	dvMu.Lock()
	if nv, ok := rescued[id]; ok {
		dvMu.Unlock()
		return nv
	}
	rescued[id] = ""
	var v *DesignedVoice
	for i := range dvVoices {
		if dvVoices[i].VoiceID == id {
			c := dvVoices[i]
			v = &c
		}
	}
	dvMu.Unlock()
	if v == nil {
		return ""
	}
	nv := ""
	if len(v.Samples) > 0 {
		name := viceNetVoiceName(v.Male, styleTags(v.Style), firstNonEmpty(v.For, "voice")+id[len(id)-min(8, len(id)):], v.Accent) // (2.0.32)
		if got, err := inworldClone(name, v.Samples); err == nil && got != "" {
			nv = got
		} else if err != nil {
			logf("voice %s: can't be used on this Inworld account and cloning it failed: %v", id, err)
		}
	}
	dvMu.Lock()
	defer dvMu.Unlock()
	for i := 0; i < len(dvVoices); i++ {
		if dvVoices[i].VoiceID != id {
			continue
		}
		if nv != "" {
			dvVoices[i].VoiceID, dvVoices[i].Kind = nv, "cloned"
		} else {
			dvVoices = append(dvVoices[:i], dvVoices[i+1:]...)
			i--
		}
	}
	for k, a := range dvAssign {
		if a.VoiceID == id {
			if nv != "" {
				a.VoiceID = nv
				dvAssign[k] = a
			} else {
				delete(dvAssign, k)
			}
		}
	}
	rescued[id] = nv
	saveDesignedLocked()
	return nv
}
