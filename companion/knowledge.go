package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- World Knowledge (SkyrimNet feature, 1.5 overhaul)

// Knowledge: a fact some NPCs know. Who knows it is narrowed by any of: a Jinja condition, relationship groups,
// occupations, places (district or place names), and keywords in the moment. All filters that are set must
// hold; empty filters don't narrow.
type Knowledge struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Category    string   `json:"category,omitempty"`
	Content     string   `json:"content"`
	Condition   string   `json:"condition"`             // Jinja expression with npc and player, e.g. is_police(npc.UUID)
	Groups      []string `json:"groups,omitempty"`      // relationship groups (COP, AMBIENT_GANG_*, GANG = any gang ...)
	Occupations []string `json:"occupations,omitempty"` // words in their occupation / game label ("clerk", "bartender")
	Places      []string `json:"places,omitempty"`      // district or place names where they are ("Little Cuba", "Vice Beach")
	Keywords    []string `json:"keywords"`              // empty = always (when the rest holds)
	Priority    int      `json:"priority,omitempty"`    // higher first when the prompt has to be trimmed
	Builtin     bool     `json:"builtin,omitempty"`     // ships with ViceNet (deleting it keeps it deleted)
	Enabled     bool     `json:"enabled"`
}

type knowledgeFileT struct {
	Entries []*Knowledge `json:"entries"`
	Removed []string     `json:"removed_builtin"` // built-in entries the user deleted: not added back
}

func knowledgeFile() string { return filepath.Join(baseDir, "knowledge.json") }

var knowRemoved []string

func loadKnowledge() {
	b, err := os.ReadFile(knowledgeFile())
	knowMu.Lock()
	defer knowMu.Unlock()
	var f knowledgeFileT
	if err == nil {
		if json.Unmarshal(b, &f) != nil || f.Entries == nil {
			// 1.4 and older: a bare list
			var k []*Knowledge
			if json.Unmarshal(b, &k) == nil {
				f.Entries = k
			}
		}
	}
	have := map[string]bool{}
	for _, k := range f.Entries {
		have[k.ID] = true
	}
	removed := map[string]bool{}
	for _, r := range f.Removed {
		removed[r] = true
	}
	added := 0
	for _, d := range defaultKnowledge() {
		if !have[d.ID] && !removed[d.ID] {
			f.Entries = append(f.Entries, d)
			added++
		}
	}
	// (1.23) the old, loud money entries: the new defaults, unless they were edited
	oldLoud := map[string]string{
		"g_new_money": "You've got money now and everyone should know it: the car, the watch, the bottle service, the followers. You remember being broke and never want to again.",
		"g_old_money": "You come from money: the club, the yacht, the right schools, the right people. You look down on new money, tourists and anyone who has to work for a living.",
	}
	defs := map[string]*Knowledge{}
	for _, d := range defaultKnowledge() {
		defs[d.ID] = d
	}
	for _, k := range f.Entries {
		if old, ok := oldLoud[k.ID]; ok && k.Content == old && defs[k.ID] != nil {
			k.Content = defs[k.ID].Content
			added++
		}
	}
	knowledge, knowRemoved = f.Entries, f.Removed
	if err != nil || added > 0 {
		writeKnowledgeLocked()
	}
}

func writeKnowledgeLocked() {
	b, _ := json.MarshalIndent(knowledgeFileT{Entries: knowledge, Removed: knowRemoved}, "", "  ")
	_ = os.WriteFile(knowledgeFile(), b, 0o644)
}

func saveKnowledge(k []*Knowledge) error {
	ids := map[string]bool{}
	for _, x := range k {
		x.ID = strings.TrimSpace(x.ID)
		if x.ID == "" {
			return fmt.Errorf("an entry has no id")
		}
		if ids[x.ID] {
			return fmt.Errorf("two entries are called %q", x.ID)
		}
		ids[x.ID] = true
		if x.Condition != "" {
			if _, err := parseExpr(x.Condition); err != nil {
				return fmt.Errorf("%s: condition: %v", x.ID, err)
			}
		}
	}
	knowMu.Lock()
	defer knowMu.Unlock()
	// built-ins missing from the new list were deleted on purpose
	for _, d := range defaultKnowledge() {
		if !ids[d.ID] && !containsStr(knowRemoved, d.ID) {
			knowRemoved = append(knowRemoved, d.ID)
		}
		if ids[d.ID] {
			knowRemoved = removeStr(knowRemoved, d.ID)
		}
	}
	knowledge = k
	writeKnowledgeLocked()
	return nil
}

