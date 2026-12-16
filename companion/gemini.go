package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Gemini TTS (2.0.49): Google's Gemini text-to-speech through the Gemini API (generativelanguage.googleapis.com,
// key from aistudio.google.com). A prebuilt voice per game voice (16 male, 14 female), the line's tone as the
// spoken style (speech_metadata.style), WAV or raw 24 kHz PCM back. Voices made with Voice design in AI Studio
// (voice_...) can be given to a game voice like any voice name. Not offered: Gemini's voice replication - it needs
// a consent recording from the person whose voice it is, which a game voice can't give.

// geminiVoices: the prebuilt voices, with Google's one-word description, and the gender Google lists them as.
var geminiVoices = []struct {
	Name, Desc string
	Male       bool
}{
	{"Puck", "Upbeat", true}, {"Charon", "Informative", true}, {"Fenrir", "Excitable", true}, {"Orus", "Firm", true},
	{"Enceladus", "Breathy", true}, {"Iapetus", "Clear", true}, {"Umbriel", "Easy-going", true}, {"Algieba", "Smooth", true},
	{"Algenib", "Gravelly", true}, {"Rasalgethi", "Informative", true}, {"Alnilam", "Firm", true}, {"Schedar", "Even", true},
	{"Achird", "Friendly", true}, {"Zubenelgenubi", "Casual", true}, {"Sadachbia", "Lively", true}, {"Sadaltager", "Knowledgeable", true},
	{"Zephyr", "Bright", false}, {"Kore", "Firm", false}, {"Leda", "Youthful", false}, {"Aoede", "Breezy", false},
	{"Callirrhoe", "Easy-going", false}, {"Autonoe", "Bright", false}, {"Despina", "Smooth", false}, {"Erinome", "Clear", false},
	{"Laomedeia", "Upbeat", false}, {"Achernar", "Soft", false}, {"Gacrux", "Mature", false}, {"Pulcherrima", "Forward", false},
	{"Sulafat", "Warm", false}, {"Vindemiatrix", "Gentle", false},
}

var geminiModels = []string{"gemini-3.8-flash-tts", "gemini-3.8-flash-lite-tts", "gemini-3.1-flash-tts-preview", "gemini-2.5-pro-preview-tts"}

func geminiDefaultPool(male bool) []string {
	var out []string
	for _, v := range geminiVoices {
		if v.Male == male {
			out = append(out, v.Name)
		}
	}
	return out
}

// geminiPool: the voices to pick from (the Gemini tab's choice, else all of that gender).
func geminiPool(male bool) []string {
	c := C()
	pool := c.GeminiFemaleVoices
	if male {
		pool = c.GeminiMaleVoices
	}
	var ok []string
	for _, v := range pool {
		if geminiVoiceOK(v) {
			ok = append(ok, v)
		}
	}
	if len(ok) == 0 {
		return geminiDefaultPool(male)
	}
	return ok
}

// geminiVoiceOK: a prebuilt Gemini voice name, or a voice made in AI Studio (voice_...).
func geminiVoiceOK(v string) bool {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "voice_") {
		return true
	}
	for _, g := range geminiVoices {
		if strings.EqualFold(g.Name, v) {
			return true
		}
	}
	return false
}

func geminiKey() string { return ttsKey("gemini_tts") }

func geminiModel(c Config) string {
	if m := strings.TrimSpace(c.GeminiTTSModel); m != "" {
		return m
	}
	return geminiModels[0]
}

// geminiStyle: the spoken style for a line - the base style from the Gemini tab, plus the line's tone.
func geminiStyle(c Config, t *toneDef) string {
	parts := []string{}
	if s := strings.TrimSpace(c.GeminiTTSStyle); s != "" {
		parts = append(parts, s)
	}
	if t != nil && t.Direction != "" {
		parts = append(parts, t.Direction)
	}
	return strings.Join(parts, "; ")
}

func geminiSpeech(c Config, text, voice string, t *toneDef) (*PCM, error) {
	return geminiSpeechStyle(c, text, voice, geminiStyle(c, t))
}

