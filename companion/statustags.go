package main

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Status tags for mods (POST /api/v1/actors/{id}/status): a few words a mod keeps on a person ("topless", "in a scene
// with Jason, playful") that ViceNet shows where it already says what people have on: after their line in everyone's
// "nearby" list, and in their own prompt as "Right now: ...". One short line per person instead of events that pile up,
// so it costs a few tokens and is always current. Each mod has its own tag per person; empty text removes it; ttlMs
// lets it run out by itself.
//
//	POST /api/v1/actors/{id}/status {"text": "topless", "ttlMs": 0}     (the mod from X-ViceNet-Mod, or "mod")
//	GET  /api/v1/actors/{id}/status                                    -> {"mods": {mod: text}, "text": "..."}
type statusTag struct {
	text  string
	until time.Time
}

var (
	statusMu   sync.Mutex
	statusTags = map[string]map[string]statusTag{} // person id -> mod -> tag
)

// statusTagOf: every mod's tag on this person, "; " between them ("" for none).
func statusTagOf(id string) string {
	if id == "" {
		return ""
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	m := statusTags[strings.ToLower(id)]
	if len(m) == 0 {
		return ""
	}
	now := time.Now()
	mods := make([]string, 0, len(m))
	for mod, t := range m {
		if !t.until.IsZero() && now.After(t.until) {
			delete(m, mod)
			continue
		}
		mods = append(mods, mod)
	}
	sort.Strings(mods)
	parts := make([]string, 0, len(mods))
	for _, mod := range mods {
		parts = append(parts, m[mod].text)
	}
	return strings.Join(parts, "; ")
}

func setStatusTag(id, mod, text string, ttl time.Duration) {
	id, mod = strings.ToLower(strings.TrimSpace(id)), strings.TrimSpace(mod)
	text = strings.TrimSpace(strings.NewReplacer("\n", " ", "\r", " ", "|", "/").Replace(text))
	if len([]rune(text)) > 120 {
		text = string([]rune(text)[:117]) + "..."
	}
	statusMu.Lock()
	defer statusMu.Unlock()
	if text == "" {
		delete(statusTags[id], mod)
		return
	}
	if statusTags[id] == nil {
		statusTags[id] = map[string]statusTag{}
	}
	t := statusTag{text: text}
	if ttl > 0 {
		t.until = time.Now().Add(ttl)
	}
	statusTags[id][mod] = t
}

func apiStatusTags(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("POST /api/v1/actors/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Mod   string `json:"mod"`
			Text  string `json:"text"`
			TTLMs int    `json:"ttlMs"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		mod := in.Mod
		if mod == "" {
			mod = r.Header.Get("X-ViceNet-Mod")
		}
		if mod == "" {
			mod = "mod"
		}
		setStatusTag(r.PathValue("id"), mod, in.Text, time.Duration(in.TTLMs)*time.Millisecond)
		ok(w, nil)
	})
	h("GET /api/v1/actors/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		id := strings.ToLower(r.PathValue("id"))
		statusTagOf(id) // drops the expired ones
		statusMu.Lock()
		mods := map[string]string{}
		for mod, t := range statusTags[id] {
			mods[mod] = t.text
		}
		statusMu.Unlock()
		ok(w, map[string]any{"mods": mods, "text": statusTagOf(id)})
	})
}