// restoreKnowledgeDefaults: put back the built-in entries (deleted ones too); with reset, built-ins the user
// edited go back to how they ship.
func restoreKnowledgeDefaults(reset bool) int {
	knowMu.Lock()
	defer knowMu.Unlock()
	idx := map[string]int{}
	for i, k := range knowledge {
		idx[k.ID] = i
	}
	n := 0
	for _, d := range defaultKnowledge() {
		if i, ok := idx[d.ID]; ok {
			if reset {
				knowledge[i] = d
				n++
			}
			continue
		}
		knowledge = append(knowledge, d)
		n++
	}
	knowRemoved = nil
	writeKnowledgeLocked()
	return n
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func removeStr(l []string, s string) []string {
	var out []string
	for _, x := range l {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

func knowledgeList() []*Knowledge {
	knowMu.Lock()
	defer knowMu.Unlock()
	return append([]*Knowledge(nil), knowledge...)
}

// knowCtx: what the filters are matched against, for one NPC right now.
type knowCtx struct {
	group, occupation, place string
}

func knowContext(id string) knowCtx {
	var k knowCtx
	if id == "" || id == "player" {
		return k
	}
	n := npcSnapshot(id)
	k.group = strings.ToUpper(n.Group)
	occ := n.Occupation + " " + firstNonEmpty(n.GameLabel, gameLabel(&n))
	if n.Bio != nil {
		occ += " " + n.Bio.Occupation
	}
	if n.Police {
		occ += " police cop officer"
	}
	k.occupation = strings.ToLower(occ)
	if s := currentWorld(); s != nil {
		x, y, in := s.Player.X, s.Player.Y, s.Player.Interior
		if p, ok := s.ped(id); ok {
			x, y = p.X, p.Y
		}
		k.place = strings.ToLower(describeLocation(x, y, in))
		if pl, d := nearestPlace(x, y); d < 2500 {
			k.place += " " + strings.ToLower(pl.District+" "+pl.Region+" "+pl.Name)
		}
	}
	return k
}

func (k *Knowledge) matches(id string, kc knowCtx, lc string) bool {
	if !k.Enabled {
		return false
	}
	if len(k.Keywords) > 0 {
		hit := false
		for _, w := range k.Keywords {
			if w = strings.ToLower(strings.TrimSpace(w)); w != "" && strings.Contains(lc, w) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	if len(k.Groups) > 0 {
		hit := false
		for _, g := range k.Groups {
			g = strings.ToUpper(strings.TrimSpace(g))
			if g != "" && (kc.group == g || (g == "GANG" && strings.Contains(kc.group, "GANG")) || (g == "SECURITY" && (strings.Contains(kc.group, "SECURITY") || kc.group == "REL_GUARD"))) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	if len(k.Occupations) > 0 {
		hit := false
		for _, o := range k.Occupations {
			if o = strings.ToLower(strings.TrimSpace(o)); o != "" && strings.Contains(kc.occupation, o) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	if len(k.Places) > 0 {
		hit := false
		for _, p := range k.Places {
			if p = strings.ToLower(strings.TrimSpace(p)); p != "" && strings.Contains(kc.place, p) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	if k.Condition != "" {
		r, err := renderString("knowledge", "{% if "+k.Condition+" %}yes{% endif %}", map[string]any{"npc": actorInfo(id), "player": playerInfo()})
		if err != nil || strings.TrimSpace(r) != "yes" {
			return false
		}
	}
	return true
}

// knowledgeFor: what this NPC knows that fits the moment: World Knowledge entries (yours and the built-in
// ones) and (2.0.11) the Leonida lore pack, scored together and cut to a budget (KnowledgeMax entries,
// KnowledgeBudget characters) so the AI call carries a few relevant facts, never the whole pack. Plus what's
// around them (named places nearby) when that is on. context "" = writing their bio.
func knowledgeFor(id, context string) []string {
	lc := strings.ToLower(context)
	kc := knowContext(id)
	type cand struct {
		text  string
		score float64
	}
	var cands []cand
	for _, k := range knowledgeList() {
		if k.matches(id, kc, lc) {
			sc := 2 + float64(k.Priority)*0.3
			if len(k.Keywords) > 0 {
				sc += 1 // named just now: more to the point than a standing fact
			}
			cands = append(cands, cand{k.Content, sc})
		}
	}
	for _, h := range loreForCtx(id, kc, lc, context, strings.TrimSpace(context) == "") {
		cands = append(cands, cand{loreText(h), h.score})
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	max := C().KnowledgeMax
	if max <= 0 {
		max = 12
	}
	budget := C().KnowledgeBudget
	if budget <= 0 {
		budget = 1600
	}
	var out []string
	used := 0
	seen := map[string]bool{}
	for _, c := range cands {
		if len(out) >= max {
			break
		}
		if seen[c.text] || used+len(c.text) > budget {
			continue // over budget: a shorter, lower-ranked one may still fit
		}
		seen[c.text] = true
		used += len(c.text)
		out = append(out, c.text)
	}
	if C().KnowledgeNearby {
		if l := nearbyPlacesText(id); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// knowledgeWhy: for the dashboard: which entries apply to an NPC and why the others don't.
func knowledgeWhy(id, context string) []map[string]any {
	lc := strings.ToLower(context)
	kc := knowContext(id)
	var out []map[string]any
	for _, k := range knowledgeList() {
		out = append(out, map[string]any{"id": k.ID, "applies": k.matches(id, kc, lc)})
	}
	return out
}

func nearestPlace(x, y float64) (Place, float64) {
	best, bd := Place{}, math.MaxFloat64
	for _, p := range places {
		if d := math.Hypot(p.X-x, p.Y-y); d < bd {
			best, bd = p, d
		}
	}
	return best, bd
}

// nearbyPlacesText: the named places within walking distance, nearest first: locals know their block.
func nearbyPlacesText(id string) string {
	s := currentWorld()
	if s == nil || len(places) == 0 {
		return ""
	}
	x, y := s.Player.X, s.Player.Y
	if p, ok := s.ped(id); ok {
		x, y = p.X, p.Y
	}
	type pd struct {
		p Place
		d float64
	}
	var l []pd
	seen := map[string]bool{}
	for _, p := range places {
		d := math.Hypot(p.X-x, p.Y-y)
		if d > 600 || seen[p.Name] || strings.ContainsAny(p.Name, "?\"") {
			continue
		}
		seen[p.Name] = true
		l = append(l, pd{p, d})
	}
	if len(l) == 0 {
		return ""
	}
	sort.Slice(l, func(i, j int) bool { return l[i].d < l[j].d })
	if len(l) > 14 {
		l = l[:14]
	}
	var b []string
	for _, e := range l {
		cat := strings.ToLower(strings.TrimSuffix(e.p.Category, " & Other"))
		b = append(b, fmt.Sprintf("%s (%s, ~%s)", e.p.Name, cat, walkText(e.d)))
	}
	return "Places you know around here: " + strings.Join(b, "; ") + "."
}

func walkText(d float64) string {
	switch {
	case d < 60:
		return "right here"
	case d < 200:
		return "a block away"
	case d < 400:
		return "a few blocks"
	}
	return "down the road"
}

// knowledgeForText (2.0.11): for a text reply. They're somewhere else, so nothing about where the player is:
// only what was named in the texts, filtered by who they are (job, group) and cut to half the budget.
func knowledgeForText(key, context string) []string {
	n := npcSnapshot(key)
	kc := knowContext(firstNonEmpty(n.ID, key))
	kc.place = ""
	lc := strings.ToLower(context)
	var out []string
	used, budget := 0, C().KnowledgeBudget/2
	if budget <= 0 {
		budget = 800
	}
	for _, h := range loreForCtx(key, kc, lc, context, false) {
		t := loreText(h)
		if len(out) >= 5 || used+len(t) > budget {
			continue
		}
		used += len(t)
		out = append(out, t)
	}
	return out
}
