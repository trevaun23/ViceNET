package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Designed voices (1.15). The quick bio's speech_style (and the full bio's, when there is one) describes how a
// person sounds, and it fits their look. Inworld (POST /voices/v1/voices:design, then :publish) and ElevenLabs
// (POST /v1/text-to-voice/design, then /v1/text-to-voice) can make a voice from such a description.
//
// Voices are shared on a score: someone whose speech style is close enough to a voice already designed (same
// sex, a similar age, the same accent, overlapping words) gets that voice. Someone who doesn't fit any well
// enough gets a voice of their own. Every person keeps the voice they were given.

type DesignedVoice struct {
	Provider string    `json:"provider"`
	VoiceID  string    `json:"voice_id"`
	Prompt   string    `json:"prompt"`
	Male     bool      `json:"male"`
	Age      int       `json:"age"`
	Accent   string    `json:"accent,omitempty"`
	Words    []string  `json:"words"`
	For      string    `json:"for"` // the person it was designed for
	Made     time.Time `json:"made"`
	// 1.19: the voice library: every Inworld/ElevenLabs voice ViceNet made, designed or cloned, with the speech
	// pattern it stands for and the audio behind it (the clone's game samples, or a preview of the design)
	Kind    string   `json:"kind,omitempty"` // designed | cloned
	Style   string   `json:"style,omitempty"`
	Samples []string `json:"samples,omitempty"`
	Preview string   `json:"preview,omitempty"` // a WAV of it saying the preview line
	// 2.0.13: imported voices: the provider's own sample, played straight from its URL
	PreviewURL string `json:"preview_url,omitempty"`
}

type voiceAssign struct {
	VoiceID string    `json:"voice_id"`
	Score   float64   `json:"score"` // 1 = designed for them
	Name    string    `json:"name"`
	At      time.Time `json:"at"`
}

var (
	dvMu      sync.Mutex
	dvVoices  []DesignedVoice
	dvAssign  = map[string]voiceAssign{} // provider|npc key
	dvBusy    = map[string]bool{}
	dvErrAt   = map[string]time.Time{}
	dvLoaded  bool
	dvRecent  []time.Time // designs in the last hour (a cap, so a crowd doesn't run up a bill)
	dvDesignQ = make(chan struct{}, 1)
)

func designedFile() string { return filepath.Join(voicesDir(), "designed.json") }

func loadDesigned() {
	if dvLoaded {
		return
	}
	dvLoaded = true
	defer loadBundled()
	b, err := os.ReadFile(designedFile())
	if err != nil {
		return
	}
	var f struct {
		Voices []DesignedVoice        `json:"voices"`
		Assign map[string]voiceAssign `json:"assign"`
	}
	if json.Unmarshal(b, &f) == nil {
		dvVoices = f.Voices
		if f.Assign != nil {
			dvAssign = f.Assign
		}
	}
}

// loadBundled (1.23): the voices that ship with ViceNet (voices\bundled): designed with Inworld, each with its
// prompt and a sample line. They join the library so people who talk like them get them right away.
func loadBundled() {
	dir := filepath.Join(voicesDir(), "bundled")
	b, err := os.ReadFile(filepath.Join(dir, "designed.json"))
	if err != nil {
		return
	}
	var f struct {
		Voices []DesignedVoice `json:"voices"`
	}
	if json.Unmarshal(b, &f) != nil {
		return
	}
	have := map[string]bool{}
	for _, v := range dvVoices {
		have[v.VoiceID] = true
	}
	added := 0
	for _, v := range f.Voices {
		if have[v.VoiceID] || v.VoiceID == "" {
			continue
		}
		if v.Preview != "" && !filepath.IsAbs(v.Preview) {
			v.Preview = filepath.Join(dir, filepath.FromSlash(v.Preview))
		}
		if v.Preview != "" {
			v.Samples = []string{v.Preview}
		}
		v.Kind = "bundled"
		dvVoices = append(dvVoices, v)
		added++
	}
	if added > 0 {
		saveDesignedLocked()
	}
}

