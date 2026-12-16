package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Gemini TTS request shape (voiceConfig.voice + speech_metadata.style), the fallback to the older
// prebuiltVoiceConfig shape on HTTP 400, and raw PCM decoding.
func TestGeminiSpeech(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		if r.Header.Get("x-goog-api-key") != "k123" || !strings.HasSuffix(r.URL.Path, "/models/gemini-3.8-flash-tts:generateContent") {
			w.WriteHeader(401)
			return
		}
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		vc := body["generationConfig"].(map[string]any)["speechConfig"].(map[string]any)["voiceConfig"].(map[string]any)
		if calls == 1 {
			if vc["voice"] != "Kore" || !strings.Contains(string(b), `"speech_metadata":{"style":"calm; angrily"}`) {
				t.Errorf("modern body wrong: %s", b)
			}
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"unknown field"}`))
			return
		}
		if vc["prebuiltVoiceConfig"].(map[string]any)["voiceName"] != "Kore" {
			t.Errorf("legacy body wrong: %s", b)
		}
		pcm := []byte{1, 0, 2, 0, 0xff, 0xff}
		json.NewEncoder(w).Encode(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{
			map[string]any{"inlineData": map[string]any{"mimeType": "audio/L16;codec=pcm;rate=24000", "data": base64.StdEncoding.EncodeToString(pcm)}}}}}}})
	}))
	defer srv.Close()
	var oldBase, oldKey string
	updateConfig(func(c *Config) {
		for i := range c.Providers {
			if c.Providers[i].ID == "gemini_tts" {
				oldBase, oldKey = c.Providers[i].BaseURL, c.Providers[i].APIKey
				c.Providers[i].BaseURL, c.Providers[i].APIKey = srv.URL, "k123"
			}
		}
		c.GeminiTTSModel, c.GeminiTTSStyle = "gemini-3.8-flash-tts", "calm"
	})
	defer updateConfig(func(c *Config) {
		for i := range c.Providers {
			if c.Providers[i].ID == "gemini_tts" {
				c.Providers[i].BaseURL, c.Providers[i].APIKey = oldBase, oldKey
			}
		}
	})
	pcm, err := geminiSpeech(C(), "hello", "Kore", &toneDef{Direction: "angrily"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || pcm.Rate != 24000 || len(pcm.Data) != 3 || pcm.Data[0] != 1 || pcm.Data[2] != -1 {
		t.Fatalf("calls=%d pcm=%+v", calls, pcm)
	}
	if len(geminiDefaultPool(true)) != 16 || len(geminiDefaultPool(false)) != 14 {
		t.Fatal("voice lists")
	}
}
