package main

import (
	"net/http"
	"strings"
)

// Model tiers (2.0.51): three recommended models per provider - budget (what ViceNet already uses for it),
// high-end and low-end - with the exact model IDs each API takes. Checked against each provider's own model
// list / docs on 2026-12-11. LM Studio, KoboldCpp, llama.cpp and the custom server run whatever model you load,
// so they get no list.

type modelTier struct {
	Tier  string `json:"tier"` // budget | high | low
	Model string `json:"model"`
	Note  string `json:"note"`
}

type providerTiers struct {
	Provider string      `json:"provider"`
	Kind     string      `json:"kind"` // chat | tts
	Tiers    []modelTier `json:"tiers"`
	Note     string      `json:"note,omitempty"`
}

// openRouterBudget: OpenRouter's budget tier is ViceNet's own per-role defaults (each role its tuned rotation).
const openRouterBudget = "(ViceNet's per-role defaults)"

var modelTierList = []providerTiers{
	{Provider: "openrouter", Kind: "chat", Tiers: []modelTier{
		{"budget", openRouterBudget, "Each role keeps its own tuned rotation (Gemma 4, DeepSeek, Qwen, Gemini 3 Flash...)."},
		{"high", "openai/gpt-6.2-sol", "OpenAI's GPT-6.2 Sol (released Nov 17, 2026): about $2 in / $10 out per 1M tokens."},
		{"low", "meta-llama/llama-3.1-8b-instruct", "Small and fast: about $0.02 in / $0.04 out per 1M tokens. Plainer writing."},
	}},
	{Provider: "nvidia", Kind: "chat", Note: "NVIDIA's hosted API is a free trial with rate limits (build.nvidia.com).", Tiers: []modelTier{
		{"budget", "meta/llama-3.3-70b-instruct", "Llama 3.3 70B: no thinking step, so replies come quickly."},
		{"high", "deepseek-ai/deepseek-v4-pro-0813", "DeepSeek V4 Pro (Aug 2026 release). A thinking model: slower replies."},
		{"low", "meta/llama-3.1-8b-instruct", "Llama 3.1 8B: the fastest, plainest."},
	}},
	{Provider: "openai", Kind: "chat", Tiers: []modelTier{
		{"budget", "gpt-4o-mini", "$0.15 in / $0.60 out per 1M. OpenAI shuts it down on Jan 14, 2027 (their replacement: gpt-6-luna)."},
		{"high", "gpt-6.2-sol", "$2 in / $10 out per 1M. Sent with reasoning effort \"none\" so NPCs answer quickly."},
		{"low", "gpt-6-luna", "$0.10 in / $0.50 out per 1M: cheaper than gpt-4o-mini. Reasoning effort \"none\"."},
	}},
	{Provider: "groq", Kind: "chat", Tiers: []modelTier{
		{"budget", "llama-3.3-70b-versatile", "Groq production model, ~280 tokens/s."},
		{"high", "openai/gpt-oss-120b", "Groq production model, ~500 tokens/s, $0.33 in / $0.71 out per 1M."},
		{"low", "llama-3.1-8b-instant", "Groq production model, ~560 tokens/s."},
	}},
	{Provider: "deepseek", Kind: "chat", Note: "DeepSeek offers only two models. deepseek-chat and deepseek-reasoner were retired on Jul 24, 2026. ViceNet turns DeepSeek's thinking mode off (NPCs answer faster).", Tiers: []modelTier{
		{"budget", "deepseek-flash", "DeepSeek V4.1 Flash, the successor of deepseek-chat: $0.15-0.30 in / $0.60-1.20 out per 1M."},
		{"high", "deepseek-v4-pro", "DeepSeek V4 Pro: $0.66-1.32 in / $1.98-3.96 out per 1M."},
		{"low", "deepseek-flash", "The same as budget: DeepSeek has nothing smaller."},
	}},
	{Provider: "nanogpt", Kind: "chat", Tiers: []modelTier{
		{"budget", "deepseek/deepseek-v3.2", "What ViceNet's setup wizard picks for NanoGPT."},
		{"high", "z-ai/glm-5.3", "GLM 5.3."},
		{"low", "z-ai/glm-5.3-flash", "GLM 5.3 Flash."},
	}},
	{Provider: "ollama", Kind: "chat", Note: "Runs on your PC: pull the model first (ollama pull <name>). Bigger needs more VRAM.", Tiers: []modelTier{
		{"budget", "llama3.1", "What ViceNet's setup wizard picks for Ollama (8B, ~5 GB)."},
		{"high", "gemma4:31b", "Gemma 4 31B (~20 GB)."},
		{"low", "gemma4:e2b", "Gemma 4 E2B (~7 GB)."},
	}},
	{Provider: "openai", Kind: "tts", Note: "OpenAI shuts down all three of its speech models (gpt-4o-mini-tts, tts-1, tts-1-hd) on Jan 6, 2027. Its suggested replacement is a Realtime API model, which ViceNet doesn't use.", Tiers: []modelTier{
		{"budget", "gpt-4o-mini-tts", "Follows each line's tone. $0.60 per 1M text tokens + $12 per 1M audio tokens."},
		{"high", "tts-1-hd", "$30 per 1M characters. Doesn't follow tone instructions."},
		{"low", "tts-1", "$15 per 1M characters. Doesn't follow tone instructions."},
	}},
	{Provider: "elevenlabs", Kind: "tts", Tiers: []modelTier{
		{"budget", "eleven_flash_v2_5", "~100 ms, 32 languages."},
		{"high", "eleven_v4_turbo", "ElevenLabs' most expressive real-time model, ~100 ms, 90+ languages."},
		{"low", "eleven_flash_v2", "~135 ms, English only."},
	}},
	{Provider: "inworld", Kind: "tts", Note: "Inworld has two current models. TTS-1 and 1-Max were discontinued on Jun 15, 2026; TTS-1.5 is deprecated.", Tiers: []modelTier{
		{"budget", "inworld-tts-2-flash", "Inworld's fastest and cheapest: $15 per 1M characters."},
		{"high", "inworld-tts-2", "Inworld's most expressive: $25 per 1M characters, about 5x slower to start."},
		{"low", "inworld-tts-2-flash", "The same as budget: nothing smaller is current."},
	}},
	{Provider: "gemini_tts", Kind: "tts", Tiers: []modelTier{
		{"budget", "gemini-3.8-flash-tts", "Google's current Gemini TTS model."},
		{"high", "gemini-2.5-pro-preview-tts", "The older Pro preview model; 3.8 Flash is newer and may sound as good."},
		{"low", "gemini-3.8-flash-lite-tts", "The fast, high-throughput 3.8 model."},
	}},
}

