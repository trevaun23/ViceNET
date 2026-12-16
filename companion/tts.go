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
	"net/url"
	"strings"
	"time"
)

var openAIVoicesMale = []string{"ash", "onyx", "echo", "ballad", "verse", "fable"}
var openAIVoicesFemale = []string{"coral", "nova", "shimmer", "sage", "alloy"}

func defaultVoicePool(male bool) []string {
	switch C().TTSEngine {
	case "openai":
		if C().TTSProvider == "kokoro" {
			if male {
				return []string{"am_adam", "am_michael", "am_eric", "am_liam", "am_onyx", "am_puck", "bm_george", "bm_lewis"}
			}
			return []string{"af_bella", "af_nicole", "af_sarah", "af_sky", "af_nova", "af_river", "bf_emma", "bf_isabella"}
		}
		if male {
			return openAIVoicesMale
		}
		return openAIVoicesFemale
	case "elevenlabs":
		if male {
			return elevenMale
		}
		return elevenFemale
	case "inworld":
		if male {
			return inworldMale
		}
		return inworldFemale
	case "gemini":
		return geminiPool(male)
	case "piper":
		return piperVoicePool(male)
	case "pockettts":
		return pocketPool(male)
	default:
		return sapiVoicePool(male)
	}
}

// synthesize turns text into audio with the chosen engine.
func synthesize(text, voice string) (*PCM, error) { return synthesizeTone(text, voice, "") }

// synthesizeTone: synthesize with a tone of voice (see tone.go). If the engine rejects the tone settings the
// line is made again without them.
func synthesizeTone(text, voice, tone string) (*PCM, error) {
	pcm, err := synthesizeT(text, voice, tone, true)
	if err != nil && C().ToneVoices && strings.Contains(err.Error(), "HTTP 4") {
		pcm, err = synthesizeT(text, voice, tone, false)
	}
	return pcm, err
}

func synthesizeT(text, voice, tone string, useTone bool) (*PCM, error) {
	if err := aiGate(""); err != nil {
		return nil, err
	}
	c := C()
	var t *toneDef
	if useTone && c.ToneVoices {
		td := toneOf(tone)
		t = &td
	}
	rec := &AICall{Time: time.Now(), Kind: "tts", Role: "tts", Input: text, Model: voice}
	if t != nil {
		rec.Input = "(" + t.Name + ") " + text
	}
	t0 := time.Now()
	var pcm *PCM
	var err error
	switch c.TTSEngine {
	case "windows":
		rec.Provider = "windows"
		if t != nil {
			voice = sapiToneSpec(voice, *t)
		}
		pcm, err = sapiSpeak(text, voice)
	case "openai":
		rec.Provider = c.TTSProvider
		rec.Model = c.TTSModel + " / " + voice
		pcm, err = openAISpeech(c, text, voice, t)
	case "elevenlabs":
		rec.Provider = "elevenlabs"
		rec.Model = c.ElevenLabsModel + " / " + voice
		pcm, err = elevenLabsSpeech(c, text, voice, t)
	case "inworld":
		rec.Provider = "inworld"
		rec.Model = c.InworldModel + " / " + voice
		pcm, err = inworldSpeech(c, text, voice, t)
	case "gemini":
		rec.Provider = "gemini_tts"
		rec.Model = geminiModel(c) + " / " + voice
		pcm, err = geminiSpeech(c, text, voice, t)
	case "qwen3tts":
		// (2.0.71) a clone of their reference on the local Qwen3-TTS; no reference yet: a Windows voice for now
		if sk, ok := strings.CutPrefix(voice, "qref:"); ok {
			rec.Provider, rec.Model = "qwen3tts", qwenModelID()+" / "+sk
			pcm, err = qwenSpeech(text, sk)
		} else {
			rec.Provider, rec.Model = "windows", voice+" (no reference recording yet)"
			pcm, err = sapiSpeak(text, voice)
		}
	case "pockettts":
		// (2.1.14) local, on the CPU: a clone of their recording, or one of Pocket TTS's own voices
		rec.Provider, rec.Model = "pockettts", voice
		pcm, err = pocketSpeech(text, voice)
		if err != nil && errors.Is(err, errPocketNotUp) {
			// still setting up or loading: a Windows voice for now, so nobody goes silent
			rec.Provider, rec.Model = "windows", "(Pocket-TTS isn't ready yet)"
			pcm, err = sapiSpeak(text, sapiVoicePool(pocketMale(voice))[0])
		}
	case "piper":
		rec.Provider = "piper"
		rec.Model = voice
		if t != nil && t.Rate > 0 && t.Rate != 1 {
			voice += fmt.Sprintf("|ls=%.2f", 1/t.Rate)
		}
		pcm, err = piperSpeech(text, voice)
	default:
		return nil, nil
	}
	rec.LatencyMS = time.Since(t0).Milliseconds()
	if err != nil {
		rec.Error = err.Error()
	} else if pcm != nil {
		rec.Response = fmt.Sprintf("%.1f s of audio", pcm.Duration().Seconds())
		rec.Status = 200
	}
	recordCall(rec)
	return pcm, err
}

