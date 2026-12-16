package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// The player's own character bio (1.23): written by hand or designed with AI from a few lines of guidance.
// NPCs get it from their own perspective: anyone sees the appearance; people who know the player also know
// who they are (summary, occupation, personality, background).

var playerBioFields = []string{"summary", "occupation", "personality", "background", "appearance", "skills", "relationships", "aspirations", "speech_style"}

func playerBioFor(npcID string) string {
	b := C().PlayerBio
	if len(b) == 0 {
		return ""
	}
	var parts []string
	if a := strings.TrimSpace(b["appearance"]); a != "" {
		parts = append(parts, "What they look like: "+a)
	}
	known := npcID != "" && getRelation(npcSnapshot(npcID).Key, "player").Familiarity > 0
	if known {
		for _, f := range []string{"summary", "occupation", "personality", "background"} {
			if v := strings.TrimSpace(b[f]); v != "" {
				parts = append(parts, strings.ToUpper(f[:1])+f[1:]+": "+v)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func playerBioAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/player/bio", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		writeJSON(w, map[string]any{"name": playerName(), "items": c.PlayerItems, "bio": c.PlayerBio, "fields": playerBioFields})
	})
	mux.HandleFunc("POST /api/player/bio", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Bio   map[string]string `json:"bio"`
			Name  *string           `json:"name"`
			Items []string          `json:"items"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			if in.Bio != nil {
				c.PlayerBio = in.Bio
			}
			if in.Name != nil {
				c.PlayerName = *in.Name
			}
			if in.Items != nil {
				c.PlayerItems = in.Items
			}
		})
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/player/bio/generate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Guide string `json:"guide"`
		}
		_ = readJSON(r, &in)
		role := "CharacterProfileGeneration"
		if !roleUsable(role) {
			role = "default"
		}
		cur, _ := json.Marshal(C().PlayerBio)
		prompt := fmt.Sprintf(`%s

Write the character profile of the player character, %s, the protagonist the player plays in GTA VI (Vice City, Leonida).
Guidance from the player (follow it closely): %s
What's already written (keep what fits the guidance): %s

Reply with a JSON object only, with these string fields: summary, occupation, personality, background, appearance (no clothing), skills, relationships, aspirations, speech_style. Concrete, gritty, short.`,
			renderPrompt("setting", nil), playerName(), firstNonEmpty(strings.TrimSpace(in.Guide), "(none: make a fitting one)"), string(cur))
		t0 := time.Now()
		out, err := chat(role, []Msg{{Role: "user", Content: prompt}}, playerName()+" (bio)")
		if err != nil {
			fail(w, 502, "the AI didn't answer: "+err.Error())
			return
		}
		out = stripThinking(out)
		if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
			out = out[i : j+1]
		}
		var raw map[string]any
		if json.Unmarshal([]byte(out), &raw) != nil {
			fail(w, 502, "the AI's answer wasn't a profile (try again)")
			return
		}
		bio := map[string]string{}
		for _, f := range playerBioFields {
			switch v := raw[f].(type) {
			case string:
				bio[f] = v
			case []any:
				var l []string
				for _, x := range v {
					l = append(l, "- "+fmt.Sprint(x))
				}
				bio[f] = strings.Join(l, "\n")
			}
		}
		updateConfig(func(c *Config) { c.PlayerBio = bio })
		writeJSON(w, map[string]any{"ok": true, "bio": bio, "ms": time.Since(t0).Milliseconds()})
	})
	// a compact list of everyone ViceNet knows, for the NPCs page (1.23)
	mux.HandleFunc("GET /api/fw/npclist", func(w http.ResponseWriter, r *http.Request) {
		s := currentWorld()
		var out []map[string]any
		for _, n := range allNPCs() {
			if isAnimalModel(n.ModelName) {
				continue
			}
			row := map[string]any{"uuid": n.UUID, "key": n.Key, "name": n.Name, "occupation": n.Occupation, "ped_type": n.PedType,
				"persistent": n.VNID != "", "vn_id": n.VNID, "following": n.Following, "guard": n.Guard, "police": n.Police,
				"bio": n.Bio != nil, "male": n.Male, "age": ageOf(n), "mood": n.Mood, "memories": len(n.Memories),
				"last_seen": n.LastSeen, "portrait": n.Appearance.Portrait, "phone": n.Phone, "contact": getRelation(n.Key, "player").Contact,
				"deceased": n.Deceased, "died_how": n.DiedHow, "died_at": n.DiedAt,
				"first_seen": n.FirstSeen, "last_talk": n.LastTalk, "persisted_at": n.PersistedAt} // (2.1.15)
			if s != nil && n.ID != "" {
				if p, ok := s.ped(n.ID); ok {
					row["distance"], row["state"] = s.distToPlayer(p), pedState(p)
				}
			}
			out = append(out, row)
		}
		writeJSON(w, out)
	})
}

// setupAPI (1.23): the first-run setup wizard's state.
func setupAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/setup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"done": C().SetupDone})
	})
	mux.HandleFunc("POST /api/setup", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Done bool `json:"done"`
		}
		_ = readJSON(r, &in)
		updateConfig(func(c *Config) { c.SetupDone = in.Done })
		writeJSON(w, map[string]bool{"ok": true})
	})
	// provider logos: drop <id>.png into ViceNet\logos (none ship: they're the services' trademarks)
	mux.HandleFunc("GET /logos/{file}", func(w http.ResponseWriter, r *http.Request) {
		f := filepath.Base(r.PathValue("file"))
		if !strings.HasSuffix(strings.ToLower(f), ".png") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(baseDir, "logos", f))
	})
}
