package main

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// The dashboard's Todo list: what still needs doing before ViceNet works fully, each with a quick fix.
// kind tells the page which quick button to draw: key (paste a key inline), whisper (one-click install /
// start), link (go to a page), info (nothing to press).

type TodoItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Why      string `json:"why"`
	Done     bool   `json:"done"`
	Optional bool   `json:"optional"`
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"` // for kind=key
	KeyHint  string `json:"key_hint,omitempty"`
	Link     string `json:"link,omitempty"`
	Button   string `json:"button,omitempty"`
}

func todoList() []TodoItem {
	c := C()
	var out []TodoItem
	roleKey := func(id, role, title, why string, optional bool) {
		r := c.Roles[role]
		p, _ := providerByID(r.Provider)
		if p.KeyFrom != "" {
			if q, ok := providerByID(p.KeyFrom); ok {
				p = q
			}
		}
		it := TodoItem{ID: id, Title: title, Why: why, Done: roleUsable(role), Optional: optional, Kind: "key",
			Provider: p.ID, KeyHint: p.Notes}
		if !p.NeedKey {
			it.Kind, it.Link, it.Button = "link", "#providers", "Open LLM Roles"
		}
		if it.Done {
			it.Title += " (" + p.Name + ")"
		} else {
			it.Title += ": add your " + p.Name + " key"
		}
		out = append(out, it)
	}
	if len(maskedKeysLost) > 0 {
		var still []string
		for _, name := range maskedKeysLost {
			for _, p := range c.Providers {
				if p.Name == name && p.APIKey == "" {
					still = append(still, name)
				}
			}
		}
		if len(still) > 0 {
			out = append(out, TodoItem{ID: "lostkeys", Title: "Paste these API keys once more: " + strings.Join(still, ", "), Kind: "link", Link: "#keys", Button: "API Keys",
				Why: "ViceNet 1.4.2 and older could save your keys in their hidden form (\"••••abcd\"), which is why they seemed forgotten and the AI answered HTTP 401. That's fixed: once pasted again they stay saved."})
		}
	}
	roleKey("llm", "default", "Dialogue LLM", "Without it, NPCs can't talk at all. Every other text role uses the same OpenRouter key by default.", false)
	roleKey("decisions", "decisions", "Decisions LLM", "Works out who you're talking to and who answers. Without it ViceNet guesses from distance and facing.", true)
	roleKey("vision", "vision", "Vision LLM (Omnisight)", "Lets NPCs know what the place looks like from a screenshot.", true)

	// speech-to-text
	switch c.STTProvider {
	case "whisper_local":
		ws := whisperStatus()
		running, _ := ws["running"].(bool)
		state, _ := ws["state"].(string)
		it := TodoItem{ID: "whisper", Title: "Local Whisper for push-to-talk", Done: running, Kind: "whisper",
			Why: "Turns your voice (hold N in game) into text. Free and offline; about 150 MB to download.", Link: "#whisper"}
		switch {
		case running:
			it.Title += " (running)"
		case !whisperInstalled():
			it.Title += ": not installed"
			if strings.Contains(state, "fail") {
				it.Title += " (the last install failed: see the Whisper page)"
			}
			it.Button = "Install Whisper"
		default:
			it.Title += ": " + state
			it.Button = "Start Whisper"
		}
		out = append(out, it)
	default:
		p, _ := providerByID(c.STTProvider)
		out = append(out, TodoItem{ID: "stt", Title: "Speech-to-text (" + p.Name + ")", Why: "Turns your voice (hold N in game) into text.",
			Done: !p.NeedKey || providerKey(p) != "", Kind: "key", Provider: p.ID, KeyHint: p.Notes})
	}

	// text-to-speech
	tts := TodoItem{ID: "tts", Kind: "key", Why: "The voices NPCs speak with."}
	switch c.TTSEngine {
	case "elevenlabs", "inworld", "gemini":
		pid := c.TTSEngine
		if pid == "gemini" {
			pid = "gemini_tts"
		}
		p, _ := providerByID(pid)
		tts.Provider, tts.KeyHint = p.ID, p.Notes
		tts.Done = providerKey(p) != "" || (c.TTSEngine == "elevenlabs" && c.ElevenLabsKey != "")
		tts.Title = "Voices: " + p.Name
		if !tts.Done {
			tts.Title += ": add your key"
		}
	case "openai":
		p, _ := providerByID(c.TTSProvider)
		tts.Provider, tts.KeyHint = p.ID, p.Notes
		tts.Done = !p.NeedKey || providerKey(p) != ""
		tts.Title = "Voices: " + p.Name
		if !tts.Done {
			tts.Title += ": add your key"
		}
	case "piper":
		ready := piperExe() != "" && len(piperModels()) > 0
		tts.Title, tts.Done, tts.Kind, tts.Link = "Voices: Piper (free, local)", ready, "link", "#providers"
		if !ready {
			tts.Title += ": not installed"
			tts.Button = "Install Piper"
		}
	case "pockettts":
		ready := pocketInstalled()
		tts.Title, tts.Done, tts.Kind, tts.Link = "Voices: Pocket-TTS (free, local, CPU)", ready, "link", "#providers"
		if !ready {
			tts.Title += ": setting up"
			tts.Button = "Show progress"
		}
	case "off":
		tts.Title, tts.Kind, tts.Link, tts.Button, tts.Optional = "Voices are off (subtitles only)", "link", "#providers", "Pick a voice engine", true
	default:
		tts.Title, tts.Done, tts.Optional = "Voices: Windows voices (free). For cloned NPC voices add an ElevenLabs or Inworld key", true, true
		tts.Kind, tts.Link, tts.Button = "link", "#keys", "Voice keys"
	}
	out = append(out, tts)

	// cloning references
	if c.VoiceCloning && (c.TTSEngine == "elevenlabs" || c.TTSEngine == "inworld") {
		n := 0
		for _, r := range voiceSampleTable() {
			if len(r.Files) > 0 {
				n++
			}
		}
		out = append(out, TodoItem{ID: "refs", Title: "Voice references for cloning", Optional: true, Done: n > 0, Kind: "link", Link: "#voices", Button: "Voices & Cloning",
			Why: "Each game voice needs about 5 s of the real NPC to clone. ViceNet has NPCs you look at or talk to say a few of their own lines and records them (Voice sampling); you can also add WAVs yourself."})
	}

	out = append(out, TodoItem{ID: "game", Title: "Game connected", Done: isConnected(), Kind: "info",
		Why: "Start GTA VI the way you always do (your VIctory-based build with VISE: larp, Ignition...); ViceNet.asi connects by itself when you're in the world."})
	out = append(out, TodoItem{ID: "chain", Title: "Save chain: " + c.SaveChain, Done: true, Optional: true, Kind: "link", Link: "#persistent", Button: "Change",
		Why: "Persistent NPCs, memories and relationships belong to this chain. Start a new one for a new playthrough."})
	if len(c.DisabledNatives) > 0 {
		out = append(out, TodoItem{ID: "natives", Title: "Game functions switched off: " + strings.Join(c.DisabledNatives, ", "), Done: true, Optional: true, Kind: "link", Link: "#settings", Button: "Game safety",
			Why: "These crashed in your game build, so ViceNet stopped calling them (that keeps the game from black-screening). The features that used them do less."})
	}
	return out
}