func saveDesignedLocked() {
	_ = os.MkdirAll(voicesDir(), 0o755)
	b, _ := json.MarshalIndent(map[string]any{"voices": dvVoices, "assign": dvAssign}, "", " ")
	_ = os.WriteFile(designedFile(), b, 0o644)
}

// speechStyleOf: how this person talks, from the full bio or the quick bio.
func speechStyleOf(n NPC) string {
	if n.Bio != nil && strings.TrimSpace(n.Bio.SpeechStyle) != "" {
		return n.Bio.SpeechStyle
	}
	if n.Quick != nil {
		return n.Quick.SpeechStyle
	}
	return ""
}

var accentWords = []string{"cuban", "haitian", "jamaican", "puerto rican", "dominican", "colombian", "venezuelan", "mexican", "latino", "hispanic",
	"spanish", "spanglish", "southern", "country", "redneck", "cajun", "texan", "new york", "brooklyn", "bronx", "boston", "jersey", "chicago",
	"midwest", "canadian", "british", "english", "cockney", "scottish", "irish", "australian", "russian", "eastern european", "german",
	"french", "italian", "brazilian", "portuguese", "caribbean", "creole", "bahamian", "african american", "aave", "valley girl", "surfer",
	"asian", "chinese", "vietnamese", "korean", "indian", "arab", "israeli", "polish", "ukrainian", "swedish", "dutch"}

// accentOf: the first accent the style names ("" = general American).
func accentOf(style string) string {
	low := strings.ToLower(style)
	best, at := "", len(low)+1
	for _, a := range accentWords {
		if i := strings.Index(low, a); i >= 0 && i < at {
			best, at = a, i
		}
	}
	switch best {
	case "latino", "hispanic", "spanglish", "spanish":
		return "latino"
	case "country", "redneck", "texan", "cajun":
		return "southern"
	case "brooklyn", "bronx", "jersey":
		return "new york"
	case "english", "cockney":
		return "british"
	}
	return best
}

var styleStop = map[string]bool{"and": true, "the": true, "a": true, "an": true, "with": true, "of": true, "to": true, "in": true, "on": true,
	"his": true, "her": true, "their": true, "they": true, "he": true, "she": true, "is": true, "are": true, "that": true, "like": true,
	"but": true, "or": true, "for": true, "when": true, "at": true, "as": true, "lot": true, "lots": true, "uses": true, "use": true,
	"talks": true, "talk": true, "speaks": true, "speech": true, "voice": true, "tone": true, "words": true, "word": true, "very": true,
	"bit": true, "some": true, "often": true, "sometimes": true, "always": true, "never": true, "not": true, "no": true, "into": true,
	"from": true, "every": true, "other": true, "out": true, "up": true, "about": true, "it": true, "its": true, "them": true, "who": true}

var styleWordRe = regexp.MustCompile(`[a-z]+`)

// styleWords: the describing words of a speech style, lightly stemmed.
func styleWords(style string) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range styleWordRe.FindAllString(strings.ToLower(style), -1) {
		if len(w) < 3 || styleStop[w] {
			continue
		}
		for _, suf := range []string{"ing", "ly", "ed", "es", "s"} {
			if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
				w = strings.TrimSuffix(w, suf)
				break
			}
		}
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

func ageOf(n NPC) int {
	if a := clampAge(n, n.Age); a > 0 {
		return a
	}
	if n.Quick != nil && n.Quick.Age > 0 {
		return n.Quick.Age
	}
	switch parseModelName(n.ModelName).Age {
	case "young":
		return 24
	case "older":
		return 64
	}
	return 40
}

