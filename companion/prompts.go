package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Prompts are Jinja/Inja templates (SkyrimNet's syntax) in ViceNet\prompts\*.prompt, with submodules in
// prompts\submodules\. Any decorator works inside them ({{ decnpc(npc.UUID).name }}, {{ currentWeather().name }}).
// Edit them on the dashboard's Prompts page; "Reset" restores the default. Your own prompt files (for
// SendCustomPromptToLLM or {% include %}) can sit next to them.

var (
	promptMu  sync.Mutex
	promptDir string
	tplCache  = map[string]struct {
		t   *Template
		mod time.Time
	}{}
)

var promptNameRe = regexp.MustCompile(`^[a-zA-Z0-9_\-]+(/[a-zA-Z0-9_\-]+)*$`)

func loadPrompts() {
	promptDir = filepath.Join(baseDir, "prompts")
	_ = os.MkdirAll(filepath.Join(promptDir, "submodules"), 0o755)
	// v1.1 Go-template prompts: moved aside (the v1.2 prompts are new files).
	if old, _ := filepath.Glob(filepath.Join(promptDir, "*.tmpl*")); len(old) > 0 {
		leg := filepath.Join(promptDir, "legacy-1.1")
		_ = os.MkdirAll(leg, 0o755)
		for _, f := range old {
			_ = os.Rename(f, filepath.Join(leg, filepath.Base(f)))
		}
		logf("moved %d v1.1 prompt files to prompts\\legacy-1.1 (v1.2 uses SkyrimNet-style .prompt files)", len(old))
	}
	_ = os.MkdirAll(filepath.Join(promptDir, "_defaults", "submodules"), 0o755)
	for name, body := range defaultPrompts {
		def := filepath.Join(promptDir, "_defaults", filepath.FromSlash(name)+".prompt")
		p := promptPath(name)
		cur, errCur := os.ReadFile(p)
		old, errOld := os.ReadFile(def)
		// unchanged since the last version wrote it: take the new default; edited prompts stay as they are
		if os.IsNotExist(errCur) || (errOld == nil && string(cur) == string(old) && string(cur) != body+"\n") {
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte(body+"\n"), 0o644)
		}
		_ = os.MkdirAll(filepath.Dir(def), 0o755)
		_ = os.WriteFile(def, []byte(body+"\n"), 0o644)
	}
}

func promptPath(name string) string {
	return filepath.Join(promptDir, filepath.FromSlash(name)+".prompt")
}

func cleanPromptName(name string) string {
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".tmpl"), ".prompt")
	return strings.Trim(strings.ReplaceAll(name, "\\", "/"), "/")
}

func promptText(name string) string {
	name = cleanPromptName(name)
	if promptDir != "" {
		if b, err := os.ReadFile(promptPath(name)); err == nil {
			return strings.TrimRight(string(b), "\n")
		}
	}
	return defaultPrompts[name]
}

// loadSubTemplate is the {% include %} / render_template loader (cached until the file changes).
func loadSubTemplate(name string) (*Template, error) {
	name = cleanPromptName(name)
	if !promptNameRe.MatchString(name) {
		return nil, fmt.Errorf("bad prompt name %q", name)
	}
	var mod time.Time
	if promptDir != "" {
		if st, err := os.Stat(promptPath(name)); err == nil {
			mod = st.ModTime()
		}
	}
	promptMu.Lock()
	c, ok := tplCache[name]
	promptMu.Unlock()
	if ok && c.mod.Equal(mod) && !mod.IsZero() {
		return c.t, nil
	}
	src := promptText(name)
	if src == "" {
		if _, ok := defaultPrompts[name]; !ok {
			return nil, fmt.Errorf("no prompt %q", name)
		}
	}
	t, err := parseTemplate(name, src)
	if err != nil {
		// a broken edit falls back to the default so the game keeps working
		logf("prompt %s has an error (%v): using the default", name, err)
		t, err = parseTemplate(name, defaultPrompts[name])
		if err != nil {
			return nil, err
		}
	}
	promptMu.Lock()
	tplCache[name] = struct {
		t   *Template
		mod time.Time
	}{t, mod}
	promptMu.Unlock()
	return t, nil
}

var camelRe = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func snakeKey(k string) string {
	if strings.ToLower(k) == k {
		return k
	}
	return strings.ToLower(camelRe.ReplaceAllString(k, "${1}_${2}"))
}

