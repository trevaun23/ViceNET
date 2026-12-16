package main

import (
	"net/http"
	"strings"
)

// The Universal Translator page (1.28): opt-in. When on, every NPC line is re-said in that person's speech style
// by a fast model (the UniversalTranslator role), with the player's own extra instructions.
func translatorAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/translator", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		rr := c.Roles["UniversalTranslator"]
		model := ""
		if len(rr.Models) > 0 {
			model = rr.Models[0].Name
		}
		var people []map[string]string
		for _, n := range allNPCs() {
			if n.Bio != nil || n.Quick != nil {
				people = append(people, map[string]string{"key": n.Key, "name": n.Name})
			}
			if len(people) >= 60 {
				break
			}
		}
		writeJSON(w, map[string]any{"on": c.DialectPass, "scenes": c.TranslatorScenes, "extra": c.TranslatorExtra,
			"provider": rr.Provider, "model": model, "people": people})
	})
	mux.HandleFunc("POST /api/translator", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			On       *bool   `json:"on"`
			Scenes   *bool   `json:"scenes"`
			Extra    *string `json:"extra"`
			Provider string  `json:"provider"`
			Model    string  `json:"model"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			if in.On != nil {
				c.DialectPass = *in.On
			}
			if in.Scenes != nil {
				c.TranslatorScenes = *in.Scenes
			}
			if in.Extra != nil {
				c.TranslatorExtra = strings.TrimSpace(*in.Extra)
			}
			if m := strings.TrimSpace(in.Model); m != "" {
				rr := c.Roles["UniversalTranslator"]
				t := 0.7
				if len(rr.Models) > 0 {
					t = rr.Models[0].Temperature
				}
				rr.Models = []ModelParam{{m, t}}
				if in.Provider != "" {
					rr.Provider = in.Provider
				}
				if rr.MaxTokens == 0 {
					rr.MaxTokens = 512
				}
				c.Roles["UniversalTranslator"] = rr
			}
		})
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/translator/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Key, Text string }
		if readJSON(r, &in) != nil || strings.TrimSpace(in.Text) == "" {
			fail(w, 400, "text needed")
			return
		}
		n, ok := personaOrNPC(in.Key)
		if !ok {
			fail(w, 404, "pick someone")
			return
		}
		out := manually(func() string { return dialectPass(n, firstNonEmpty(n.ID, n.Key), in.Text, "") })
		writeJSON(w, map[string]string{"out": out, "style": speechStyleFor(n, firstNonEmpty(n.ID, n.Key))})
	})
}
