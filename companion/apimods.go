package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// (2.1.22) Every mod that uses ViceNet's API is on the Plugin Hub: one that registered itself
// (POST /api/v1/mods/register), and also one that only added actions, triggers, decorators or event types under
// its name (PandaMart's actions showed on the Actions page with no mod anywhere). Each card says what it added,
// when it was last heard from, and switches all its actions and triggers on or off at once. Mods seen before are
// remembered (mods.json), so a mod that isn't running shows as not connected instead of vanishing.

type apiModItem struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type apiModView struct {
	ModInfo
	Key        string       `json:"key"`
	Connected  bool         `json:"connected"`
	Actions    []apiModItem `json:"actions"`
	Triggers   []apiModItem `json:"triggers"`
	Decorators []string     `json:"decorators"`
	Schemas    []string     `json:"schemas"`
	Enabled    bool         `json:"enabled"` // every action and trigger it added is on
}

func modsFile() string { return filepath.Join(baseDir, "mods.json") }

func loadKnownMods() {
	b, err := os.ReadFile(modsFile())
	if err != nil {
		return
	}
	var l []ModInfo
	if json.Unmarshal(b, &l) != nil {
		return
	}
	modMu.Lock()
	for i := range l {
		k := strings.ToLower(l[i].Name)
		if k != "" && mods[k] == nil {
			m := l[i]
			knownMods[k] = &m
		}
	}
	modMu.Unlock()
}

var knownMods = map[string]*ModInfo{} // seen in an earlier session (modMu)

func saveKnownMods() {
	modMu.Lock()
	all := map[string]ModInfo{}
	for k, m := range knownMods {
		all[k] = *m
	}
	for k, m := range mods {
		all[k] = *m
	}
	modMu.Unlock()
	l := make([]ModInfo, 0, len(all))
	for _, m := range all {
		l = append(l, m)
	}
	sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i].Name) < strings.ToLower(l[j].Name) })
	b, _ := json.MarshalIndent(l, "", "  ")
	_ = os.WriteFile(modsFile(), b, 0o644)
}

// noteMod: a mod name seen on something it added (an action, a trigger...): known from now on.
func noteMod(name string) {
	k := strings.ToLower(strings.TrimSpace(name))
	if k == "" || k == "api" || k == "builtin" || k == "file" {
		return
	}
	modMu.Lock()
	m := mods[k]
	if m == nil {
		m = knownMods[k]
	}
	isNew := m == nil
	if isNew {
		m = &ModInfo{Name: name, Registered: time.Now()}
		mods[k] = m
	}
	m.LastSeen = time.Now()
	modMu.Unlock()
	if isNew {
		saveKnownMods()
	}
}

func modOfSource(src string) string {
	if s, ok := strings.CutPrefix(src, "api:"); ok {
		return s
	}
	switch {
	case src == "" || src == "builtin" || src == "file" || src == "embedded" || src == "plugin" || strings.HasPrefix(src, "plugin:"):
		return "" // ViceNet's own (its Plugin Hub packs are listed above the mods)
	}
	return src
}

func apiModsList() []apiModView {
	views := map[string]*apiModView{}
	get := func(name string) *apiModView {
		k := strings.ToLower(name)
		if k == "api" {
			name = "Unnamed API clients"
		}
		v := views[k]
		if v == nil {
			v = &apiModView{Key: k, ModInfo: ModInfo{Name: name}, Actions: []apiModItem{}, Triggers: []apiModItem{}, Decorators: []string{}, Schemas: []string{}}
			views[k] = v
		}
		return v
	}
	modMu.Lock()
	for k, m := range knownMods {
		v := get(m.Name)
		v.ModInfo = *m
		v.Key = k
	}
	for k, m := range mods {
		v := get(m.Name)
		v.ModInfo = *m
		v.Key = k
		v.Connected = time.Since(m.LastSeen) < 3*time.Minute
	}
	modMu.Unlock()
	type ma struct{ mod, name string }
	var acts []ma
	regMu.RLock()
	for _, a := range registry {
		if m := modOfSource(a.Source); m != "" {
			acts = append(acts, ma{m, a.Name})
		}
	}
	regMu.RUnlock()
	for _, a := range acts { // (outside regMu: actionEnabled takes it again)
		v := get(a.mod)
		v.Actions = append(v.Actions, apiModItem{a.name, actionEnabled(a.name)})
	}
	trigMu.Lock()
	for _, t := range triggers {
		if m := modOfSource(t.Source); m != "" {
			v := get(m)
			v.Triggers = append(v.Triggers, apiModItem{t.Name, t.Enabled})
		}
	}
	trigMu.Unlock()
	decoMu.RLock()
	for _, d := range decorators {
		if m := modOfSource(d.Source); m != "" {
			v := get(m)
			v.Decorators = append(v.Decorators, d.Name)
		}
	}
	decoMu.RUnlock()
	schemaMu.RLock()
	for _, s := range schemas {
		if m := modOfSource(s.Source); m != "" {
			v := get(m)
			v.Schemas = append(v.Schemas, s.Type)
		}
	}
	schemaMu.RUnlock()
	out := make([]apiModView, 0, len(views))
	for _, v := range views {
		sort.Slice(v.Actions, func(i, j int) bool { return v.Actions[i].Name < v.Actions[j].Name })
		sort.Slice(v.Triggers, func(i, j int) bool { return v.Triggers[i].Name < v.Triggers[j].Name })
		sort.Strings(v.Decorators)
		sort.Strings(v.Schemas)
		v.Enabled = len(v.Actions)+len(v.Triggers) > 0
		for _, a := range v.Actions {
			v.Enabled = v.Enabled && a.Enabled
		}
		for _, t := range v.Triggers {
			v.Enabled = v.Enabled && t.Enabled
		}
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func webAPIMods(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/apimods", func(w http.ResponseWriter, r *http.Request) { ok(w, apiModsList()) })
	mux.HandleFunc("POST /api/fw/apimods/toggle", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key string `json:"key"`
			On  bool   `json:"on"`
		}
		if readJSON(r, &in) != nil || in.Key == "" {
			fail(w, 400, "key is required")
			return
		}
		var acts []string
		for _, v := range apiModsList() {
			if v.Key != in.Key {
				continue
			}
			for _, a := range v.Actions {
				acts = append(acts, a.Name)
			}
			trigMu.Lock()
			for _, t := range v.Triggers {
				if tr := triggers[t.Name]; tr != nil {
					tr.Enabled = in.On
				}
			}
			trigMu.Unlock()
		}
		updateConfig(func(c *Config) {
			for _, a := range acts {
				c.Actions[a] = ActionSetting{Enabled: in.On}
			}
		})
		ok(w, apiModsList())
	})
}