// normAccent (2.0.52): an accent as the library stores it ("General American", "American (en_US)", "Miami Cuban")
// in the words accentOf uses: general / standard / neutral American is "" (what accentOf gives for no accent),
// a known accent word its accentOf form, anything else lowercased.
func normAccent(a string) string {
	low := strings.ToLower(strings.TrimSpace(a))
	if low == "" {
		return ""
	}
	if x := accentOf(low); x != "" {
		return x
	}
	for _, g := range []string{"general american", "standard american", "neutral", "american", "en_us", "en-us", "us english", "west coast", "midwest"} {
		if strings.Contains(low, g) {
			return ""
		}
	}
	return low
}

var latinAccents = map[string]bool{"cuban": true, "puerto rican": true, "dominican": true, "colombian": true, "venezuelan": true,
	"mexican": true, "latino": true, "brazilian": true}

// accentFit: 0 the same, else the penalty for the difference (2.0.52: two Latin American accents are close).
func accentFit(a, b string, heavy float64) float64 {
	a, b = normAccent(a), normAccent(b)
	switch {
	case a == b:
		return 0
	case latinAccents[a] && latinAccents[b]:
		return 0.1
	case a == "" || b == "":
		return 0.2
	}
	return heavy
}

// voiceScore: how well a designed voice fits someone, 0-1. A different sex never fits.
func voiceScore(v DesignedVoice, male bool, age int, accent string, words []string) float64 {
	if v.Male != male {
		return 0
	}
	inter, set := 0, map[string]bool{}
	for _, w := range v.Words {
		set[w] = true
	}
	for _, w := range words {
		if set[w] {
			inter++
		}
	}
	union := len(v.Words) + len(words) - inter
	jac := 0.0
	if union > 0 {
		jac = float64(inter) / float64(union)
	}
	d := age - v.Age
	if d < 0 {
		d = -d
	}
	if v.Kind == "imported" {
		// (2.0.52) an imported voice is described by how it SOUNDS (warm, raspy, bright), while a person's speech
		// style is how they TALK (slang, swearing, pace): the words rarely meet, so they count for little here.
		// What decides is sex, age and accent. Before, the words carried the score and "General American" counted
		// as a different accent: not one of the imported voices ever reached the 70% needed.
		s := 0.6 + min(1, jac*2.2)*0.2
		switch {
		case d <= 6:
			s += 0.2
		case d <= 12:
			s += 0.12
		case d > 20:
			s -= 0.3
		}
		s -= accentFit(accent, v.Accent, 0.45)
		return max(0, min(1, s))
	}
	// words: the shared describing words (Jaccard, scaled: two styles rarely share more than half their words)
	s := 0.35 + min(1, jac*2.2)*0.45
	// age: same band is best; 15+ years apart sounds wrong
	switch {
	case d <= 6:
		s += 0.2
	case d <= 12:
		s += 0.1
	case d > 20:
		s -= 0.25
	}
	// accent: a Cuban grandmother can't borrow a Texan's voice
	s -= accentFit(accent, v.Accent, 0.45)
	return max(0, min(1, s))
}

// voiceDesignPrompt: the description sent to the provider.
func voiceDesignPrompt(n NPC, style string) string {
	sex := "Male"
	if !n.Male {
		sex = "Female"
	}
	who := ""
	if n.Quick != nil && n.Quick.Occupation != "" {
		who = ", " + n.Quick.Occupation
	} else if n.Occupation != "" {
		who = ", " + n.Occupation
	}
	p := fmt.Sprintf("%s, about %d years old%s, from Vice City in Leonida (GTA VI's Miami). How they talk: %s. Natural, unpolished street voice, recorded close, no narrator or announcer tone.",
		sex, ageOf(n), who, strings.TrimSpace(style))
	p = asciiOnly(p)                                                               // (1.16.2) Inworld refuses anything but printable ASCII (no em-dashes, curly quotes...)
	p = strings.NewReplacer("*", "", "--", ", ", " - ", ", ", "_", " ").Replace(p) // (1.19) plain punctuation only
	if len(p) > 950 {
		p = p[:950]
	}
	return p
}

