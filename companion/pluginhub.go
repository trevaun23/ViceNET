package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Plugin Hub (1.13): optional packs built on ViceNet's framework (actions in the action registry, events on the bus,
// speech turns, the decision model, prompt context). All off by default; each has its own settings page.
//   agency  companions bring up things on their own (after AgencyEngine for SkyrimNet)
//   intel   NPCs carry out errands in the world: go somewhere, fetch someone, deliver a message, a Director
//           that starts small stories (after IntelEngine)
//   sever   an action pack: debts and tabs, extortion, payments, brawls, follower rapport, needs (after SeverActions)
// Only what GTA VI can actually do is included.

type PluginSetting struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Help    string   `json:"help,omitempty"`
	Type    string   `json:"type"` // bool | number | text | select | textarea
	Default any      `json:"default"`
	Min     float64  `json:"min,omitempty"`
	Max     float64  `json:"max,omitempty"`
	Step    float64  `json:"step,omitempty"`
	Options []string `json:"options,omitempty"`
}

type Plugin struct {
	ID, Name, Inspired, Description string
	Settings                        []PluginSetting
	Actions                         func() []*ActionDef
	Tick                            func(p *Plugin)                     // every second while enabled
	Context                         func(p *Plugin, id string) []string // lines for an NPC's prompt
	Status                          func(p *Plugin) map[string]any
	Command                         func(p *Plugin, cmd string, args map[string]string) (any, error)
}

type PluginState struct {
	Enabled  bool           `json:"enabled"`
	Settings map[string]any `json:"settings"`
}

var (
	pluginsMu sync.Mutex
	plugins   []*Plugin
	pluginOn  = map[string]bool{} // actions currently registered
)

func registerPlugin(p *Plugin) { plugins = append(plugins, p) }

func pluginByID(id string) *Plugin {
	for _, p := range plugins {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func pluginEnabled(id string) bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg.Plugins[id].Enabled
}

// setting: a plugin's setting value (or its default).
func (p *Plugin) num(key string) float64 {
	v := p.val(key)
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case bool:
		if x {
			return 1
		}
	}
	return 0
}
func (p *Plugin) on(key string) bool    { b, _ := p.val(key).(bool); return b }
func (p *Plugin) str(key string) string { s, _ := p.val(key).(string); return s }
func (p *Plugin) val(key string) any {
	cfgMu.RLock()
	st := cfg.Plugins[p.ID]
	cfgMu.RUnlock()
	if v, ok := st.Settings[key]; ok {
		return v
	}
	for _, s := range p.Settings {
		if s.Key == key {
			return s.Default
		}
	}
	return nil
}

// runPlugins: registers/unregisters each plugin's actions as it's switched on/off, and ticks the enabled ones.
func runPlugins() {
	t := time.NewTicker(time.Second)
	for range t.C {
		for _, p := range plugins {
			en := pluginEnabled(p.ID)
			pluginsMu.Lock()
			was := pluginOn[p.ID]
			pluginOn[p.ID] = en
			pluginsMu.Unlock()
			if en && !was {
				pluginActions(p, true)
				publish("system", "", "Plugin on: "+p.Name, nil)
			} else if !en && was {
				pluginActions(p, false)
				publish("system", "", "Plugin off: "+p.Name, nil)
			}
			if en && p.Tick != nil && gameActive() {
				func() {
					defer func() {
						if e := recover(); e != nil {
							logf("plugin %s: %v", p.ID, e)
						}
					}()
					p.Tick(p)
				}()
			}
		}
	}
}

func pluginActions(p *Plugin, on bool) {
	if p.Actions == nil {
		return
	}
	for _, a := range p.Actions() {
		if on {
			a.Source = "plugin:" + p.ID
			if a.Category == "" {
				a.Category = p.Name
			}
			a.File.Name, a.File.Description, a.File.Enabled = a.Name, a.Description, true
			regMu.Lock()
			registry[strings.ToLower(a.Name)] = a
			regMu.Unlock()
			updateConfig(func(c *Config) {
				if _, ok := c.Actions[a.Name]; !ok {
					c.Actions[a.Name] = ActionSetting{Enabled: true}
				}
			})
		} else {
			regMu.Lock()
			if d := registry[strings.ToLower(a.Name)]; d != nil && d.Source == "plugin:"+p.ID {
				delete(registry, strings.ToLower(a.Name))
			}
			regMu.Unlock()
		}
	}
}

