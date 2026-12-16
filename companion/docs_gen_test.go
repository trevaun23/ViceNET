package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestDocsGenerate (1.31) builds docs/ACTIONS.md and docs/TRIGGERS.md from the code itself, so they never drift
// from what ViceNet really does. Normally it only checks that they can be built; with VN_DOCS=<dir> (build.sh)
// it writes them there.
func TestDocsGenerate(t *testing.T) {
	acts, trig := genActionsDoc(), genTriggersDoc()
	if !strings.Contains(acts, "| `FollowPlayer`") || !strings.Contains(acts, "PlanMeetup") || !strings.Contains(trig, "`npc_dialogue`") {
		t.Fatal("docs incomplete")
	}
	if dir := os.Getenv("VN_DOCS"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if err := os.WriteFile(filepath.Join(dir, "ACTIONS.md"), []byte(acts), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "TRIGGERS.md"), []byte(trig), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func mdCell(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ")
	return strings.ReplaceAll(s, "|", "\\|")
}

func genActionsDoc() string {
	var b strings.Builder
	b.WriteString("# ViceNet actions\n\n")
	b.WriteString("Generated from the code (`companion/docs_gen_test.go`); every action listed here exists in this version.\n")
	b.WriteString("Back to the [README](../README.md). Writing your own: [API.md](API.md#actions).\n\n")
	b.WriteString("Actions are what NPCs can *do* when they talk. After an NPC's line, the action model (or the line itself, with\n")
	b.WriteString("embedded actions on) picks at most one action whose eligibility rules pass right now. Every action can be turned\n")
	b.WriteString("on or off and its YAML edited on the dashboard's **Actions** page (`actions\\*.yaml`).\n\n")
	b.WriteString("- **Rules**: the eligibility rules (SkyrimNet DSL) checked before the action is offered. `always` = no rule.\n")
	b.WriteString("- **Experimental**: uses game natives not fully confirmed in GTA VI 1.0.2.1; may do nothing.\n\n")
	byCat := map[string][]*ActionDef{}
	for _, a := range actionDefs {
		byCat[a.Category] = append(byCat[a.Category], a)
	}
	cats := make([]string, 0, len(byCat))
	for c := range byCat {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	b.WriteString("## In-person actions\n\n")
	for _, c := range cats {
		list := byCat[c]
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		fmt.Fprintf(&b, "### %s\n\n| Action | What it does | Parameters | Rules | On by default |\n|---|---|---|---|---|\n", firstNonEmpty(c, "Other"))
		for _, a := range list {
			name := "`" + a.Name + "`"
			if a.Experimental {
				name += " (experimental)"
			}
			rules := builtinRules[a.Name]
			if rules == "" {
				rules = "always"
			}
			on := "yes"
			if !a.DefaultOn {
				on = "no"
			}
			fmt.Fprintf(&b, "| %s | %s %s | %s | `%s` | %s |\n", name, mdCell(a.Description), mdCell(func() string {
				if a.Effect != "" {
					return "*In game:* " + a.Effect + "."
				}
				return ""
			}()), mdCell(firstNonEmpty(a.Params, "none")), mdCell(rules), on)
		}
		b.WriteString("\n")
	}
	b.WriteString("## Phone actions\n\nWhat a contact can do in a text reply (one per reply). Group-only ones work in group chats only.\n\n| Action | What it does | Parameters | Where |\n|---|---|---|---|\n")
	pa := append([]phoneAction(nil), phoneActions...)
	sort.Slice(pa, func(i, j int) bool { return pa[i].Name < pa[j].Name })
	for _, a := range pa {
		where := "texts and group chats"
		if a.Scope == "group" {
			where = "group chats only"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", a.Name, mdCell(a.Description), mdCell(firstNonEmpty(a.Params, "none")), where)
	}
	b.WriteString("\n## Plugin actions (all experimental)\n\nOnly offered while their plugin is on (Plugin Hub). Their rules are checked in code.\n\n")
	for _, p := range plugins {
		if p.Actions == nil {
			continue
		}
		list := p.Actions()
		if len(list) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### %s\n\n| Action | What it does | Parameters | When |\n|---|---|---|---|\n", p.Name)
		for _, a := range list {
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", a.Name, mdCell(a.Description), mdCell(firstNonEmpty(a.Params, "none")), mdCell(firstNonEmpty(a.When, "see description")))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func genTriggersDoc() string {
	var b strings.Builder
	b.WriteString("# ViceNet triggers\n\n")
	b.WriteString("Generated from the code (`companion/docs_gen_test.go`). Back to the [README](../README.md).\n\n")
	b.WriteString("Triggers use SkyrimNet's trigger format: YAML files in `ViceNet\\triggers\\` that watch the event bus, match an\n")
	b.WriteString("event type plus conditions on its fields, and respond. Edit, test and enable them on the dashboard's **Triggers**\n")
	b.WriteString("page, or register them from a mod with `POST /api/v1/triggers` ([API.md](API.md)).\n\n")
	b.WriteString("```yaml\nname: my_trigger\ndescription: Followers comment when the player crashes.\neventCriteria:\n  eventType: vehicle_crash\n  schemaConditions:\n    - fieldPath: importance\n      operator: greater_equal\n      value: 2\nresponse:\n  type: npc_dialogue\n  content: \"*{{ player.name }} just crashed the car with you in it.*\"\n  targetScope: followers\naudience: followers\nenabled: true\nprobability: 0.7\ncooldownSeconds: 90\npriority: 2\n```\n\n")
	b.WriteString("## Fields\n\n| Field | Meaning |\n|---|---|\n")
	b.WriteString("| `eventCriteria` | One criterion or a list: `eventType` (or `*`), `schemaConditions`, `logicalOperator` (`AND`/`OR`). |\n")
	b.WriteString("| `response.type` | What happens (below). `content` is a Jinja template with `event`, `event_json`, `player`, `target`... |\n")
	b.WriteString("| `response.targetScope` | Who responds: `target`, `originator`, `followers`, `nearby` (with `nearbyRadius`), `named` (with `targetName`). |\n")
	b.WriteString("| `audience` | Who it's for: `player`, `followers`, `target`, `nearby_npcs`. |\n")
	b.WriteString("| `probability`, `cooldownSeconds`, `priority`, `interrupt` | Chance to fire, minimum gap, order among matches, whether it may cut off a line. |\n\n")
	b.WriteString("## Operators\n\n`equals`, `not_equals`, `contains`, `not_contains`, `starts_with`, `ends_with`, `regex`, `greater_than`, `less_than`, `greater_equal`, `less_equal`, `length_equals`, `length_greater`, `length_less`, `has_field`, `not_has_field`.\n\n")
	b.WriteString("## Response types\n\n| Type | What it does |\n|---|---|\n")
	for _, r := range [][2]string{
		{"direct_narration", "The narrator says `content` (rendered) as is."},
		{"npc_dialogue", "The responding NPC(s) say a line prompted by `content`."},
		{"player_thought", "The player has a thought (shown, and kept as context)."},
		{"player_dialogue", "The player says a line out loud (voiced if a player voice is set)."},
		{"npc_thought", "The responding NPC(s) think something; kept as a memory."},
		{"persistent_generic", "A lasting event other NPCs can hear about later."},
		{"diary_entry", "The responding NPC writes a diary entry (diaries become memories)."},
		{"dynamic_bio_update", "The responding NPC's bio is updated from `content`."},
		{"short_lived_event", "A short-lived event on the bus (other triggers and prompts see it for a while)."},
		{"notification", "A notice on screen with `content`."},
	} {
		fmt.Fprintf(&b, "| `%s` | %s |\n", r[0], r[1])
	}
	b.WriteString("\nSkyrimNet's `enable_virtual_npc`, `disable_virtual_npc`, `activate_voice_effect` and `deactivate_voice_effect` are recognised but not supported in ViceNet (the trigger records an error).\n")
	b.WriteString("\n## Event types\n\nEvery event has `originator`, `originator_name`, `target`, `target_name`, `text` and `importance` (1-5). Extra fields per type:\n\n| Event type | Name | What it is | Extra fields |\n|---|---|---|---|\n")
	base := map[string]bool{}
	for _, f := range actorFields {
		base[f.Name] = true
	}
	for _, s := range schemaList() {
		if s.Source != "builtin" {
			continue
		}
		var extra []string
		for _, f := range s.Fields {
			if !base[f.Name] {
				extra = append(extra, fmt.Sprintf("`%s` (%s): %s", f.Name, f.Type, f.Description))
			}
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", s.Type, mdCell(s.DisplayName), mdCell(s.Description), mdCell(firstNonEmpty(strings.Join(extra, "; "), "none")))
	}
	b.WriteString("\n## Triggers that ship with ViceNet\n\n| Name | What it does | Event | Response | On by default |\n|---|---|---|---|---|\n")
	for _, t := range exampleTriggers {
		ev := ""
		if m, ok := t.RawCriteria.(map[string]any); ok {
			ev, _ = m["eventType"].(string)
		}
		on := "yes"
		if !t.Enabled {
			on = "no"
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | %s |\n", t.Name, mdCell(t.Description), ev, t.Response.Type, on)
	}
	return b.String()
}