// designedVoiceReady: the designed voice for this person if they have one (or one fits well enough); otherwise
// it's matched or designed in the background and this line uses another voice.
func designedVoiceReady(provider string, n NPC) string {
	c := C()
	if !c.VoiceDesign || (provider != "inworld" && provider != "elevenlabs") {
		return ""
	}
	style := speechStyleOf(n)
	if strings.TrimSpace(style) == "" {
		// (1.19) no quick bio or bio yet: a first idea from where they are and what the game made them, so they
		// still get a voice that fits instead of a stock one
		style = fallbackSpeechStyle(n)
	}
	key := provider + "|" + n.Key
	dvMu.Lock()
	loadDesigned()
	male, age, accent, words := n.Male, ageOf(n), accentOf(style), styleWords(style)
	if a, ok := dvAssign[key]; ok && a.VoiceID != "" {
		// (2.0.52) someone who only borrowed another person's voice (not their own design or clone), and isn't one
		// of the people you know (they keep the voice you know them by): an imported voice that fits them better
		// takes over
		if a.Score < 1 && n.VNID == "" && !importedVoiceID(provider, a.VoiceID) {
			thr := c.VoiceDesignMatch
			if thr <= 0 {
				thr = 0.7
			}
			bi, bs := -1, 0.0
			for i, v := range dvVoices {
				if v.Provider == provider && v.Kind == "imported" {
					if sc := voiceScore(v, male, age, accent, words); sc > bs {
						bi, bs = i, sc
					}
				}
			}
			if bi >= 0 && bs >= thr && bs > a.Score+0.05 {
				bi, bs = spreadImported(provider, n.Key, male, age, accent, words, bs, thr)
				v := dvVoices[bi]
				dvAssign[key] = voiceAssign{VoiceID: v.VoiceID, Score: bs, Name: n.Name, At: time.Now()}
				saveDesignedLocked()
				dvMu.Unlock()
				publish("voice", n.Name, fmt.Sprintf("Voice: your imported voice %s (fit %.0f%%)", v.For, bs*100), nil)
				return v.VoiceID
			}
		}
		dvMu.Unlock()
		return a.VoiceID
	}
	// share an existing voice when it fits well enough (no API call, so right away)
	bestI, best := -1, 0.0
	for i, v := range dvVoices {
		if v.Provider != provider {
			continue
		}
		if sc := voiceScore(v, male, age, accent, words); sc > best {
			bestI, best = i, sc
		}
	}
	thr := c.VoiceDesignMatch
	if thr <= 0 {
		thr = 0.7
	}
	if bestI >= 0 && best >= thr && dvVoices[bestI].Kind == "imported" {
		bestI, best = spreadImported(provider, n.Key, male, age, accent, words, best, thr) // (2.0.52) not everyone the same one
	}
	if bestI >= 0 && best >= thr {
		v := dvVoices[bestI]
		dvAssign[key] = voiceAssign{VoiceID: v.VoiceID, Score: best, Name: n.Name, At: time.Now()}
		saveDesignedLocked()
		dvMu.Unlock()
		if v.Kind == "imported" {
			publish("voice", n.Name, fmt.Sprintf("Voice: your imported voice %s (fit %.0f%%)", v.For, best*100), nil)
		} else {
			publish("voice", n.Name, fmt.Sprintf("Voice: shares the voice designed for %s (fit %.0f%%)", v.For, best*100), nil)
		}
		return v.VoiceID
	}
	if dvBusy[key] || time.Since(dvErrAt[key]) < 10*time.Minute {
		dvMu.Unlock()
		return ""
	}
	// (1.31) the provider's limits: a full account (Inworld: 100 custom voices) or a rate limit (2 requests a
	// minute) means no new design now: the closest existing voice is used instead, and kept when the account is full
	if dvFull[provider] || time.Now().Before(dvPauseUntil[provider]) {
		if bestI >= 0 && best >= 0.3 {
			v := dvVoices[bestI]
			if dvFull[provider] {
				dvAssign[key] = voiceAssign{VoiceID: v.VoiceID, Score: best, Name: n.Name, At: time.Now()}
				saveDesignedLocked()
			}
			dvMu.Unlock()
			return v.VoiceID
		}
		dvMu.Unlock()
		return ""
	}
	// over the hourly cap: the closest voice of the same sex for now (if any fits at all)
	cut := time.Now().Add(-time.Hour)
	recent := dvRecent[:0]
	for _, t := range dvRecent {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	dvRecent = recent
	if lim := c.VoiceDesignPerHour; lim > 0 && len(dvRecent) >= lim {
		dvMu.Unlock()
		if bestI >= 0 && best >= 0.4 {
			return dvVoices[bestI].VoiceID // not kept: they get their own when the cap allows
		}
		return ""
	}
	dvBusy[key] = true
	dvRecent = append(dvRecent, time.Now())
	dvMu.Unlock()
	go func() {
		dvDesignQ <- struct{}{} // one design at a time
		defer func() { <-dvDesignQ }()
		// (1.31) paced: a design is two requests (design + publish) and Inworld allows 2 a minute
		dvMu.Lock()
		wait := time.Until(dvLastDesign[provider].Add(65 * time.Second))
		dvMu.Unlock()
		if wait > 0 {
			time.Sleep(wait)
		}
		dvMu.Lock()
		dvLastDesign[provider] = time.Now()
		dvMu.Unlock()
		id, err := designVoice(provider, n, style)
		dvMu.Lock()
		defer dvMu.Unlock()
		delete(dvBusy, key)
		if err != nil {
			dvErrAt[key] = time.Now()
			msg := err.Error()
			switch {
			case strings.Contains(msg, "maximum number of custom voices") || strings.Contains(msg, "voice limit"):
				if !dvFull[provider] {
					dvFull[provider] = true // (2.0.31) voice cloning stops too (same account limit)
					go publish("system", "", fmt.Sprintf("%s: your plan's custom voice limit is reached. New people now share the closest existing voice (no more designs this session). Delete voices you don't need in your %s account to free slots.", provider, provider), nil)
				}
			case strings.Contains(msg, "HTTP 429"):
				sec := 60
				if m := retryInRe.FindStringSubmatch(msg); m != nil {
					fmt.Sscanf(m[1], "%d", &sec)
				}
				dvPauseUntil[provider] = time.Now().Add(time.Duration(sec+5) * time.Second)
			default:
				if time.Since(dvLastErrNote[provider]) > 10*time.Minute {
					dvLastErrNote[provider] = time.Now()
					go publish("system", "", fmt.Sprintf("Designing a voice for %s on %s failed: %v", n.Name, provider, err), nil)
				}
			}
			return
		}
		dvVoices = append(dvVoices, DesignedVoice{Provider: provider, VoiceID: id, Prompt: voiceDesignPrompt(n, style), Male: male, Age: age,
			Accent: accent, Words: words, For: n.Name, Made: time.Now(), Kind: "designed", Style: style})
		go savePreview(provider, id, n)
		dvAssign[key] = voiceAssign{VoiceID: id, Score: 1, Name: n.Name, At: time.Now()}
		saveDesignedLocked()
		go publish("voice", n.Name, fmt.Sprintf("Designed a new voice for %s on %s from their speech style", n.Name, provider), nil)
		docWrite("voice", fmt.Sprintf("designed %s for %s -> %s", provider, n.Name, id))
	}()
	return ""
}

func designVoice(provider string, n NPC, style string) (string, error) {
	prompt := voiceDesignPrompt(n, style)
	rec := &AICall{Time: time.Now(), Kind: "tts", Role: "voice_design", Provider: provider, Model: n.Name, Input: prompt}
	defer recordCall(rec)
	var id string
	var err error
	switch provider {
	case "inworld":
		id, err = inworldDesign(n, prompt)
	case "elevenlabs":
		id, err = elevenDesign(n, prompt)
	default:
		err = fmt.Errorf("%s can't design voices", provider)
	}
	if err != nil {
		rec.Error = err.Error()
		return "", err
	}
	rec.Response, rec.Status = id, 200
	return id, nil
}

// previewLine: what the voice says while it's designed (Inworld: 50-400 characters).
func previewLine(n NPC) string {
	about := "the heat, the traffic on the causeway and the rent going up again"
	if n.Quick != nil && strings.TrimSpace(n.Quick.TalksAbout) != "" {
		about = strings.TrimSpace(n.Quick.TalksAbout)
		if len(about) > 160 {
			about = about[:160]
		}
	}
	return "Man, you don't even know. Every day it's something else down here. Lately it's " + strings.TrimRight(about, ". ") +
		". Anyway, what do you want? I got somewhere to be."
}

func inworldDesign(n NPC, prompt string) (string, error) {
	raw, err := inworldPost("/voices/v1/voices:design", map[string]any{
		"designPrompt": prompt, "previewText": asciiOnly(previewLine(n)), "languageCode": "en-US",
		"voiceDesignConfig": map[string]any{"numberOfSamples": 1},
	})
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 403") {
			err = fmt.Errorf("your Inworld API key can't create voices (it needs Write access to voices). %v", err)
		}
		return "", err
	}
	var out struct {
		PreviewVoices []struct {
			VoiceID string `json:"voiceId"`
		} `json:"previewVoices"`
	}
	_ = json.Unmarshal(raw, &out)
	if len(out.PreviewVoices) == 0 || out.PreviewVoices[0].VoiceID == "" {
		return "", fmt.Errorf("Inworld returned no preview voice: %s", truncate(string(raw), 200))
	}
	draft := out.PreviewVoices[0].VoiceID
	// publish it: drafts are deleted after 3 days
	raw, err = inworldPost("/voices/v1/voices/"+draft+":publish", map[string]any{
		"displayName": asciiOnly(viceNetVoiceName(n.Male, styleTags(prompt), firstNonEmpty(n.VNID, n.Name), prompt)), "description": truncate(prompt, 300), "tags": []string{"vicenet"},
	})
	if err != nil {
		return "", fmt.Errorf("publishing the designed voice: %v", err)
	}
	var pub struct {
		VoiceID string `json:"voiceId"`
	}
	_ = json.Unmarshal(raw, &pub)
	return firstNonEmpty(pub.VoiceID, draft), nil
}