// pluginContextFor: what enabled plugins add to an NPC's prompt (tasks, debts, what's on their mind...).
func pluginContextFor(id string) []string {
	var out []string
	for _, p := range plugins {
		if p.Context != nil && pluginEnabled(p.ID) {
			out = append(out, p.Context(p, id)...)
		}
	}
	return out
}

func pluginAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/worldevents", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, d := range worldEventCatalog {
			out = append(out, map[string]any{"id": d.ID, "name": d.Name, "description": d.Description, "importance": d.Importance, "narrate": d.Narrate})
		}
		ok(w, out)
	})
	mux.HandleFunc("GET /api/fw/plugins", func(w http.ResponseWriter, r *http.Request) {
		var out []map[string]any
		for _, p := range plugins {
			cfgMu.RLock()
			st := cfg.Plugins[p.ID]
			cfgMu.RUnlock()
			vals := map[string]any{}
			for _, s := range p.Settings {
				vals[s.Key] = p.val(s.Key)
			}
			var acts []map[string]string
			if p.Actions != nil {
				for _, a := range p.Actions() {
					acts = append(acts, map[string]string{"name": a.Name, "description": a.Description, "params": a.Params, "when": a.When})
				}
			}
			var status map[string]any
			if st.Enabled && p.Status != nil {
				status = p.Status(p)
			}
			out = append(out, map[string]any{"id": p.ID, "name": p.Name, "inspired": p.Inspired, "description": p.Description,
				"enabled": st.Enabled, "settings": p.Settings, "values": vals, "actions": acts, "status": status, "experimental": true})
		}
		ok(w, out)
	})
	mux.HandleFunc("POST /api/fw/plugins/{id}", func(w http.ResponseWriter, r *http.Request) {
		p := pluginByID(r.PathValue("id"))
		if p == nil {
			fail(w, 404, "no such plugin")
			return
		}
		var in struct {
			Enabled  *bool          `json:"enabled"`
			Settings map[string]any `json:"settings"`
		}
		if readBody(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		updateConfig(func(c *Config) {
			if c.Plugins == nil {
				c.Plugins = map[string]PluginState{}
			}
			st := c.Plugins[p.ID]
			if in.Enabled != nil {
				st.Enabled = *in.Enabled
			}
			if st.Settings == nil {
				st.Settings = map[string]any{}
			}
			for k, v := range in.Settings {
				st.Settings[k] = v
			}
			c.Plugins[p.ID] = st
		})
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/plugins/{id}/run", func(w http.ResponseWriter, r *http.Request) {
		p := pluginByID(r.PathValue("id"))
		if p == nil || p.Command == nil {
			fail(w, 404, "no such plugin command")
			return
		}
		if !pluginEnabled(p.ID) {
			fail(w, 409, p.Name+" is off")
			return
		}
		var in struct {
			Cmd  string            `json:"cmd"`
			Args map[string]string `json:"args"`
		}
		_ = readBody(r, &in)
		res, err := p.Command(p, in.Cmd, in.Args)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, res)
	})
}

// ---------------------------------------------------------------- small helpers for plugins

func pluginNPCsNear(maxD float64, filter func(p Ped) bool) []Ped {
	s := currentWorld()
	if s == nil {
		return nil
	}
	var out []Ped
	for _, p := range s.Peds {
		if p.Dead || !p.Human || p.Prot || s.distToPlayer(p) > maxD {
			continue
		}
		if filter == nil || filter(p) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return s.distToPlayer(out[i]) < s.distToPlayer(out[j]) })
	return out
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }

var _ = fmt.Sprintf
