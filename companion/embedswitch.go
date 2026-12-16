package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Memory embedding model (1.6): which model matches memories to the moment. Switching downloads the model
// (Ollama pulls it), checks it works, then re-embeds every memory in the background with progress on the
// Memory page. If the model can't be downloaded or doesn't answer, the setting goes back to the previous one
// and the page says why. Multilingual models let NPCs recall memories written in Russian, Japanese and other
// languages by meaning, not only by shared words.

type embedPreset struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Note     string `json:"note"`
}

var embedPresets = []embedPreset{
	{"local", "ViceNet offline (hashing)", "local", "", "No download, no key; matches shared words only, English-centred."},
	{"granite", "Granite Embedding 278M Multilingual (Ollama)", "ollama", "granite-embedding:278m", "Multilingual; about 560 MB; needs Ollama running."},
	{"bge-m3", "BGE-M3 multilingual (Ollama)", "ollama", "bge-m3", "Strong multilingual recall; about 1.2 GB; needs Ollama."},
	{"nomic", "nomic-embed-text (Ollama)", "ollama", "nomic-embed-text", "Fast English recall; about 270 MB; needs Ollama."},
	{"openai-small", "OpenAI text-embedding-3-small", "openai", "text-embedding-3-small", "Multilingual, cloud; needs an OpenAI key; tiny cost."},
}

var (
	emJobMu sync.Mutex
	emJob   = map[string]any{"state": "idle"}
)

func setEmJob(kv ...any) {
	emJobMu.Lock()
	defer emJobMu.Unlock()
	for i := 0; i+1 < len(kv); i += 2 {
		emJob[kv[i].(string)] = kv[i+1]
	}
}

func embedJob() map[string]any {
	emJobMu.Lock()
	defer emJobMu.Unlock()
	out := map[string]any{}
	for k, v := range emJob {
		out[k] = v
	}
	return out
}

// ollamaPull downloads a model through Ollama's own API.
func ollamaPull(base, model string) error {
	root := strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1")
	body, _ := json.Marshal(map[string]any{"model": model, "stream": false})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", root+"/api/pull", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("Ollama isn't reachable at %s (%v)", root, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Ollama couldn't download %s: %s", model, truncate(string(raw), 200))
	}
	return nil
}

// switchEmbedding: download, test, switch, re-embed. Runs in the background.
func switchEmbedding(provider, model string) {
	prevP, prevM := C().EmbeddingProvider, C().EmbeddingModel
	fail := func(why string) {
		setEmJob("state", "failed", "error", why, "provider", provider, "model", model)
		updateConfig(func(c *Config) { c.EmbeddingProvider, c.EmbeddingModel = prevP, prevM })
		publish("system", "", "Memory embedding model not changed: "+why, nil)
	}
	setEmJob("state", "downloading", "provider", provider, "model", model, "error", "", "done", 0, "total", 0)
	if provider != "local" {
		p, ok := providerByID(provider)
		if !ok {
			fail("unknown provider " + provider)
			return
		}
		if provider == "ollama" {
			if err := ollamaPull(p.BaseURL, model); err != nil {
				fail(err.Error())
				return
			}
		}
		setEmJob("state", "testing")
		if _, err := remoteEmbed(provider, model, "Vice City test sentence"); err != nil {
			fail("the model didn't answer: " + err.Error())
			return
		}
	}
	updateConfig(func(c *Config) { c.EmbeddingProvider, c.EmbeddingModel = provider, model })
	// re-embed every memory
	memMu.Lock()
	var all []*Memory
	for _, l := range memories {
		all = append(all, l...)
	}
	memMu.Unlock()
	setEmJob("state", "re-embedding", "done", 0, "total", len(all))
	for i, m := range all {
		v, name := embedText(m.Content)
		memMu.Lock()
		m.Embedding, m.EmbedModel = v, name
		memDirty = true
		memMu.Unlock()
		if i%10 == 0 {
			setEmJob("done", i+1)
		}
	}
	setEmJob("state", "done", "done", len(all))
	saveMemories()
	publish("system", "", fmt.Sprintf("Memory embedding model is now %s; %d memories re-embedded", firstNonEmpty(model, "ViceNet offline"), len(all)), nil)
}

func registerEmbedding(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/embedding", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		ok(w, map[string]any{"presets": embedPresets, "provider": c.EmbeddingProvider, "model": c.EmbeddingModel, "job": embedJob()})
	})
	mux.HandleFunc("POST /api/fw/embedding", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Provider, Model string }
		if readBody(r, &in) != nil || in.Provider == "" {
			fail(w, 400, "provider is required")
			return
		}
		if j := embedJob(); j["state"] == "downloading" || j["state"] == "testing" || j["state"] == "re-embedding" {
			fail(w, 409, "a switch is already running")
			return
		}
		go switchEmbedding(in.Provider, in.Model)
		ok(w, embedJob())
	})
}