func elevenPost(path string, body any) ([]byte, error) {
	key := ttsKey("elevenlabs")
	if key == "" {
		return nil, errors.New("no ElevenLabs API key (API Keys page)")
	}
	bb, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", elevenBase()+path, bytes.NewReader(bb))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("xi-api-key", key)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

func elevenDesign(n NPC, prompt string) (string, error) {
	raw, err := elevenPost("/text-to-voice/design", map[string]any{"voice_description": prompt, "auto_generate_text": true})
	if err != nil {
		return "", err
	}
	var out struct {
		Previews []struct {
			GeneratedVoiceID string `json:"generated_voice_id"`
		} `json:"previews"`
	}
	_ = json.Unmarshal(raw, &out)
	if len(out.Previews) == 0 || out.Previews[0].GeneratedVoiceID == "" {
		return "", fmt.Errorf("ElevenLabs returned no preview: %s", truncate(string(raw), 200))
	}
	raw, err = elevenPost("/text-to-voice", map[string]any{"voice_name": viceNetVoiceName(n.Male, styleTags(prompt), firstNonEmpty(n.VNID, n.Name), prompt), "voice_description": prompt,
		"generated_voice_id": out.Previews[0].GeneratedVoiceID})
	if err != nil {
		return "", fmt.Errorf("saving the designed voice: %v", err)
	}
	var v struct {
		VoiceID string `json:"voice_id"`
	}
	_ = json.Unmarshal(raw, &v)
	if v.VoiceID == "" {
		return "", fmt.Errorf("ElevenLabs didn't return a voice id: %s", truncate(string(raw), 200))
	}
	return v.VoiceID, nil
}

// designedFor: the designed voice someone has (for the dashboard), "" if none.
func designedFor(provider, key string) (voiceAssign, bool) {
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	a, ok := dvAssign[provider+"|"+key]
	return a, ok
}

// designedTable: every designed voice and who uses it.
func designedTable() []map[string]any {
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	users := map[string][]string{}
	for _, a := range dvAssign {
		users[a.VoiceID] = append(users[a.VoiceID], a.Name)
	}
	var out []map[string]any
	for _, v := range dvVoices {
		u := users[v.VoiceID]
		sort.Strings(u)
		out = append(out, map[string]any{"provider": v.Provider, "voice_id": v.VoiceID, "for": v.For, "prompt": v.Prompt, "male": v.Male,
			"age": v.Age, "accent": v.Accent, "made": v.Made, "used_by": u, "kind": firstNonEmpty(v.Kind, "designed"), "style": v.Style,
			"samples": samplesOrPreview(v), "preview": v.Preview != "" && v.Preview != "-", "preview_url": v.PreviewURL})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["made"].(time.Time).After(out[j]["made"].(time.Time)) })
	return out
}

