package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Plugin metadata on NPCs (2.0.13). A plugin (built in, or a mod talking to the API) defines its own fields
// ("drunk.drunkness") and reads/writes them per NPC. Each field says:
//   - its type (number / bool / text), default, and range for numbers;
//   - min_lines: only NPCs who've said at least this many lines get it; a person who talks and lacks it gets
//     the default then (so it starts with whoever's actually in a conversation);
//   - clear_on_leave: on people ViceNet doesn't keep (not persistent), the value is deleted once they leave the
//     area (the game despawns them anyway);
//   - prompt: whether it's shown in their prompt by the plugin's own context (plugins decide how).
// Values live on the NPC record (NPC.Meta, "plugin.key" -> value) and are saved with it.
//
// HTTP:
//   GET  /api/fw/meta/defs                         every defined field
//   POST /api/fw/meta/define   {plugin,key,type,default,min,max,min_lines,clear_on_leave,description}
//   GET  /api/fw/npc/meta?id=<npc>                 that NPC's values (with each field's default filled in)
//   POST /api/fw/npc/meta      {id, plugin, key, value}   (value null / "delete": true removes it)
// Template decorator: get_meta(npc.UUID, "drunk.drunkness")

type MetaDef struct {
	Plugin       string  `json:"plugin"`
	Key          string  `json:"key"`
	Type         string  `json:"type"` // number | bool | text
	Default      any     `json:"default"`
	Min          float64 `json:"min,omitempty"`
	Max          float64 `json:"max,omitempty"`
	MinLines     int     `json:"min_lines,omitempty"`
	ClearOnLeave bool    `json:"clear_on_leave,omitempty"`
	Description  string  `json:"description,omitempty"`
	// Init (2.0.34): the first value for this person, in place of Default (called under the NPC lock: no locking)
	Init func(n NPC) any `json:"-"`
}

func (d MetaDef) full() string { return d.Plugin + "." + d.Key }

var (
	metaMu   sync.Mutex
	metaDefs = map[string]MetaDef{}
)

// metaDefine: a plugin's field (redefining replaces it).
func metaDefine(d MetaDef) error {
	d.Plugin, d.Key = strings.TrimSpace(strings.ToLower(d.Plugin)), strings.TrimSpace(d.Key)
	if d.Plugin == "" || d.Key == "" || strings.ContainsAny(d.Plugin+d.Key, ". ") {
		return fmt.Errorf("plugin and key are needed, without dots or spaces")
	}
	switch d.Type {
	case "number", "bool", "text":
	case "":
		d.Type = "number"
	default:
		return fmt.Errorf("type is number, bool or text")
	}
	if d.Type == "number" && d.Max != 0 && d.Max < d.Min {
		return fmt.Errorf("max is below min")
	}
	metaMu.Lock()
	metaDefs[d.full()] = d
	metaMu.Unlock()
	return nil
}

func metaDefOf(full string) (MetaDef, bool) {
	metaMu.Lock()
	defer metaMu.Unlock()
	d, ok := metaDefs[full]
	return d, ok
}

// metaClean: a value made to fit its field.
func metaClean(d MetaDef, v any) (any, error) {
	switch d.Type {
	case "number":
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case int:
			f = float64(x)
		case string:
			if _, err := fmt.Sscanf(strings.TrimSpace(x), "%g", &f); err != nil {
				return nil, fmt.Errorf("%s is a number", d.full())
			}
		case bool:
			if x {
				f = 1
			}
		default:
			return nil, fmt.Errorf("%s is a number", d.full())
		}
		if d.Max != 0 || d.Min != 0 {
			f = math.Max(d.Min, math.Min(d.Max, f))
		}
		return math.Round(f*100) / 100, nil
	case "bool":
		switch x := v.(type) {
		case bool:
			return x, nil
		case string:
			return x == "true" || x == "1" || x == "yes", nil
		case float64:
			return x != 0, nil
		}
		return nil, fmt.Errorf("%s is true or false", d.full())
	}
	return fmt.Sprint(v), nil
}

// metaGet: the value (or the field's default; ok=false when the NPC doesn't have it set).
func metaGet(id, full string) (any, bool) {
	d, _ := metaDefOf(full)
	n := npcSnapshot(id)
	if v, ok := n.Meta[full]; ok {
		return v, true
	}
	return d.Default, false
}

func metaNum(id, full string) float64 {
	v, _ := metaGet(id, full)
	f, _ := v.(float64)
	return f
}

// metaSet: sets a value (nil deletes it). Checks min_lines unless force.
func metaSet(id, full string, v any, force bool) (any, error) {
	d, ok := metaDefOf(full)
	if !ok {
		return nil, fmt.Errorf("no field %s (define it first)", full)
	}
	n := npcSnapshot(id)
	if n.Key == "" {
		return nil, fmt.Errorf("no NPC %s", id)
	}
	if v == nil {
		withNPC(n.Key, func(x *NPC) { delete(x.Meta, full) })
		return nil, nil
	}
	if !force && d.MinLines > 0 && n.Spoken < d.MinLines {
		return nil, fmt.Errorf("%s hasn't said %d line(s) yet", n.Name, d.MinLines)
	}
	cv, err := metaClean(d, v)
	if err != nil {
		return nil, err
	}
	withNPC(n.Key, func(x *NPC) {
		if x.Meta == nil {
			x.Meta = map[string]any{}
		}
		x.Meta[full] = cv
	})
	return cv, nil
}