func webTodo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/todo", func(w http.ResponseWriter, r *http.Request) { ok(w, todoList()) })
	mux.HandleFunc("POST /api/fw/natives/clear", func(w http.ResponseWriter, r *http.Request) {
		updateConfig(func(c *Config) { c.DisabledNatives = nil })
		ok(w, map[string]any{"ok": true, "note": "takes effect the next time the game starts"})
	})
}

// POST /api/tts: the voice engine, its provider, its model and (optionally) its key, saved together from the
// LLM Roles & Providers page. Each engine keeps its own model: Inworld, ElevenLabs and OpenAI-compatible.
type ttsIn struct {
	Engine   string `json:"engine"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Key      string `json:"key"`
	Cloning  *bool  `json:"cloning"`
}

func saveTTS(in ttsIn) error {
	switch in.Engine {
	case "windows", "openai", "elevenlabs", "inworld", "gemini", "piper", "qwen3tts", "pockettts", "off":
	default:
		return fmt.Errorf("unknown voice engine %q", in.Engine)
	}
	model := strings.TrimSpace(in.Model)
	key := cleanKey(in.Key)
	updateConfig(func(c *Config) {
		c.TTSEngine = in.Engine
		switch in.Engine {
		case "inworld":
			c.TTSProvider = "inworld"
			if model != "" {
				c.InworldModel = model
			}
		case "elevenlabs":
			c.TTSProvider = "elevenlabs"
			if model != "" {
				c.ElevenLabsModel = model
			}
		case "gemini":
			c.TTSProvider = "gemini_tts"
			if model != "" {
				c.GeminiTTSModel = model
			}
		case "pockettts":
			c.TTSProvider = "pockettts" // (2.1.14) runPocket sets it up and starts it
		case "qwen3tts":
			c.TTSProvider = "qwen3tts"
			if strings.Contains(model, "1.7") {
				c.Qwen3TTSModel = "1.7B"
			} else if model != "" {
				c.Qwen3TTSModel = "0.6B"
			}
		case "openai":
			if in.Provider != "" {
				c.TTSProvider = in.Provider
			}
			if model != "" {
				c.TTSModel = model
			}
		}
		if in.Cloning != nil {
			c.VoiceCloning = *in.Cloning
		}
		if key != "" && !isMasked(key) {
			for i := range c.Providers {
				if c.Providers[i].ID == c.TTSProvider {
					c.Providers[i].APIKey = key
				}
			}
			if c.TTSProvider == "elevenlabs" {
				c.ElevenLabsKey = key
			}
		}
	})
	return nil
}

func webTTS(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/tts", func(w http.ResponseWriter, r *http.Request) {
		var in ttsIn
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if err := saveTTS(in); err != nil {
			fail(w, 400, err.Error())
			return
		}
		c := C()
		p, _ := providerByID(c.TTSProvider)
		hasKey := c.TTSEngine == "windows" || c.TTSEngine == "off" || c.TTSEngine == "piper" || c.TTSEngine == "qwen3tts" || c.TTSEngine == "pockettts" || !p.NeedKey || ttsKey(p.ID) != ""
		ok(w, map[string]any{"ok": true, "engine": c.TTSEngine, "provider": c.TTSProvider, "has_key": hasKey, "piper_ready": piperExe() != "" && len(piperModels()) > 0,
			"qwen_ready": qwenInstalled(), "pocket_ready": pocketInstalled()})
	})
	// (2.0.71) the local Qwen3-TTS: status, install, its settings, restart
	mux.HandleFunc("GET /api/fw/qwen3tts", func(w http.ResponseWriter, r *http.Request) { ok(w, qwenStatus()) })
	mux.HandleFunc("POST /api/fw/qwen3tts/install", func(w http.ResponseWriter, r *http.Request) {
		if err := installQwen(); err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, qwenStatus())
	})
	mux.HandleFunc("POST /api/fw/qwen3tts/settings", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Model, Language string }
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		was := C().Qwen3TTSModel
		updateConfig(func(c *Config) {
			if strings.Contains(in.Model, "1.7") {
				c.Qwen3TTSModel = "1.7B"
			} else if in.Model != "" {
				c.Qwen3TTSModel = "0.6B"
			}
			if l := strings.TrimSpace(in.Language); l != "" {
				c.Qwen3TTSLanguage = l
			}
		})
		if C().Qwen3TTSModel != was {
			stopQwen() // started again with the other model
			qwMu.Lock()
			qwFails = 0
			qwMu.Unlock()
		}
		ok(w, qwenStatus())
	})
	mux.HandleFunc("POST /api/fw/qwen3tts/restart", func(w http.ResponseWriter, r *http.Request) {
		stopQwen()
		qwMu.Lock()
		qwFails, qwErr = 0, ""
		qwMu.Unlock()
		ok(w, qwenStatus())
	})
	// Voices page, ElevenLabs / Inworld tab: key, model and cloning, without changing the voice engine.
	mux.HandleFunc("POST /api/voices/provider", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider, Key, Model string
			Cloning              *bool
		}
		if readJSON(r, &in) != nil || (in.Provider != "inworld" && in.Provider != "elevenlabs") {
			fail(w, 400, "provider: inworld or elevenlabs")
			return
		}
		key := cleanKey(in.Key)
		updateConfig(func(c *Config) {
			if key != "" && !isMasked(in.Key) {
				for i := range c.Providers {
					if c.Providers[i].ID == in.Provider {
						c.Providers[i].APIKey = key
					}
				}
				if in.Provider == "elevenlabs" {
					c.ElevenLabsKey = key
				}
			}
			if m := strings.TrimSpace(in.Model); m != "" {
				if in.Provider == "inworld" {
					c.InworldModel = m
				} else {
					c.ElevenLabsModel = m
				}
			}
			if in.Cloning != nil {
				c.VoiceCloning = *in.Cloning
			}
		})
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/voices/provider/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Provider string }
		_ = readJSON(r, &in)
		var pcm *PCM
		err := manually(func() error {
			var e error
			c := C()
			switch in.Provider {
			case "inworld":
				pcm, e = inworldSpeech(c, "Yo. You lost or somethin'?", defaultVoicePoolFor("inworld", true)[0], nil)
			case "elevenlabs":
				pcm, e = elevenLabsSpeech(c, "Yo. You lost or somethin'?", defaultVoicePoolFor("elevenlabs", true)[0], nil)
			default:
				e = errors.New("provider: inworld or elevenlabs")
			}
			return e
		})
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		go playTest(pcm, C().Volume)
		ok(w, map[string]any{"seconds": pcm.Duration().Seconds()})
	})
	registerGeminiRoutes(mux)
	mux.HandleFunc("GET /api/fw/piper", func(w http.ResponseWriter, r *http.Request) { ok(w, piperStatus()) })
	mux.HandleFunc("POST /api/fw/piper/install", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Voices []string `json:"voices"`
		}
		_ = readJSON(r, &in)
		if err := installPiper(in.Voices); err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, nil)
	})
}

func defaultVoicePoolFor(engine string, male bool) []string {
	switch engine {
	case "inworld":
		if male {
			return inworldMale
		}
		return inworldFemale
	case "elevenlabs":
		if male {
			return elevenMale
		}
		return elevenFemale
	case "gemini":
		return geminiPool(male)
	}
	return []string{""}
}