// promptVars: the variables every prompt gets, plus the caller's (CamelCase keys become snake_case).
func promptVars(data any) map[string]any {
	vars := map[string]any{"player": playerInfo()}
	if m, ok := data.(map[string]any); ok {
		for k, v := range m {
			if sv, ok := v.(string); ok && k == "Player" && sv == playerName() {
				continue // keep the player object (prints as the name, has .name, .wantedLevel...)
			}
			vars[snakeKey(k)] = v
		}
	}
	if id, ok := vars["npc_id"].(string); ok && id != "" {
		vars["npc"] = actorInfo(id)
		// stealth: an NPC who hasn't spotted the player gets nothing about who they are
		if !awareOfPlayer(id) {
			vars["player"] = hiddenPlayerInfo(id)
			vars["player_items"] = ""
			if w, ok := vars["world"].(string); ok {
				if s := currentWorld(); s != nil {
					vars["world"] = strings.Replace(w, "The player: "+playerText(s), "Someone may be nearby, unseen.", 1)
				}
			}
		}
	}
	return vars
}

func renderPrompt(name string, data any) string {
	out, err := renderPromptErr(name, data)
	if err != nil {
		logf("prompt %s: %v", cleanPromptName(name), err)
	}
	return out
}

func renderPromptErr(name string, data any) (string, error) {
	t, err := loadSubTemplate(name)
	if err != nil {
		return "", err
	}
	out, err := t.Render(promptVars(data))
	return collapseBlank(strings.TrimSpace(out)), err
}

var blankRe = regexp.MustCompile(`\n{3,}`)

func collapseBlank(s string) string { return blankRe.ReplaceAllString(s, "\n\n") }

type PromptInfo struct {
	Name     string `json:"name"`
	Default  bool   `json:"has_default"`
	Modified bool   `json:"modified"`
	Size     int    `json:"size"`
	Group    string `json:"group"`
}

func promptGroup(name string) string {
	switch {
	case strings.HasPrefix(name, "submodules/"):
		return "Submodules"
	case strings.HasPrefix(name, "dialogue"), name == "setting", name == "reaction", name == "narration":
		return "Dialogue"
	case strings.HasPrefix(name, "decision"), name == "action_select", name == "emote_pick":
		return "Decisions & actions"
	case strings.HasPrefix(name, "gm_"):
		return "Game Master"
	case strings.HasPrefix(name, "memory"), name == "diary_entry", name == "character_profile":
		return "Memory & bios"
	case name == "thought", name == "player_dialogue":
		return "Triggers"
	case name == "omnisight_scene", name == "describe_person":
		return "Vision"
	case name == "persona_name":
		return "Memory & bios"
	}
	if _, ok := defaultPrompts[name]; !ok {
		return "Custom"
	}
	return "Other"
}

func promptList() []PromptInfo {
	seen := map[string]bool{}
	var out []PromptInfo
	add := func(name string) {
		if seen[name] || strings.HasPrefix(name, "_defaults/") || strings.HasPrefix(name, "legacy-1.1/") {
			return
		}
		seen[name] = true
		txt := promptText(name)
		def, has := defaultPrompts[name]
		out = append(out, PromptInfo{Name: name, Default: has, Modified: has && strings.TrimSpace(txt) != strings.TrimSpace(def), Size: len(txt), Group: promptGroup(name)})
	}
	for k := range defaultPrompts {
		add(k)
	}
	if promptDir != "" {
		_ = filepath.Walk(promptDir, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && strings.HasSuffix(p, ".prompt") {
				rel, _ := filepath.Rel(promptDir, p)
				add(cleanPromptName(filepath.ToSlash(rel)))
			}
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func promptNames() []string {
	var n []string
	for _, p := range promptList() {
		n = append(n, p.Name)
	}
	return n
}

func savePrompt(name, body string) error {
	name = cleanPromptName(name)
	if !promptNameRe.MatchString(name) {
		return fmt.Errorf("prompt names use letters, digits, _ and - (folders with /)")
	}
	if _, err := parseTemplate(name, body); err != nil {
		return err
	}
	p := promptPath(name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	promptMu.Lock()
	delete(tplCache, name)
	promptMu.Unlock()
	return os.WriteFile(p, []byte(strings.TrimRight(body, "\n")+"\n"), 0o644)
}

func resetPrompt(name string) error {
	name = cleanPromptName(name)
	def, ok := defaultPrompts[name]
	if !ok {
		return os.Remove(promptPath(name)) // a custom prompt: reset = delete
	}
	return savePrompt(name, def)
}
