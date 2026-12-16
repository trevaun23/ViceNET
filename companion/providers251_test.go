package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 2.0.51: NVIDIA NIM (OpenAI-compatible), OpenAI reasoning models (max_completion_tokens, reasoning_effort, no
// temperature) and DeepSeek (thinking off) send what their APIs take.
func TestProviderRequests251(t *testing.T) {
	var got map[string]any
	var path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = map[string]any{}
		_ = json.Unmarshal(b, &got)
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		w.Write([]byte(`{"choices":[{"message":{"content":"ViceNet OK"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`))
	}))
	defer srv.Close()
	set := func(id string) (restore func()) {
		var ob, ok string
		updateConfig(func(c *Config) {
			for i := range c.Providers {
				if c.Providers[i].ID == id {
					ob, ok = c.Providers[i].BaseURL, c.Providers[i].APIKey
					c.Providers[i].BaseURL, c.Providers[i].APIKey = srv.URL+"/v1", "key-"+id
				}
			}
		})
		return func() {
			updateConfig(func(c *Config) {
				for i := range c.Providers {
					if c.Providers[i].ID == id {
						c.Providers[i].BaseURL, c.Providers[i].APIKey = ob, ok
					}
				}
			})
		}
	}
	if _, ok := providerByID("nvidia"); !ok {
		t.Fatal("no nvidia provider")
	}
	msgs := []Msg{{Role: "user", Content: "hi"}}

	r := set("nvidia")
	out, err := chatWith("test", "nvidia", ModelParam{Name: "meta/llama-3.3-70b-instruct", Temperature: 0.8}, 100, 10, msgs, "test")
	r()
	if err != nil || out != "ViceNet OK" || path != "/v1/chat/completions" || auth != "Bearer key-nvidia" ||
		got["model"] != "meta/llama-3.3-70b-instruct" || got["max_tokens"] != float64(100) || got["temperature"] != 0.8 {
		t.Fatalf("nvidia: %v %q %s %s %v", err, out, path, auth, got)
	}

	r = set("openai")
	_, err = chatWith("test", "openai", ModelParam{Name: "gpt-6-luna", Temperature: 0.8}, 100, 10, msgs, "test")
	if err != nil || got["temperature"] != nil || got["max_tokens"] != nil || got["max_completion_tokens"] != float64(1124) || got["reasoning_effort"] != "none" {
		t.Fatalf("openai gpt-6: %v %v", err, got)
	}
	_, err = chatWith("test", "openai", ModelParam{Name: "gpt-4o-mini", Temperature: 0.8}, 100, 10, msgs, "test")
	r()
	if err != nil || got["temperature"] != 0.8 || got["max_completion_tokens"] != float64(100) || got["reasoning_effort"] != nil {
		t.Fatalf("openai 4o-mini: %v %v", err, got)
	}

	r = set("deepseek")
	_, err = chatWith("test", "deepseek", ModelParam{Name: "deepseek-flash", Temperature: 0.8}, 100, 10, msgs, "test")
	r()
	if th, _ := got["thinking"].(map[string]any); err != nil || th["type"] != "disabled" || got["max_tokens"] != float64(100) {
		t.Fatalf("deepseek: %v %v", err, got)
	}

	// every tier names a model; applying the NVIDIA high tier changes nothing when no role uses NVIDIA
	for _, pt := range modelTierList {
		if len(pt.Tiers) != 3 {
			t.Fatalf("%s/%s: %d tiers", pt.Provider, pt.Kind, len(pt.Tiers))
		}
		if _, ok := providerByID(pt.Provider); !ok {
			t.Fatalf("tier for unknown provider %s", pt.Provider)
		}
	}
	if eff := func() string { _, e := openAIReasoning("gpt-5-mini"); return e }(); eff != "minimal" {
		t.Fatal("gpt-5-mini effort", eff)
	}
}