// tiersFor: the tiers for one provider and kind.
func tiersFor(provider, kind string) (providerTiers, bool) {
	for _, t := range modelTierList {
		if t.Provider == provider && t.Kind == kind {
			return t, true
		}
	}
	return providerTiers{}, false
}

// applyTier: chat: every role on that provider (not the Decisions role) gets the tier's model (temperatures kept;
// OpenRouter's budget restores each role's defaults). TTS: the provider's model setting.
func applyTier(provider, kind, tier string) (int, error) {
	pt, ok := tiersFor(provider, kind)
	if !ok {
		return 0, errBadTier
	}
	var mt modelTier
	for _, t := range pt.Tiers {
		if t.Tier == tier {
			mt = t
		}
	}
	if mt.Model == "" {
		return 0, errBadTier
	}
	n := 0
	updateConfig(func(c *Config) {
		if kind == "tts" {
			switch provider {
			case "inworld":
				c.InworldModel = mt.Model
			case "elevenlabs":
				c.ElevenLabsModel = mt.Model
			case "gemini_tts":
				c.GeminiTTSModel = mt.Model
			case "openai":
				if c.TTSProvider == "openai" {
					c.TTSModel = mt.Model
				}
			}
			n = 1
			return
		}
		def := defaultRoles()
		for name, r := range c.Roles {
			if r.Provider != provider || name == "decisions" {
				continue
			}
			if mt.Model == openRouterBudget {
				if d, ok := def[name]; ok && d.Provider == provider {
					r.Models = append([]ModelParam(nil), d.Models...)
				}
			} else {
				temp := 0.8
				if len(r.Models) > 0 {
					temp = r.Models[0].Temperature
				}
				r.Models = []ModelParam{{mt.Model, temp}}
			}
			c.Roles[name] = r
			n++
		}
	})
	return n, nil
}

type tierErr string

func (e tierErr) Error() string { return string(e) }

const errBadTier = tierErr("no such provider / tier")

func modelTierRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/models/tiers", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		type view struct {
			providerTiers
			Name    string `json:"name"`
			Current string `json:"current"`
		}
		var out []view
		for _, t := range modelTierList {
			p, ok := providerByID(t.Provider)
			if !ok {
				continue
			}
			cur := ""
			if t.Kind == "tts" {
				switch t.Provider {
				case "inworld":
					cur = c.InworldModel
				case "elevenlabs":
					cur = c.ElevenLabsModel
				case "gemini_tts":
					cur = geminiModel(c)
				case "openai":
					cur = c.TTSModel
				}
			} else {
				var used []string
				for name, r := range c.Roles {
					if r.Provider == t.Provider && name != "decisions" {
						for _, m := range r.Models {
							used = appendUnique(used, m.Name)
						}
					}
				}
				cur = strings.Join(used, ", ")
			}
			out = append(out, view{t, p.Name, cur})
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/models/tiers/apply", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Provider, Kind, Tier string }
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		n, err := applyTier(in.Provider, in.Kind, in.Tier)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]any{"changed": n})
	})
}

func appendUnique(l []string, s string) []string {
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}

// openAIReasoning (2.0.51): OpenAI's GPT-5 / GPT-6 / o-series are reasoning models: they take
// max_completion_tokens (not max_tokens) and no temperature. GPT-5.1 and later (and GPT-6) accept reasoning
// effort "none" (no thinking: quick NPC lines); the first GPT-5 models only go down to "minimal".
func openAIReasoning(model string) (reasoning bool, effort string) {
	m := strings.ToLower(model)
	switch {
	case strings.HasPrefix(m, "gpt-6"):
		return true, "none"
	case strings.HasPrefix(m, "gpt-5-") || m == "gpt-5" || strings.HasPrefix(m, "gpt-5-mini") || strings.HasPrefix(m, "gpt-5-nano"):
		return true, "minimal"
	case strings.HasPrefix(m, "gpt-5."):
		return true, "none"
	case len(m) > 1 && m[0] == 'o' && m[1] >= '1' && m[1] <= '9':
		return true, "low"
	}
	return false, ""
}