// forgetDesigned: the next line designs or matches again (a voice that didn't fit).
func forgetDesigned(provider, key string) {
	withNPC(key, func(x *NPC) { x.FirstVoice = "" }) // (2.0.76) a new voice asked for: the kept one goes too
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	delete(dvAssign, provider+"|"+key)
	delete(dvErrAt, provider+"|"+key)
	saveDesignedLocked()
}

// asciiOnly: printable ASCII, with the usual typographic characters turned into their plain forms.
func asciiOnly(s string) string {
	r := strings.NewReplacer("\u2014", "-", "\u2013", "-", "\u2018", "'", "\u2019", "'", "\u201c", "\"", "\u201d", "\"", "\u2026", "...", "\u00e9", "e", "\u00e1", "a", "\u00ed", "i", "\u00f3", "o", "\u00fa", "u", "\u00f1", "n")
	s = r.Replace(s)
	b := make([]byte, 0, len(s))
	for _, c := range s {
		switch {
		case c == '\n':
			b = append(b, '\n')
		case c >= 0x20 && c < 0x7F:
			b = append(b, byte(c))
		case c == '\t' || c == '\r':
			b = append(b, ' ')
		}
	}
	return string(b)
}

var (
	dvFull        = map[string]bool{}      // 1.31: the account's voice limit is reached
	dvPauseUntil  = map[string]time.Time{} // 1.31: rate limited until
	dvLastDesign  = map[string]time.Time{}
	dvLastErrNote = map[string]time.Time{}
	retryInRe     = regexp.MustCompile(`try again in (\d+) second`)
)