func openAISpeech(c Config, text, voice string, t *toneDef) (*PCM, error) {
	p, ok := providerByID(c.TTSProvider)
	if !ok {
		return nil, errors.New("unknown TTS provider " + c.TTSProvider)
	}
	if p.NeedKey && p.APIKey == "" {
		return nil, errors.New("no API key for " + p.Name)
	}
	if voice == "" {
		voice = "alloy"
	}
	in := map[string]any{"model": c.TTSModel, "input": text, "voice": voice, "response_format": "wav"}
	if t != nil && strings.Contains(strings.ToLower(c.TTSModel), "gpt-4o") {
		in["instructions"] = "A street-level Vice City local in GTA VI, talking, not performing. Delivery: " + t.Direction + ". Never bright, chirpy or customer-service cheerful unless that is the delivery."
	}
	body, _ := json.Marshal(in)
	req, _ := http.NewRequest("POST", strings.TrimRight(p.BaseURL, "/")+"/audio/speech", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return parseWAV(raw)
}

func elevenLabsSpeech(c Config, text, voice string, t *toneDef) (*PCM, error) {
	key := ttsKey("elevenlabs")
	if key == "" {
		return nil, errors.New("no ElevenLabs API key (API Keys page)")
	}
	if voice == "" {
		voice = elevenMale[0]
	}
	model := c.ElevenLabsModel
	if model == "" {
		model = "eleven_flash_v2_5"
	}
	in := map[string]any{"text": text, "model_id": model}
	if t != nil {
		if strings.Contains(model, "v3") {
			// v3: audio tags in the text; stability is one of 0 (creative), 0.5 (natural), 1 (robust)
			in["text"] = "[" + strings.SplitN(t.Direction, ",", 2)[0] + "] " + text
			st := 0.5
			if t.Stability < 0.35 {
				st = 0
			}
			in["voice_settings"] = map[string]any{"stability": st, "similarity_boost": 0.8}
		} else {
			sp := t.Rate
			if sp < 0.7 {
				sp = 0.7
			}
			if sp > 1.2 {
				sp = 1.2
			}
			in["voice_settings"] = map[string]any{"stability": t.Stability, "similarity_boost": 0.8, "style": t.Style, "use_speaker_boost": true, "speed": sp}
		}
	}
	body, _ := json.Marshal(in)
	if C().Visemes {
		if pcm, err := elevenLabsTimed(key, voice, body); err == nil {
			return pcm, nil
		} else if strings.Contains(err.Error(), "HTTP 4") {
			return nil, err
		}
	}
	u := elevenBase() + "/text-to-speech/" + url.PathEscape(voice) + "?output_format=pcm_22050"
	req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("xi-api-key", key)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	pcm := &PCM{Rate: 22050, Data: make([]int16, len(raw)/2)}
	_ = binary.Read(bytes.NewReader(raw[:len(pcm.Data)*2]), binary.LittleEndian, pcm.Data)
	return pcm, nil
}

// parseWAV reads 16-bit PCM WAV (mono or stereo -> mono). Streaming WAVs with a 0/-1 data size are fine.
func parseWAV(b []byte) (*PCM, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	var ch, bits, rate int
	i := 12
	for i+8 <= len(b) {
		id := string(b[i : i+4])
		size := int(binary.LittleEndian.Uint32(b[i+4 : i+8]))
		body := i + 8
		switch id {
		case "fmt ":
			if body+16 > len(b) {
				return nil, errors.New("bad WAV header")
			}
			format := binary.LittleEndian.Uint16(b[body:])
			ch = int(binary.LittleEndian.Uint16(b[body+2:]))
			rate = int(binary.LittleEndian.Uint32(b[body+4:]))
			bits = int(binary.LittleEndian.Uint16(b[body+14:]))
			if format != 1 && format != 0xFFFE {
				return nil, fmt.Errorf("WAV format %d isn't PCM", format)
			}
		case "data":
			end := body + size
			if size <= 0 || end > len(b) || size == 0xFFFFFFFF {
				end = len(b)
			}
			if bits != 16 || ch < 1 || rate == 0 {
				return nil, fmt.Errorf("WAV must be 16-bit PCM (got %d-bit, %d ch)", bits, ch)
			}
			frames := (end - body) / (2 * ch)
			pcm := &PCM{Rate: rate, Data: make([]int16, frames)}
			for f := 0; f < frames; f++ {
				sum := 0
				for c := 0; c < ch; c++ {
					o := body + (f*ch+c)*2
					sum += int(int16(binary.LittleEndian.Uint16(b[o:])))
				}
				pcm.Data[f] = int16(sum / ch)
			}
			return pcm, nil
		}
		if size < 0 || size > len(b) {
			break
		}
		i = body + size + size%2
	}
	return nil, errors.New("WAV has no audio data")
}

// elevenLabsTimed: ElevenLabs' with-timestamps endpoint: the audio plus when each character is spoken,
// turned into word timings for the mouth.
func elevenLabsTimed(key, voice string, body []byte) (*PCM, error) {
	u := elevenBase() + "/text-to-speech/" + url.PathEscape(voice) + "/with-timestamps?output_format=pcm_22050"
	req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("xi-api-key", key)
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
		Audio     string `json:"audio_base64"`
		Alignment struct {
			Chars []string  `json:"characters"`
			Start []float64 `json:"character_start_times_seconds"`
			End   []float64 `json:"character_end_times_seconds"`
		} `json:"alignment"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Audio == "" {
		return nil, errors.New("ElevenLabs returned no timed audio")
	}
	b, err := base64.StdEncoding.DecodeString(out.Audio)
	if err != nil {
		return nil, err
	}
	pcm := &PCM{Rate: 22050, Data: make([]int16, len(b)/2)}
	_ = binary.Read(bytes.NewReader(b[:len(pcm.Data)*2]), binary.LittleEndian, pcm.Data)
	a := out.Alignment
	cur := WordTime{Start: -1}
	for i, ch := range a.Chars {
		if i >= len(a.Start) || i >= len(a.End) {
			break
		}
		if strings.TrimSpace(ch) == "" {
			if cur.Start >= 0 {
				pcm.Words = append(pcm.Words, cur)
			}
			cur = WordTime{Start: -1}
			continue
		}
		if cur.Start < 0 {
			cur.Start = a.Start[i]
		}
		cur.Text += ch
		cur.End = a.End[i]
	}
	if cur.Start >= 0 {
		pcm.Words = append(pcm.Words, cur)
	}
	return pcm, nil
}