// metaEnsure: someone who's talking gets every field they qualify for but lack, at its default.
func metaEnsure(id string) {
	metaMu.Lock()
	defs := make([]MetaDef, 0, len(metaDefs))
	for _, d := range metaDefs {
		defs = append(defs, d)
	}
	metaMu.Unlock()
	if len(defs) == 0 {
		return
	}
	withNPC(id, func(x *NPC) {
		for _, d := range defs {
			if !pluginEnabled(d.Plugin) && pluginByID(d.Plugin) != nil {
				continue
			}
			if x.Spoken < d.MinLines || d.Default == nil {
				continue
			}
			if _, ok := x.Meta[d.full()]; !ok {
				if x.Meta == nil {
					x.Meta = map[string]any{}
				}
				if d.Init != nil {
					x.Meta[d.full()] = d.Init(*x)
				} else {
					x.Meta[d.full()] = d.Default
				}
			}
		}
	})
}

// metaSweep: clear_on_leave fields of people ViceNet doesn't keep, once they're gone from the area.
func metaSweep() {
	s := currentWorld()
	if s == nil {
		return
	}
	here := map[string]bool{}
	for _, p := range s.Peds {
		if !p.Dead {
			here[p.ID] = true
		}
	}
	metaMu.Lock()
	clear := map[string]bool{}
	for k, d := range metaDefs {
		if d.ClearOnLeave {
			clear[k] = true
		}
	}
	metaMu.Unlock()
	if len(clear) == 0 {
		return
	}
	npcMu.Lock()
	n := 0
	for _, x := range npcs {
		if len(x.Meta) == 0 || x.VNID != "" || x.Persistent || (x.ID != "" && here[x.ID]) {
			continue
		}
		for k := range x.Meta {
			if clear[k] {
				delete(x.Meta, k)
				n++
			}
		}
	}
	npcMu.Unlock()
	if n > 0 {
		docWrite("meta", fmt.Sprintf("cleared %d plugin value(s) of people who left the area", n))
	}
}

func runMetaSweep() {
	for range time.Tick(5 * time.Second) {
		func() {
			defer func() { recover() }()
			metaSweep()
		}()
	}
}

// metaOf: an NPC's fields for the dashboard, defaults filled in.
func metaOf(id string) []map[string]any {
	n := npcSnapshot(id)
	metaMu.Lock()
	defs := make([]MetaDef, 0, len(metaDefs))
	for _, d := range metaDefs {
		defs = append(defs, d)
	}
	metaMu.Unlock()
	sort.Slice(defs, func(i, j int) bool { return defs[i].full() < defs[j].full() })
	var out []map[string]any
	seen := map[string]bool{}
	for _, d := range defs {
		v, set := n.Meta[d.full()]
		if !set {
			v = d.Default
		}
		seen[d.full()] = true
		out = append(out, map[string]any{"field": d.full(), "plugin": d.Plugin, "key": d.Key, "type": d.Type, "value": v, "set": set,
			"min": d.Min, "max": d.Max, "description": d.Description, "min_lines": d.MinLines, "clear_on_leave": d.ClearOnLeave})
	}
	for k, v := range n.Meta {
		if !seen[k] {
			out = append(out, map[string]any{"field": k, "value": v, "set": true, "description": "(no field defined for it now)"})
		}
	}
	return out
}

func metaAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/meta/defs", func(w http.ResponseWriter, r *http.Request) {
		metaMu.Lock()
		out := []MetaDef{}
		for _, d := range metaDefs {
			out = append(out, d)
		}
		metaMu.Unlock()
		sort.Slice(out, func(i, j int) bool { return out[i].full() < out[j].full() })
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/fw/meta/define", func(w http.ResponseWriter, r *http.Request) {
		var d MetaDef
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		if err := metaDefine(d); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, map[string]any{"ok": true, "field": d.Plugin + "." + d.Key})
	})
	mux.HandleFunc("GET /api/fw/npc/meta", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		if npcSnapshot(id).Key == "" {
			fail(w, 404, "no such NPC")
			return
		}
		writeJSON(w, metaOf(id))
	})
	mux.HandleFunc("POST /api/fw/npc/meta", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID     string `json:"id"`
			Plugin string `json:"plugin"`
			Key    string `json:"key"`
			Field  string `json:"field"`
			Value  any    `json:"value"`
			Delete bool   `json:"delete"`
			Force  bool   `json:"force"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(w, 400, "bad JSON")
			return
		}
		full := in.Field
		if full == "" {
			full = strings.ToLower(in.Plugin) + "." + in.Key
		}
		v := in.Value
		if in.Delete {
			v = nil
		}
		got, err := metaSet(in.ID, full, v, in.Force)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if hook := metaHooks[full]; hook != nil {
			hook(in.ID)
		}
		writeJSON(w, map[string]any{"ok": true, "field": full, "value": got})
	})
}

// metaHooks: plugins react to a value changed from outside (the dashboard or a mod).
var metaHooks = map[string]func(id string){}

func init() {
	deco("NPC", "get_meta", "actor, field", "any", "(2.0.13) A plugin's value on this NPC (\"drunk.drunkness\"), or the field's default.", `{{ get_meta(npc.UUID, "drunk.drunkness") }}`, func(a []any) (any, error) {
		if len(a) < 2 {
			return nil, fmt.Errorf("get_meta(actor, field)")
		}
		v, _ := metaGet(fmt.Sprint(a[0]), fmt.Sprint(a[1]))
		return v, nil
	})
}
