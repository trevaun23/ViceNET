package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Dashboard endpoints for the v1.2 framework pages (modelled on SkyrimNet's web UI).

var (
	busLogMu sync.Mutex
	busLog   []map[string]any
)

func logBus(e Event) {
	m := e.public()
	busLogMu.Lock()
	busLog = append(busLog, m)
	if len(busLog) > 400 {
		busLog = busLog[len(busLog)-400:]
	}
	busLogMu.Unlock()
}

func readBody(r *http.Request, v any) error { return readJSON(r, v) }

var safeFile = regexp.MustCompile(`^[A-Za-z0-9_\-. ]+\.yaml$`)

func ruleText(rules []EligibilityRule) []string {
	var out []string
	for _, r := range rules {
		if !r.Required {
			continue
		}
		var cs []string
		for _, c := range r.Conditions {
			args := []string{}
			for _, a := range c.Arguments {
				args = append(args, jString(a))
			}
			s := c.DecoratorName + "(" + strings.Join(args, ", ") + ")"
			if c.ComparisonOperator != "" {
				s += " " + c.ComparisonOperator
			}
			if c.ExpectedValue != nil {
				s += " " + jString(jValue(c.ExpectedValue))
			}
			cs = append(cs, s)
		}
		op := " AND "
		if strings.EqualFold(r.LogicalOperator, "OR") {
			op = " OR "
		}
		out = append(out, strings.Join(cs, op))
	}
	return out
}

func nearbyIDs(max int) []Ped {
	s := currentWorld()
	if s == nil {
		return nil
	}
	var l []Ped
	for _, p := range s.Peds {
		if p.Human && !p.Dead {
			l = append(l, p)
		}
	}
	sort.Slice(l, func(i, j int) bool { return s.distToPlayer(l[i]) < s.distToPlayer(l[j]) })
	if len(l) > max {
		l = l[:max]
	}
	return l
}

func previewData(npc, target string) (NPC, map[string]any) {
	s := currentWorld()
	n := npcSnapshot(npc)
	p, _ := s.ped(npc)
	items := strings.Join(n.Items, ", ")
	acts := eligibleFor(npc)
	c := C()
	data := map[string]any{
		"NpcID": npc, "Name": n.Name, "TargetName": npcName(target), "TargetID": target, "Bio": bioText(n), "Police": n.Police,
		"Combat": p.Combat, "PersistentMemories": persistentMemories(npc), "Items": items, "Cash": p.Cash, "Bucked": n.Bucked,
		"PlayerItems": strings.Join(c.PlayerItems, ", "), "World": worldContext(s), "Nearby": nearbyText(s, npc, 6),
		"Events": eventLines(recentEvents(npc, 6)), "Since": sinceLastSpoke(npc, 5), "Recalled": recallExplain(npc, "hey", 5, true),
		"Packages": packageText(npc), "Trigger": playerName() + " says to you: \"Hey, what's going on?\"", "Emotes": c.Emotes,
		"EmbeddedActions": c.EmbeddedActions, "Actions": actionListText(acts, npc), "ActionNames": actionNames(acts),
		"Knowledge": knowledgeFor(npc, "hey"),
	}
	scene, _ := sceneDescription()
	data["Scene"] = scene
	return n, data
}

func webV2(mux *http.ServeMux) {
	// ---- overview (SkyrimNet dashboard: screenshot, status, nearby, events, errors, recent requests)
	mux.HandleFunc("GET /api/fw/overview", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		var errs []map[string]any
		var recent []map[string]any
		calls := listCalls()
		for i := len(calls) - 1; i >= 0; i-- {
			k := calls[i]
			row := map[string]any{"id": k.ID, "time": k.Time.Format("15:04:05"), "role": k.Role, "kind": k.Kind, "model": k.Model, "ms": k.LatencyMS,
				"in": k.PromptTok, "out": k.OutTok, "cached": k.CachedTok, "who": k.Who, "error": k.Error, "response": truncate(k.Response, 140)}
			if k.Error != "" && len(errs) < 8 {
				errs = append(errs, row)
			}
			if len(recent) < 14 {
				recent = append(recent, row)
			}
		}
		logMu.Lock()
		for i := len(logTail) - 1; i >= 0 && len(errs) < 12; i-- {
			l := strings.ToLower(logTail[i])
			if strings.Contains(l, "error") || strings.Contains(l, "failed") {
				errs = append(errs, map[string]any{"time": logTail[i][:8], "role": "log", "error": logTail[i][9:]})
			}
		}
		logMu.Unlock()
		scene, at := sceneDescription()
		var evs []map[string]any
		for _, e := range recentEvents("", 12) {
			evs = append(evs, e.public())
		}
		ps := providerStats()
		var tokIn, tokOut, tokCached int
		var cost float64
		for _, p := range ps {
			tokIn += p.PromptTok
			tokOut += p.OutTok
			tokCached += p.CachedTok
			cost += p.Cost
		}
		ok(w, map[string]any{"state": stateView(), "nearby": nearbyView(), "events": evs, "errors": errs, "recent": recent,
			"omnisight": map[string]any{"text": scene, "age_s": int(time.Since(at).Seconds()), "has_image": !at.IsZero()},
			"packages":  packageList(""), "whisper": whisperStatus(), "memory": memoryStatus(),
			"counts": map[string]int{"actions": len(registeredActions()), "triggers": len(triggerList()), "decorators": len(decoratorList()), "schemas": len(schemaList()), "prompts": len(promptList())},
			"tokens": map[string]any{"in": tokIn, "out": tokOut, "cached": tokCached, "cost": cost}, "caching": c.PromptCaching, "mods": modsList(),
			"stt": c.STTProvider, "tts": c.TTSEngine})
	})

	// ---- prompts
	mux.HandleFunc("GET /api/fw/prompts", func(w http.ResponseWriter, r *http.Request) {
		type pv struct {
			PromptInfo
			Text    string `json:"text"`
			Default string `json:"default"`
		}
		out := []pv{}
		for _, p := range promptList() {
			out = append(out, pv{p, promptText(p.Name), defaultPrompts[p.Name]})
		}
		ok(w, out)
	})
	mux.HandleFunc("POST /api/fw/prompt", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Body string }
		if readBody(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if err := savePrompt(in.Name, in.Body); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/prompt/reset", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		_ = readBody(r, &in)
		if err := resetPrompt(in.Name); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]string{"body": promptText(in.Name)})
	})
	mux.HandleFunc("POST /api/fw/prompt/preview", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Body, NPC string }
		_ = readBody(r, &in)
		name := cleanPromptName(in.Name)
		if in.Body != "" {
			if _, err := parseTemplate(name, in.Body); err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
		npc := in.NPC
		if npc == "" {
			if l := nearbyIDs(1); len(l) > 0 {
				npc = l[0].ID
			}
		}
		if currentWorld() == nil || npc == "" {
			vars := map[string]any{"name": "Example NPC", "target_name": playerName(), "trigger": "(example)"}
			var out string
			var err error
			if in.Body != "" {
				out, err = renderString(name, in.Body, promptVars(vars))
			} else {
				out, err = renderPromptErr(name, vars)
			}
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			ok(w, map[string]any{"messages": []Msg{{Role: "user", Content: out}}, "note": "No NPC nearby: rendered with example values."})
			return
		}
		n, data := previewData(npc, "player")
		if in.Body != "" {
			out, err := renderString(name, in.Body, promptVars(data))
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			ok(w, map[string]any{"messages": []Msg{{Role: "user", Content: out}}, "npc": n.Name})
			return
		}
		if strings.HasPrefix(name, "dialogue") || strings.HasPrefix(name, "submodules/") || name == "setting" {
			ok(w, map[string]any{"messages": dialogueMessages(n, data), "npc": n.Name, "note": "The full dialogue request in SkyrimNet cache order ([cache] = cached prefix)."})
			return
		}
		out, err := renderPromptErr(name, data)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]any{"messages": []Msg{{Role: "user", Content: out}}, "npc": n.Name})
	})

	// ---- game assets
	mux.HandleFunc("GET /api/fw/assets", func(w http.ResponseWriter, r *http.Request) {
		var weathers []map[string]string
		for _, wt := range weatherTypes {
			weathers = append(weathers, map[string]string{"id": wt[0], "name": wt[1], "hash": fmt.Sprintf("%08X", joaat(wt[0]))})
		}
		var emotes []map[string]any
		for _, e := range emoteRows {
			g := ""
			if e.Group >= 0 && e.Group < len(emoteGroups) {
				g = emoteGroups[e.Group]
			}
			emotes = append(emotes, map[string]any{"hash": fmt.Sprintf("%08X", e.Hash), "group": g, "name": e.Name})
		}
		var groups []map[string]string
		for _, g := range groupNames {
			groups = append(groups, map[string]string{"name": g, "hash": fmt.Sprintf("%08X", joaat(g)), "meaning": groupText(g)})
		}
		var speech []map[string]string
		for k, v := range speechContexts {
			speech = append(speech, map[string]string{"name": k, "hash": fmt.Sprintf("%08X", joaat(k)), "meaning": v})
		}
		sort.Slice(speech, func(i, j int) bool { return speech[i]["name"] < speech[j]["name"] })
		var placesOut []map[string]any
		for _, p := range places {
			placesOut = append(placesOut, map[string]any{"region": p.Region, "district": p.District, "name": p.Name, "area": p.Area, "x": p.X, "y": p.Y})
		}
		ok(w, map[string]any{"weather": weathers, "emotes": emotes, "groups": groups, "speech_contexts": speech, "places": placesOut,
			"schemas": schemaList(), "decorators": decoratorList(), "scripts": scriptList(), "voices": voiceTable(),
			"vehicles":       vehicleAssets(),
			"clothing_count": len(clothingItems()), // (2.1.23) the list itself: GET /api/fw/clothing (Clothing tab)
			"package_behaviours": []map[string]string{
				{"name": "talk", "meaning": "stop, face the partner, follow them at talking distance (ViceNet_TalkPackage)"},
				{"name": "hold", "meaning": "stand still"}, {"name": "follow", "meaning": "follow the target"}, {"name": "none", "meaning": "bookkeeping only (prompts, decorators)"}},
			"actions": len(registeredActions())})
	})

	// ---- NPCs: nearby with metadata, one NPC in full
	mux.HandleFunc("GET /api/fw/npcs", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]any{}
		for _, p := range nearbyIDs(40) {
			m := actorInfo(p.ID)
			var el []string
			for _, a := range eligibleFor(p.ID) {
				el = append(el, a.Name)
			}
			m["eligible_actions"] = el
			m["package_list"] = packageList(p.ID)
			m["memories"] = memoryCount(p.ID)
			n := npcSnapshot(p.ID)
			sk, _ := referenceFor(n)
			m["voice_reference"] = sk
			m["lines"] = len(n.History)
			m["model"] = fmt.Sprintf("%08X", uint32(p.Model))
			delete(m, "__str__")
			out = append(out, m)
		}
		ok(w, map[string]any{"nearby": out, "known": len(allNPCs())})
	})
	mux.HandleFunc("GET /api/fw/npc", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		n := npcSnapshot(id)
		if n.Key == "" {
			// (1.23) by name (links from the Live Feed)
			for _, x := range allNPCs() {
				if strings.EqualFold(x.Name, id) {
					n, id = x, firstNonEmpty(x.UUID, x.Key)
					break
				}
			}
			n = npcSnapshot(id)
		}
		info := actorInfo(id)
		delete(info, "__str__")
		if n.Key == "" {
			fail(w, 404, "nobody with that id")
			return
		}
		if info["name"] == "someone" { // not in the world (or the game is off): the record still has the person
			info["name"], info["vnUuid"], info["pedType"], info["isValid"] = n.Name, n.UUID, n.PedType, false
		}
		type ae struct {
			Name     string         `json:"name"`
			Enabled  bool           `json:"enabled"`
			Eligible bool           `json:"eligible"`
			Detail   [][]CondResult `json:"detail"`
		}
		var acts []ae
		for _, a := range registeredActions() {
			pass, d := evalRules(a.File.EligibilityRules, id)
			acts = append(acts, ae{a.Name, actionEnabled(a.Name), pass, d})
		}
		sk, files := referenceFor(n)
		ok(w, map[string]any{"info": info, "record": n, "dynamic_bio_on": dynamicBioOn(n), "packages": packageList(id), "meta": metaOf(id), "memories": memoriesOf(id), "actions": acts,
			"voice": func() map[string]any {
				ev, src := effectiveVoice(n)
				v := map[string]any{"tts": ev, "tts_source": src, "stock": voiceFor(n), "reference": sk, "files": files, "game_voice": voiceHex(n), "speech_style": speechStyleOf(n)}
				if d, ok := designedFor(C().TTSEngine, n.Key); ok {
					v["designed"], v["designed_fit"] = d.VoiceID, d.Score
				}
				return v
			}(),
			"knowledge": knowledgeFor(id, strings.Repeat(" ", 1)+"keys glades money buck where")})
	})

	// ---- actions
	mux.HandleFunc("GET /api/fw/actions", func(w http.ResponseWriter, r *http.Request) {
		peds := nearbyIDs(25)
		type row struct {
			Name         string              `json:"name"`
			Category     string              `json:"category"`
			Description  string              `json:"description"`
			Effect       string              `json:"effect"`
			Params       string              `json:"params"`
			Enabled      bool                `json:"enabled"`
			Source       string              `json:"source"`
			File         string              `json:"file"`
			Executor     Executor            `json:"executor"`
			Rules        []string            `json:"rules"`
			Tags         []string            `json:"tags"`
			Priority     int                 `json:"priority"`
			Experimental bool                `json:"experimental"`
			Eligible     []map[string]string `json:"eligible_npcs"`
		}
		out := []row{}
		for _, a := range registeredActions() {
			rw := row{Name: a.Name, Category: a.Category, Description: a.Description, Effect: a.Effect, Params: a.Params, Enabled: actionEnabled(a.Name),
				Source: a.Source, File: a.FileName, Executor: a.File.Executor, Rules: ruleText(a.File.EligibilityRules), Tags: a.File.Tags,
				Priority: a.File.DefaultPriority, Experimental: a.Experimental || strings.HasPrefix(a.Source, "plugin:"), Eligible: []map[string]string{}}
			if len(rw.Rules) == 0 && a.When != "" {
				rw.Rules = []string{a.When} // (1.31) plugin actions: their own check, in words
			}
			for _, p := range peds {
				if actionEligibleNow(a, p.ID) {
					rw.Eligible = append(rw.Eligible, map[string]string{"id": p.ID, "name": npcName(p.ID)})
				}
			}
			out = append(out, rw)
		}
		regMu.RLock()
		errs := map[string]string{}
		for k, v := range actionErrs {
			errs[k] = v
		}
		regMu.RUnlock()
		c := C()
		var people []map[string]string
		for _, p := range peds {
			people = append(people, map[string]string{"id": p.ID, "name": npcName(p.ID)})
		}
		ok(w, map[string]any{"actions": out, "errors": errs, "enabled": c.ActionsEnabled, "embedded": c.EmbeddedActions, "nearby": people, "dir": actionsDir()})
	})
	mux.HandleFunc("POST /api/fw/actions/toggle", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name     string `json:"name"`
			Enabled  *bool  `json:"enabled"`
			All      *bool  `json:"all"`
			Embedded *bool  `json:"embedded"`
		}
		_ = readBody(r, &in)
		updateConfig(func(c *Config) {
			if in.Name != "" && in.Enabled != nil {
				c.Actions[in.Name] = ActionSetting{Enabled: *in.Enabled}
			}
			if in.All != nil {
				c.ActionsEnabled = *in.All
			}
			if in.Embedded != nil {
				c.EmbeddedActions = *in.Embedded
			}
		})
		ok(w, nil)
	})
	mux.HandleFunc("GET /api/fw/actions/yaml", func(w http.ResponseWriter, r *http.Request) {
		a := actionByName(r.URL.Query().Get("name"))
		if a == nil {
			fail(w, 404, "no such action")
			return
		}
		if a.FileName != "" {
			if b, err := os.ReadFile(filepath.Join(actionsDir(), a.FileName)); err == nil {
				ok(w, map[string]string{"file": a.FileName, "yaml": string(b)})
				return
			}
		}
		ok(w, map[string]string{"file": "", "yaml": yamlEncode(a.File)})
	})
	mux.HandleFunc("POST /api/fw/actions/save", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ File, YAML string }
		if readBody(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		var af ActionFile
		if err := yamlDecode(in.YAML, &af); err != nil {
			fail(w, 400, "YAML: "+err.Error())
			return
		}
		if af.Name == "" {
			fail(w, 400, "the action needs a name")
			return
		}
		if _, err := defFromFile(af, "file", ""); err != nil {
			fail(w, 400, err.Error())
			return
		}
		if in.File == "" {
			in.File = af.Name + ".yaml"
		}
		if !safeFile.MatchString(in.File) {
			fail(w, 400, "bad file name")
			return
		}
		if err := os.WriteFile(filepath.Join(actionsDir(), in.File), []byte(in.YAML), 0o644); err != nil {
			fail(w, 500, err.Error())
			return
		}
		reloadActions()
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/actions/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ File string }
		_ = readBody(r, &in)
		if !safeFile.MatchString(in.File) {
			fail(w, 400, "bad file name")
			return
		}
		_ = os.Remove(filepath.Join(actionsDir(), in.File))
		loadActions() // a built-in comes back as its default
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/actions/reload", func(w http.ResponseWriter, r *http.Request) { reloadActions(); ok(w, nil) })
	mux.HandleFunc("POST /api/fw/actions/check", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, NPC string }
		_ = readBody(r, &in)
		a := actionByName(in.Name)
		if a == nil {
			fail(w, 404, "no such action")
			return
		}
		pass, d := evalRules(a.File.EligibilityRules, in.NPC)
		ok(w, map[string]any{"eligible": pass, "detail": d, "rules": ruleText(a.File.EligibilityRules)})
	})
	mux.HandleFunc("POST /api/fw/actions/run", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name, NPC string
			Params    map[string]string
		}
		_ = readBody(r, &in)
		s := currentWorld()
		if s == nil {
			fail(w, 409, "the game isn't connected")
			return
		}
		if in.Params == nil {
			in.Params = map[string]string{}
		}
		in.Params["_forced"] = "1" // (2.0.74) you ran it from the dashboard: the AI's conversation checks don't apply
		n := npcSnapshot(in.NPC)
		if n.Key == "" && in.NPC != "" { // (2.1.28) a name typed on a mod's page
			for _, x := range personas() {
				if strings.EqualFold(x.Name, in.NPC) || strings.EqualFold(x.First, in.NPC) {
					n = x
					break
				}
			}
		}
		if n.Key == "" && in.NPC == "" { // nobody named: the closest person to the player
			best := 1e9
			for _, p := range s.Peds {
				if p.Human && !p.Dead {
					if d := s.distToPlayer(p); d < best {
						best, n = d, npcSnapshot(p.ID)
					}
				}
			}
		}
		if n.Key == "" {
			fail(w, 404, "no such NPC")
			return
		}
		if in.Params == nil {
			in.Params = map[string]string{}
		}
		in.Params["_byuser"] = "1" // (2.2.28) you ran it from the dashboard: no words needed to quit
		runAction(s, n, in.Name, in.Params)
		ok(w, nil)
	})

	// ---- triggers
	mux.HandleFunc("GET /api/fw/triggers", func(w http.ResponseWriter, r *http.Request) {
		trigMu.Lock()
		errs := map[string]string{}
		for k, v := range trigErrs {
			errs[k] = v
		}
		trigMu.Unlock()
		ok(w, map[string]any{"triggers": triggerList(), "fires": triggerFires(), "errors": errs, "enabled": C().TriggersEnabled, "dir": triggersDir(),
			"response_types": []string{"direct_narration", "npc_dialogue", "player_thought", "player_dialogue", "npc_thought", "persistent_generic", "diary_entry", "dynamic_bio_update", "short_lived_event", "notification"},
			"audiences":      []string{"player", "originator", "target", "originator_or_target", "nearby_npcs", "everyone", "followers", "named"}})
	})
	mux.HandleFunc("POST /api/fw/triggers/toggle", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name    string `json:"name"`
			Enabled *bool  `json:"enabled"`
			All     *bool  `json:"all"`
		}
		_ = readBody(r, &in)
		updateConfig(func(c *Config) {
			if in.Name != "" && in.Enabled != nil {
				c.TriggerStates[in.Name] = *in.Enabled
			}
			if in.All != nil {
				c.TriggersEnabled = *in.All
			}
		})
		ok(w, nil)
	})
	mux.HandleFunc("GET /api/fw/triggers/yaml", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		for _, t := range triggerList() {
			if t.Name == name && t.FileName != "" {
				b, _ := os.ReadFile(filepath.Join(triggersDir(), t.FileName))
				ok(w, map[string]string{"file": t.FileName, "yaml": string(b)})
				return
			}
		}
		fail(w, 404, "no trigger file with that name")
	})
	mux.HandleFunc("POST /api/fw/triggers/save", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ File, YAML string }
		_ = readBody(r, &in)
		t, err := parseTrigger(in.YAML)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if in.File == "" {
			in.File = t.Name + ".yaml"
		}
		if !safeFile.MatchString(in.File) {
			fail(w, 400, "bad file name")
			return
		}
		if err := os.WriteFile(filepath.Join(triggersDir(), in.File), []byte(in.YAML), 0o644); err != nil {
			fail(w, 500, err.Error())
			return
		}
		reloadTriggers()
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/triggers/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ File string }
		_ = readBody(r, &in)
		if !safeFile.MatchString(in.File) {
			fail(w, 400, "bad file name")
			return
		}
		_ = os.Remove(filepath.Join(triggersDir(), in.File))
		reloadTriggers()
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/triggers/reload", func(w http.ResponseWriter, r *http.Request) { reloadTriggers(); ok(w, nil) })
	mux.HandleFunc("POST /api/fw/triggers/test", func(w http.ResponseWriter, r *http.Request) {
		// fire a test event: {eventType, data, originator, target}
		var in struct {
			EventType  string         `json:"eventType"`
			Data       map[string]any `json:"data"`
			Originator string         `json:"originator"`
			Target     string         `json:"target"`
			Text       string         `json:"text"`
		}
		_ = readBody(r, &in)
		if getSchema(in.EventType) == nil {
			fail(w, 400, "unknown event type")
			return
		}
		e := emitEvent(in.EventType, in.Data, in.Originator, in.Target, EmitOpts{Text: in.Text, Source: "dashboard test"})
		ok(w, map[string]any{"id": e.ID, "text": e.Text})
	})

	// ---- the event bus log
	mux.HandleFunc("GET /api/fw/bus", func(w http.ResponseWriter, r *http.Request) {
		busLogMu.Lock()
		out := make([]map[string]any, len(busLog))
		copy(out, busLog)
		busLogMu.Unlock()
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		ok(w, out)
	})

	// ---- decorators
	mux.HandleFunc("POST /api/fw/decorators/test", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Template, NPC string }
		_ = readBody(r, &in)
		vars := map[string]any{"player": playerInfo()}
		if in.NPC != "" {
			vars["npc"] = actorInfo(in.NPC)
		} else if l := nearbyIDs(1); len(l) > 0 {
			vars["npc"] = actorInfo(l[0].ID)
		}
		out, err := renderString("test", in.Template, vars)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]string{"text": out})
	})

	// ---- packages
	mux.HandleFunc("GET /api/fw/packages", func(w http.ResponseWriter, r *http.Request) {
		type pv struct {
			Package
			Left string `json:"left"`
		}
		out := []pv{}
		for _, p := range packageList("") {
			out = append(out, pv{p, describePackageAge(p)})
		}
		ok(w, out)
	})
	mux.HandleFunc("POST /api/fw/packages/add", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Actor, Name, Behaviour string
			Seconds                float64
			Priority               int
		}
		_ = readBody(r, &in)
		if registerPackage(in.Actor, in.Name, in.Priority, 0, false, firstNonEmpty(in.Behaviour, "none"), "player", "dashboard") == nil {
			fail(w, 400, "packages are for NPCs")
			return
		}
		if in.Seconds > 0 {
			scheduleRemoval(in.Actor, in.Name, time.Duration(in.Seconds*float64(time.Second)))
		}
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/packages/remove", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Actor, Name string }
		_ = readBody(r, &in)
		ok(w, map[string]bool{"removed": unregisterPackage(in.Actor, in.Name)})
	})

	// ---- memory
	mux.HandleFunc("GET /api/fw/memory", func(w http.ResponseWriter, r *http.Request) {
		counts := allMemoryCounts()
		var rows []map[string]any
		for k, n := range counts {
			rows = append(rows, map[string]any{"key": k, "name": npcSnapshot(k).Name, "count": n})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i]["count"].(int) > rows[j]["count"].(int) })
		ok(w, map[string]any{"status": memoryStatus(), "npcs": rows, "knowledge": knowledgeList(), "settings": map[string]any{
			"weights": C().MemWeights, "max_recall": C().MemoryMaxRecall}})
	})
	mux.HandleFunc("GET /api/fw/memory/npc", func(w http.ResponseWriter, r *http.Request) { ok(w, memoriesOf(r.URL.Query().Get("id"))) })
	mux.HandleFunc("POST /api/fw/memory/search", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Query string }
		_ = readBody(r, &in)
		ok(w, recallExplain(in.ID, in.Query, 10, true))
	})
	mux.HandleFunc("POST /api/fw/memory/add", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID, Content, Emotion string
			Importance           float64
		}
		_ = readBody(r, &in)
		if storeMemory(in.ID, in.Content, MemoryOpts{Importance: in.Importance, Emotion: in.Emotion, Source: "manual"}) == nil {
			fail(w, 400, "unknown NPC or empty memory")
			return
		}
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/memory/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID int64 }
		_ = readBody(r, &in)
		ok(w, map[string]bool{"deleted": deleteMemory(in.ID)})
	})
	mux.HandleFunc("POST /api/fw/memory/flush", func(w http.ResponseWriter, r *http.Request) { closeSegments(true); ok(w, nil) })
	mux.HandleFunc("GET /api/fw/scene/items", func(w http.ResponseWriter, r *http.Request) { ok(w, sceneInventoryStatus()) })
	mux.HandleFunc("POST /api/fw/knowledge/restore", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reset bool `json:"reset"`
		}
		_ = readBody(r, &in)
		ok(w, map[string]int{"restored": restoreKnowledgeDefaults(in.Reset)})
	})
	mux.HandleFunc("GET /api/fw/lore", func(w http.ResponseWriter, r *http.Request) { ok(w, loreStatusInfo()) })
	mux.HandleFunc("POST /api/fw/lore/reload", func(w http.ResponseWriter, r *http.Request) {
		ok(w, map[string]any{"records": reloadLore()})
	})
	mux.HandleFunc("GET /api/fw/knowledge/why", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		ok(w, map[string]any{"entries": knowledgeWhy(id, r.URL.Query().Get("context")), "texts": knowledgeFor(id, r.URL.Query().Get("context"))})
	})
	mux.HandleFunc("POST /api/fw/knowledge", func(w http.ResponseWriter, r *http.Request) {
		var in []*Knowledge
		if readBody(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		if err := saveKnowledge(in); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})

	// ---- whisper
	mux.HandleFunc("GET /api/fw/whisper", func(w http.ResponseWriter, r *http.Request) { ok(w, whisperStatus()) })
	mux.HandleFunc("POST /api/fw/whisper/install", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model string `json:"model"`
			GPU   bool   `json:"gpu"`
		}
		_ = readBody(r, &in)
		if err := installWhisper(in.Model, in.GPU); err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/whisper/start", func(w http.ResponseWriter, r *http.Request) {
		whMu.Lock()
		whFails = 0
		whMu.Unlock()
		stopWhisper()
		if err := startWhisper(); err != nil {
			fail(w, 500, err.Error())
			return
		}
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/whisper/uninstall", func(w http.ResponseWriter, r *http.Request) { // (2.2.51)
		n, err := uninstallWhisper()
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"freed_mb": n / 1048576})
	})
	mux.HandleFunc("POST /api/fw/whisper/stop", func(w http.ResponseWriter, r *http.Request) {
		updateConfig(func(c *Config) { c.WhisperAutoStart = false })
		stopWhisper()
		ok(w, nil)
	})

	// ---- voice samples & cloning
	mux.HandleFunc("GET /api/fw/voice-samples", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		ok(w, map[string]any{"rows": voiceSampleTable(), "harvest": harvestStatus(), "engine": c.TTSEngine, "cloning": c.VoiceCloning, "dir": voicesDir()})
	})
	mux.HandleFunc("POST /api/fw/voice-samples/upload", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("key")
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 30<<20))
		if err != nil {
			fail(w, 400, "too big (30 MB max)")
			return
		}
		if _, err := parseWAV(b); err != nil {
			fail(w, 400, "needs a 16-bit PCM WAV: "+err.Error())
			return
		}
		var p string
		switch {
		case strings.HasPrefix(key, "game:"):
			h := strings.ToUpper(strings.TrimPrefix(key, "game:"))
			if !regexp.MustCompile(`^[0-9A-F]{8}$`).MatchString(h) {
				fail(w, 400, "bad voice hash")
				return
			}
			p = filepath.Join(voicesDir(), "game", h, fmt.Sprintf("upload-%d.wav", time.Now().UnixMilli()))
		case strings.HasPrefix(key, "npc:"):
			p = filepath.Join(voicesDir(), "npc", npcFileKey(strings.TrimPrefix(key, "npc:"))+".wav")
		default:
			fail(w, 400, "key must be game:<HASH> or npc:<key>")
			return
		}
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			fail(w, 500, err.Error())
			return
		}
		ok(w, map[string]string{"file": filepath.Base(p)})
	})
	mux.HandleFunc("GET /api/fw/voice-samples/file", func(w http.ResponseWriter, r *http.Request) {
		key, file := r.URL.Query().Get("key"), filepath.Base(r.URL.Query().Get("file"))
		var p string
		if strings.HasPrefix(key, "game:") {
			p = filepath.Join(voicesDir(), "game", filepath.Base(strings.TrimPrefix(key, "game:")), file)
		} else {
			p = filepath.Join(voicesDir(), "npc", file)
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeFile(w, r, p)
	})
	mux.HandleFunc("POST /api/fw/voice-samples/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Key, File string }
		_ = readBody(r, &in)
		var p string
		if strings.HasPrefix(in.Key, "game:") {
			p = filepath.Join(voicesDir(), "game", filepath.Base(strings.TrimPrefix(in.Key, "game:")), filepath.Base(in.File))
		} else {
			p = filepath.Join(voicesDir(), "npc", filepath.Base(in.File))
		}
		_ = os.Remove(p)
		ok(w, nil)
	})
	registerBulkClone(mux)
	registerEmbedding(mux)
	registerEmoteFixes(mux)
	pluginAPI(mux)
	metaAPI(mux) // (2.0.13)
	// Clone now: (re)clone one reference voice on Inworld / ElevenLabs.
	mux.HandleFunc("POST /api/fw/voice-samples/clone", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Provider, Key string }
		_ = readBody(r, &in)
		if in.Provider == "" {
			in.Provider = C().TTSEngine
		}
		if in.Provider != "inworld" && in.Provider != "elevenlabs" {
			fail(w, 400, "pick Inworld or ElevenLabs as the voice engine first")
			return
		}
		var files []string
		if strings.HasPrefix(in.Key, "game:") {
			files = sampleFiles(strings.TrimPrefix(in.Key, "game:"))
		} else if strings.HasPrefix(in.Key, "npc:") {
			p := filepath.Join(voicesDir(), "npc", npcFileKey(strings.TrimPrefix(in.Key, "npc:"))+".wav")
			if _, err := os.Stat(p); err == nil {
				files = []string{p}
			}
		}
		if len(files) == 0 {
			fail(w, 400, "no recording for "+in.Key+" yet")
			return
		}
		forgetClone(in.Provider, in.Key)
		var id string
		err := manually(func() error { var e error; id, e = cloneFor(in.Provider, in.Key, files, in.Key); return e })
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		ok(w, map[string]any{"voice_id": id})
	})
	mux.HandleFunc("POST /api/fw/voice-samples/forget-clone", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Provider, Key string }
		_ = readBody(r, &in)
		k := in.Key
		if strings.HasPrefix(k, "npc:pc_") {
			k = "npc:pc:" + strings.TrimPrefix(k, "npc:pc_")
		}
		forgetClone(in.Provider, k)
		ok(w, nil)
	})

	// ---- API reference (the same text as API.md)
	mux.HandleFunc("GET /api/fw/apidoc", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = io.WriteString(w, apiDoc)
	})
}

func modsList() []ModInfo {
	modMu.Lock()
	defer modMu.Unlock()
	out := []ModInfo{}
	for _, m := range mods {
		out = append(out, *m)
	}
	return out
}

var _ = json.Marshal