func geminiSpeechStyle(c Config, text, voice, style string) (*PCM, error) {
	key := geminiKey()
	if key == "" {
		return nil, errors.New("no Gemini API key (Voices & Cloning > Gemini, or API Keys)")
	}
	if !geminiVoiceOK(voice) {
		voice = geminiDefaultPool(true)[0]
	}
	model := geminiModel(c)
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("nothing to say")
	}
	// Gemini 3.8: voiceConfig.voice and the style as speech_metadata. Older models only take
	// prebuiltVoiceConfig.voiceName and no speech_metadata: on a 400 the request is made the old way.
	b, err := geminiGenerate(key, model, text, voice, style, true)
	if err != nil && strings.Contains(err.Error(), "HTTP 400") {
		legacyText := text
		if style != "" {
			legacyText = "Say it like this (" + style + "): " + text
		}
		b, err = geminiGenerate(key, model, legacyText, voice, "", false)
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func geminiGenerate(key, model, text, voice, style string, modern bool) (*PCM, error) {
	part := map[string]any{"text": text}
	vc := map[string]any{"voice": voice}
	if modern {
		if style != "" {
			part["speech_metadata"] = map[string]any{"style": style}
		}
	} else {
		vc = map[string]any{"prebuiltVoiceConfig": map[string]any{"voiceName": voice}}
	}
	sc := map[string]any{"voiceConfig": vc}
	if lang := strings.TrimSpace(C().GeminiTTSLang); lang != "" {
		sc["languageCode"] = lang
	}
	body, _ := json.Marshal(map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": []any{part}}},
		"generationConfig": map[string]any{"responseModalities": []string{"AUDIO"}, "speechConfig": sc},
	})
	base := "https://generativelanguage.googleapis.com/v1beta"
	if p, ok := providerByID("gemini_tts"); ok && strings.TrimSpace(p.BaseURL) != "" {
		base = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	}
	req, _ := http.NewRequest("POST", base+"/models/"+model+":generateContent", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", key)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("Gemini returned something that isn't JSON")
	}
	for _, cnd := range out.Candidates {
		for _, p := range cnd.Content.Parts {
			if p.InlineData.Data == "" {
				continue
			}
			a, err := base64.StdEncoding.DecodeString(p.InlineData.Data)
			if err != nil {
				return nil, err
			}
			return geminiAudio(a, p.InlineData.MimeType)
		}
		if cnd.FinishReason != "" && cnd.FinishReason != "STOP" {
			return nil, errors.New("Gemini made no audio (" + cnd.FinishReason + ")")
		}
	}
	return nil, errors.New("Gemini returned no audio")
}

// geminiAudio: WAV (the default for one-shot requests) or raw 16-bit PCM (rate from the mime type, 24 kHz else).
func geminiAudio(a []byte, mime string) (*PCM, error) {
	if len(a) > 12 && string(a[:4]) == "RIFF" {
		return parseWAV(a)
	}
	rate := 24000
	if i := strings.Index(mime, "rate="); i >= 0 {
		var r int
		if _, err := fmt.Sscanf(mime[i+5:], "%d", &r); err == nil && r > 0 {
			rate = r
		}
	}
	pcm := &PCM{Rate: rate, Data: make([]int16, len(a)/2)}
	_ = binary.Read(bytes.NewReader(a[:len(pcm.Data)*2]), binary.LittleEndian, pcm.Data)
	return pcm, nil
}

// registerGeminiRoutes: the Voices & Cloning page's Gemini tab.
func registerGeminiRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/voices/gemini", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		type gv struct {
			Name string `json:"name"`
			Desc string `json:"desc"`
			Male bool   `json:"male"`
		}
		var vs []gv
		for _, v := range geminiVoices {
			vs = append(vs, gv{v.Name, v.Desc, v.Male})
		}
		ok(w, map[string]any{"has_key": geminiKey() != "", "model": geminiModel(c), "models": geminiModels,
			"lang": c.GeminiTTSLang, "style": c.GeminiTTSStyle, "male": geminiPool(true), "female": geminiPool(false),
			"voices": vs, "active": c.TTSEngine == "gemini"})
	})
	mux.HandleFunc("POST /api/voices/gemini", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key, Model, Lang string
			Style            *string
			Male, Female     []string
			Use              bool
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		key := cleanKey(in.Key)
		clean := func(l []string) []string {
			var out []string
			for _, v := range l {
				if v = strings.TrimSpace(v); geminiVoiceOK(v) {
					out = append(out, v)
				}
			}
			return out
		}
		updateConfig(func(c *Config) {
			if key != "" && !isMasked(in.Key) {
				for i := range c.Providers {
					if c.Providers[i].ID == "gemini_tts" {
						c.Providers[i].APIKey = key
					}
				}
			}
			if m := strings.TrimSpace(in.Model); m != "" {
				c.GeminiTTSModel = m
			}
			c.GeminiTTSLang = strings.TrimSpace(in.Lang)
			if in.Style != nil {
				c.GeminiTTSStyle = strings.TrimSpace(*in.Style)
			}
			if in.Male != nil {
				c.GeminiMaleVoices = clean(in.Male)
			}
			if in.Female != nil {
				c.GeminiFemaleVoices = clean(in.Female)
			}
			if in.Use {
				c.TTSEngine, c.TTSProvider = "gemini", "gemini_tts"
			}
		})
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/voices/gemini/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Voice, Text string }
		_ = readJSON(r, &in)
		if strings.TrimSpace(in.Text) == "" {
			in.Text = "Yo. You lost or somethin'? This ain't the tourist part of town."
		}
		var pcm *PCM
		err := manually(func() error {
			var e error
			pcm, e = geminiSpeech(C(), in.Text, in.Voice, nil)
			return e
		})
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		go playTest(pcm, C().Volume)
		ok(w, map[string]any{"seconds": pcm.Duration().Seconds()})
	})
}