// dvFullFor (2.0.31): the account's voice limit was hit while designing (cloning stops too).
func dvFullFor(provider string) bool {
	dvMu.Lock()
	defer dvMu.Unlock()
	return dvFull[provider]
}

// importedVoiceID: the voice is one you imported (dvMu held).
func importedVoiceID(provider, id string) bool {
	for _, v := range dvVoices {
		if v.Provider == provider && v.VoiceID == id {
			return v.Kind == "imported"
		}
	}
	return false
}

// spreadImported (2.0.52): of the imported voices that fit about as well as the best one (within 0.06, and above
// the threshold), one picked by the person's key - so a street of 30-year-old women don't all get the same voice,
// and the same person always gets the same one. dvMu held.
func spreadImported(provider, key string, male bool, age int, accent string, words []string, best, thr float64) (int, float64) {
	var idx []int
	var scs []float64
	for i, v := range dvVoices {
		if v.Provider != provider || v.Kind != "imported" {
			continue
		}
		if sc := voiceScore(v, male, age, accent, words); sc >= thr && sc >= best-0.06 {
			idx, scs = append(idx, i), append(scs, sc)
		}
	}
	if len(idx) == 0 {
		return -1, 0
	}
	k := int(seeded(key, "imported-voice") % uint32(len(idx)))
	return idx[k], scs[k]
}
