package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Leonida world knowledge (2.0.11): the lore pack (global lore, regional lore, entity registry, live world
// state) and the retrieval engine that decides, locally and per line, which few records an NPC actually knows
// and needs right now - so the AI call only carries those, never the whole pack.
//
//   sources:   lore/ (shipped inside ViceNet.exe), or plugins\ViceNet\world_knowledge\ when that folder exists
//              (your own edited copy of the pack wins; "Reload" on the World Knowledge page re-reads it)
//   access:    private records never reach ordinary NPCs; faction records only gang members; professional
//              records only matching jobs; unverified lore only when it's brought up by name
//   relevance: named in what was just said or around them (+3), their job (+2), where they are (+2)
//   familiarity: a place's locals know it well, the same county less, the rest of Leonida only vaguely
//   budget:    highest score first, until KnowledgeBudget characters / KnowledgeMax entries
//
// The live world state (time, weather, events) already comes from the game in every prompt; dynamic/ records
// (news, rumours...) are read too when someone fills them, with their expiry checked against the game clock.

//go:embed lore
var loreEmbedded embed.FS

type LoreEntry struct {
	ID, Title, Category, Content string
	Keywords                     []string // any of these named in the moment (empty = no name needed)
	Places                       []string // where locals are (district / region / place names)
	Occupations                  []string // jobs this matters to
	Groups                       []string // relationship groups (faction records)
	Scope                        string   // public | local | professional | faction | private
	Canon                        string   // official_material | established_hd_lore | unverified | simulation
	Region                       string   // home region of the record (familiarity)
	Importance                   float64  // 0..1
	Fam                          map[string]int
	BiosOnly                     bool // only for writing someone's bio (jobs around here...)
	Expires                      time.Time
}

var (
	loreMu      sync.Mutex
	loreEntries []*LoreEntry
	loreSource  string
	loreCounty  = map[string]string{} // lower region / community -> county
)

func loreDir() string { return filepath.Join(baseDir, "world_knowledge") }

func loreFS() (fs.FS, string) {
	if st, err := os.Stat(loreDir()); err == nil && st.IsDir() {
		return os.DirFS(loreDir()), loreDir()
	}
	sub, _ := fs.Sub(loreEmbedded, "lore")
	return sub, "built in"
}

func loreList() []*LoreEntry {
	loreMu.Lock()
	defer loreMu.Unlock()
	if loreEntries == nil {
		loadLoreLocked()
	}
	return loreEntries
}

func reloadLore() int {
	loreMu.Lock()
	defer loreMu.Unlock()
	loadLoreLocked()
	return len(loreEntries)
}

func loadLoreLocked() {
	fsys, src := loreFS()
	loreSource = src
	loreCounty = map[string]string{}
	var out []*LoreEntry
	add := func(e *LoreEntry) {
		if e == nil || e.Scope == "private" || strings.TrimSpace(e.Content) == "" {
			return
		}
		if e.Importance == 0 {
			e.Importance = 0.5
		}
		e.Content = trimLore(e.Content, 520)
		out = append(out, e)
	}
	// counties first: region -> county (for familiarity)
	for _, f := range loreFiles(fsys, "counties") {
		title, _, secs := parseLoreMD(readLore(fsys, f))
		county := strings.TrimSpace(title)
		var comm []string
		for _, s := range secs {
			for _, b := range s.bullets {
				if !strings.Contains(strings.ToLower(b), "communit") && !strings.Contains(strings.ToLower(b), "region") {
					comm = append(comm, b)
					loreCounty[strings.ToLower(b)] = county
				}
			}
		}
		if len(comm) > 0 {
			add(&LoreEntry{ID: "county_" + strings.TrimSuffix(path.Base(f), ".md"), Title: county, Category: "Leonida",
				Content: county + " takes in " + strings.Join(comm, ", ") + ".", Keywords: []string{strings.ToLower(county)},
				Scope: "public", Canon: "unverified", Importance: 0.25})
		}
	}
	// global lore: one record per section, named topics bring it up
	for f, m := range loreGlobalMeta {
		title, intro, secs := parseLoreMD(readLore(fsys, f))
		if title == "" {
			continue
		}
		id := strings.TrimSuffix(path.Base(f), ".md")
		if intro != "" {
			add(&LoreEntry{ID: "g_" + id, Title: title, Category: m.cat, Content: intro, Keywords: m.kw, Scope: "public", Canon: "established_hd_lore", Importance: m.imp})
		}
		for i, s := range secs {
			if t := strings.ToLower(s.title); t == "continuity" || t == "speech" || t == "setting" {
				continue // about the world's rules for the model, not something a person knows
			}
			// a section comes up on its own words: the file's topics that it actually talks about, and its title
			body := s.text
			low := strings.ToLower(s.title + " " + body + " " + strings.Join(s.bullets, " "))
			kw := loreWords(s.title)
			for _, k := range m.kw {
				if strings.Contains(low, k) {
					kw = append(kw, k)
				}
			}
			if len(s.bullets) > 0 {
				body = strings.TrimSpace(body + " " + strings.Join(s.bullets, "; ") + ".")
			}
			add(&LoreEntry{ID: fmt.Sprintf("g_%s_%d", id, i), Title: title + ": " + s.title, Category: m.cat, Content: body, Keywords: kw, Scope: "public", Canon: "established_hd_lore", Importance: m.imp * 0.9})
		}
	}
	// regions: locals know their region (no name needed); elsewhere it takes a mention
	for _, f := range loreFiles(fsys, "regions") {
		title, intro, secs := parseLoreMD(readLore(fsys, f))
		canon := loreStatus(readLore(fsys, f))
		stem := strings.ReplaceAll(strings.TrimSuffix(path.Base(f), ".md"), "_", " ")
		names := []string{strings.ToLower(title), stem}
		body := intro
		for _, s := range secs {
			switch {
			case strings.Contains(strings.ToLower(s.title), "topic"):
				body += " Locals talk about: " + strings.ToLower(strings.Join(s.bullets, ", ")) + "."
			case strings.Contains(strings.ToLower(s.title), "place"):
				for _, b := range s.bullets {
					name, desc, ok := strings.Cut(b, ":")
					if !ok {
						continue
					}
					name = strings.TrimSpace(name)
					if strings.Contains(strings.ToLower(desc), "verify") || strings.Contains(strings.ToLower(desc), "proposed") {
						continue
					}
					kws := []string{strings.ToLower(name)}
					if a := loreAcronym(name); a != "" {
						kws = append(kws, a)
					}
					add(&LoreEntry{ID: "p_" + loreSlug(name), Title: name, Category: "Places", Content: name + ": " + strings.TrimSpace(desc),
						Keywords: kws, Places: []string{loreStripParen(name)}, Scope: "local", Canon: canon, Region: title, Importance: 0.6,
						Fam: map[string]int{"local": 95, "county": 70, "state": 45, "national": 10}})
				}
			}
		}
		add(&LoreEntry{ID: "r_" + loreSlug(stem), Title: title, Category: "Regions", Content: title + ": " + body, Keywords: names,
			Places: names, Scope: "local", Canon: canon, Region: title, Importance: 0.7,
			Fam: map[string]int{"local": 100, "county": 70, "state": 45, "national": 15}})
	}
	// entities
	loreEntities(fsys, add)
	// live world state (dynamic/): filled by events or mods; expired records are skipped when read
	for _, f := range loreFiles(fsys, "dynamic") {
		if !strings.HasSuffix(f, ".json") {
			continue
		}
		var l []map[string]any
		if json.Unmarshal([]byte(readLore(fsys, f)), &l) != nil {
			continue
		}
		kind := strings.TrimSuffix(path.Base(f), ".json")
		for i, r := range l {
			sum := jString(r["summary"])
			if sum == "" {
				continue
			}
			e := &LoreEntry{ID: fmt.Sprintf("d_%s_%d", kind, i), Title: kind, Category: "Live", Scope: firstNonEmpty(jString(r["knowledgeScope"]), "public"),
				Canon: "simulation", Region: jString(r["region"]), Importance: 0.8}
			if strings.Contains(kind, "rumour") || jFloat(r["confidence"]) > 0 && jFloat(r["confidence"]) < 0.7 {
				sum = "Word going around (could be wrong): " + sum
			}
			e.Content = sum
			if e.Region != "" {
				e.Places = []string{strings.ToLower(e.Region)}
			}
			e.Keywords = loreWords(sum)
			if t, err := time.Parse(time.RFC3339, jString(r["expiresAt"])); err == nil {
				e.Expires = t
			}
			add(e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	loreEntries = out
	logf("world knowledge: %d lore records (%s)", len(out), src)
}

type loreMeta struct {
	cat string
	kw  []string
	imp float64
}

// The global files, the topics that bring each up, and how much it matters. (brands, manufacturers and
// geography are covered record by record from entities/ and regions/; story_characters is private.)
var loreGlobalMeta = map[string]loreMeta{
	"global/world_context.md":       {"Leonida", []string{"leonida", "this state", "the state", "america", "the country", "spanish", "language", "immigrant", "tourist", "rich people", "poor", "inequality"}, 0.55},
	"global/culture_and_society.md": {"Everyday life", []string{"hobby", "sports", "game", "music", "gym", "fitness", "social media", "followers", "post it", "viral", "dating", "relationship", "family", "religion", "church", "slang"}, 0.45},
	"global/economy.md":             {"Money", []string{"job", "work", "rent", "mortgage", "bills", "debt", "salary", "paid", "broke", "afford", "economy", "unemploy", "income", "make a year", "money"}, 0.5},
	"global/environment.md":         {"Weather", []string{"weather", "heat", "humid", "storm", "hurricane", "rain", "flood", "gator", "alligator", "mosquito", "wildlife", "swamp"}, 0.45},
	"global/government_and_law.md":  {"Law", []string{"police", "cops", "vcpd", "sheriff", "fib", "iaa", "coast guard", "law", "court", "jail", "prison", "arrest", "lawyer", "politic", "vote", "election", "government", "governor", "mayor", "ambulance", "hospital", "bribe"}, 0.55},
	"global/criminal_underworld.md": {"Crime", []string{"gang", "crew", "cartel", "drug", "smuggl", "mob", "crime", "criminal", "hustle", "extortion", "gambling", "robbery", "heist", "dealer"}, 0.5},
	"global/united_states.md":       {"The wider world", []string{"los santos", "san andreas", "vinewood", "liberty city", "alderney", "north yankton", "blaine", "ludendorff", "cuba", "haiti", "jamaica", "colombia", "mexico", "canada", "brazil", "out of state", "back home"}, 0.4},
}

// occupation words a category of brand matters to (they boost the score when the brand is named)
var loreCatJobs = map[string][]string{
	"Technology and Digital Services": {"developer", "engineer", "influencer", "tech", "student"},
	"Banking and Finance":             {"bank", "accountant", "finance", "broker", "security", "guard"},
	"Food and Restaurants":            {"cook", "chef", "server", "waiter", "waitress", "food", "restaurant"},
	"Beverages":                       {"bartender", "bar", "server", "waitress"},
	"Retail and Consumer Goods":       {"clerk", "cashier", "store", "shop", "retail"},
	"Entertainment and Media":         {"journalist", "reporter", "musician", "producer", "influencer", "model", "actor"},
	"Leonida Businesses":              {},
}

func loreEntities(fsys fs.FS, add func(*LoreEntry)) {
	type rec struct {
		ID, Name, Category, Description, CanonStatus, KnowledgeScope, Region, Subcategory string
		Familiarity                                                                       map[string]int
		RelevantOccupations, Keywords                                                     []string
		Importance                                                                        float64
		DescriptionAccess                                                                 string
	}
	read := func(f string) []rec {
		var l []rec
		_ = json.Unmarshal([]byte(readLore(fsys, f)), &l)
		return l
	}
	entry := func(r rec, cat string, imp float64) *LoreEntry {
		if r.Name == "" || r.KnowledgeScope == "private" || r.DescriptionAccess == "private" {
			return nil
		}
		kws := []string{strings.ToLower(loreStripParen(r.Name))}
		if a := loreAcronym(r.Name); a != "" {
			kws = append(kws, a)
		}
		if p := loreParen(r.Name); p != "" {
			kws = append(kws, strings.ToLower(p))
		}
		if alt := strings.NewReplacer("’", "", "'", "", "-", " ").Replace(kws[0]); alt != kws[0] {
			kws = append(kws, alt)
		}
		for _, k := range r.Keywords {
			if len(k) > 3 {
				kws = append(kws, strings.ToLower(k))
			}
		}
		e := &LoreEntry{ID: "e_" + firstNonEmpty(r.ID, loreSlug(r.Name)), Title: r.Name, Category: cat,
			Content: r.Name + ": " + strings.TrimSuffix(r.Description, ".") + ".", Keywords: kws, Scope: firstNonEmpty(r.KnowledgeScope, "public"),
			Canon: r.CanonStatus, Region: r.Region, Importance: imp, Fam: r.Familiarity}
		if r.Importance > 0 {
			e.Importance = r.Importance
		}
		e.Occupations = append(append([]string{}, loreCatJobs[r.Category]...), r.RelevantOccupations...)
		for i, o := range e.Occupations {
			e.Occupations[i] = strings.ReplaceAll(strings.ToLower(o), "_", " ")
		}
		if r.Region != "" {
			e.Places = []string{strings.ToLower(r.Region)}
		}
		return e
	}
	seen := map[string]bool{}
	var bizNames []string
	for _, f := range []string{"entities/businesses.json", "entities/brands.json"} {
		for _, r := range read(f) {
			if seen[r.ID] {
				continue // businesses.json has the fuller record of the same business
			}
			dup := false
			for _, b := range bizNames {
				if f == "entities/brands.json" && strings.HasPrefix(strings.ToLower(b), strings.ToLower(r.Name)+" ") {
					dup = true
				}
			}
			if dup {
				continue
			}
			seen[r.ID] = true
			if f == "entities/businesses.json" {
				bizNames = append(bizNames, r.Name)
			}
			add(entry(r, firstNonEmpty(r.Category, "Brands"), 0.4))
		}
	}
	for _, r := range read("entities/institutions.json") {
		if r.CanonStatus == "simulation" && len(strings.Fields(r.Description)) <= 2 {
			continue // "Schools: Education." tells nobody anything
		}
		add(entry(r, "Institutions", 0.5))
	}
	for _, r := range read("entities/vehicle_manufacturers.json") {
		if e := entry(r, "Cars", 0.35); e != nil {
			e.Content = r.Name + " makes cars: " + strings.ToLower(r.Description) + "."
			e.Occupations = []string{"mechanic", "dealer", "valet", "driver", "racer", "car"}
			add(e)
		}
	}
	for _, r := range read("entities/public_figures.json") {
		if e := entry(r, "People", 0.55); e != nil {
			e.Content = r.Name + " (public figure): " + strings.TrimSuffix(r.Description, ".") + ". You only know their public reputation, not them personally."
			add(e)
		}
	}
	// factions: kinds of crews (members only), plus regional context everyone local has heard of
	var fac struct {
		Archetypes []rec `json:"archetypes"`
		Regional   []struct {
			Region, Description, CanonStatus, KnowledgeScope string
		} `json:"regionalContext"`
	}
	_ = json.Unmarshal([]byte(readLore(fsys, "entities/factions.json")), &fac)
	if len(fac.Archetypes) > 0 {
		var names []string
		for _, a := range fac.Archetypes {
			names = append(names, strings.ToLower(a.Name))
		}
		add(&LoreEntry{ID: "f_kinds", Title: "Crews", Category: "Crime", Content: "The kinds of outfits working Leonida: " + strings.Join(names, ", ") + ". Who's in what is never something you assume from how someone looks.",
			Keywords: []string{"gang", "crew", "cartel", "turf", "beef", "set", "outfit", "smuggl", "who runs"}, Groups: []string{"GANG"}, Scope: "faction", Canon: "simulation", Importance: 0.5})
	}
	for _, r := range fac.Regional {
		d := regexp.MustCompile(`;.*$`).ReplaceAllString(r.Description, "")
		add(&LoreEntry{ID: "f_" + loreSlug(r.Region), Title: r.Region + " crews", Category: "Crime", Content: r.Region + ": " + strings.TrimSpace(d) + " (locals know of it; nobody names names).",
			Keywords: []string{"gang", "biker", "motorcycle", "club", "crew"}, Places: []string{strings.ToLower(r.Region)}, Scope: "local", Canon: r.CanonStatus, Region: r.Region, Importance: 0.5})
	}
	// jobs around each region: for writing someone's bio, not for every line
	var occ struct {
		RegionalPools map[string][]struct{ Name string } `json:"regionalPools"`
	}
	_ = json.Unmarshal([]byte(readLore(fsys, "entities/occupations.json")), &occ)
	for region, l := range occ.RegionalPools {
		var names []string
		for _, o := range l {
			names = append(names, strings.ToLower(o.Name))
		}
		add(&LoreEntry{ID: "o_" + loreSlug(region), Title: "Jobs in " + region, Category: "Work", Content: "Typical jobs around " + region + ": " + strings.Join(names, ", ") + ".",
			Places: []string{strings.ToLower(region)}, Scope: "local", Canon: "simulation", Region: region, Importance: 0.3, BiosOnly: true})
	}
}

// ---------------------------------------------------------------- the retrieval engine

type loreHit struct {
	e     *LoreEntry
	score float64
	fam   int
}

// loreFor: the lore records this NPC knows and that matter right now, best first. context = what was just
// said and what's around them; "" = writing their bio.
func loreFor(id string, kc knowCtx, lc string, bio bool) []loreHit {
	return loreForCtx(id, kc, lc, lc, bio)
}

// loreAmbiguous: names that are also ordinary words: they only count capitalised, as a name ("a Western",
// "Patriot beer"), not "western food" or "obey the law".
var loreAmbiguous = map[string]bool{"western": true, "obey": true, "emperor": true, "coil": true, "logger": true, "patriot": true,
	"suburban": true, "ron": true, "sahara": true, "mammoth": true, "ocelot": true, "karin": true, "enus": true, "declasse": false,
	"albany": true, "benefactor": true, "willard": true, "vulcar": true, "annis": true, "roxy": true}

func loreForCtx(id string, kc knowCtx, lc, orig string, bio bool) []loreHit {
	c := C()
	if !c.LoreEnabled {
		return nil
	}
	gnow, _ := gameNowT()
	myRegion := loreRegionOf(kc.place)
	var hits []loreHit
	for _, e := range loreList() {
		if e.BiosOnly && !bio {
			continue
		}
		if !e.Expires.IsZero() && !gnow.IsZero() && gnow.After(e.Expires) {
			continue
		}
		named := loreNamed(e.Keywords, lc)
		if named && len(e.Keywords) > 0 && loreAmbiguous[e.Keywords[0]] {
			named = regexp.MustCompile(`\b` + regexp.QuoteMeta(e.Title) + `\b`).MatchString(orig)
		}
		atPlace := loreAt(e.Places, kc.place)
		job := loreJob(e.Occupations, kc.occupation)
		// access first
		switch e.Scope {
		case "private":
			continue
		case "faction":
			if !strings.Contains(kc.group, "GANG") {
				continue
			}
		case "professional":
			if !job {
				continue
			}
		}
		if e.Canon == "unverified" && !named {
			continue // never volunteered; known only when it's brought up by name
		}
		// relevance
		rel := 0.0
		if named {
			rel += 3
		}
		if job && (named || atPlace) {
			rel += 2
		}
		if atPlace && (e.Scope == "local" || len(e.Keywords) == 0 || bio) {
			rel += 2
		}
		if len(e.Keywords) > 0 && !named && !(atPlace && e.Scope == "local") && !(bio && atPlace) {
			continue // needs to come up
		}
		if rel == 0 {
			continue
		}
		fam := loreFamiliarity(e, atPlace, myRegion)
		if fam < 8 {
			continue
		}
		score := rel * (0.35 + 0.65*float64(fam)/100) * (0.5 + e.Importance)
		hits = append(hits, loreHit{e, score, fam})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	// at most two records from the same source per line: variety, not one file's every section
	per := map[string]int{}
	var out []loreHit
	for _, h := range hits {
		g := regexp.MustCompile(`_\d+$`).ReplaceAllString(h.e.ID, "")
		if per[g] >= 2 {
			continue
		}
		per[g]++
		out = append(out, h)
	}
	return out
}

func loreText(h loreHit) string {
	if h.fam < 40 {
		return "Only vaguely, from what you've heard: " + h.e.Content
	}
	return h.e.Content
}

func loreFamiliarity(e *LoreEntry, atPlace bool, myRegion string) int {
	f := e.Fam
	get := func(k string, def int) int {
		if v, ok := f[k]; ok {
			return v
		}
		return def
	}
	switch {
	case e.Region == "":
		return get("state", 80) // statewide / national knowledge: about as known everywhere
	case atPlace || strings.EqualFold(e.Region, myRegion):
		return get("local", 95)
	case myRegion != "" && loreCounty[strings.ToLower(e.Region)] != "" && loreCounty[strings.ToLower(e.Region)] == loreCounty[strings.ToLower(myRegion)]:
		return get("county", 65)
	}
	return get("state", 40)
}

func loreRegionOf(place string) string {
	for _, r := range []string{"Vice City", "Vice Beach", "Leonida Keys", "Port Gellhorn", "Ambrosia", "Grassrivers", "Mount Kalaga", "Lake Leonida"} {
		if strings.Contains(place, strings.ToLower(r)) {
			return r
		}
	}
	return ""
}

var loreWordRe = regexp.MustCompile(`[a-z0-9'’\-]+`)

func loreNamed(kws []string, lc string) bool {
	for _, k := range kws {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if len(k) <= 4 && !strings.Contains(k, " ") {
			// short names and acronyms (FIB, LTD, 24/7) as whole words only
			if regexp.MustCompile(`(^|[^a-z0-9])` + regexp.QuoteMeta(k) + `([^a-z0-9]|$)`).MatchString(lc) {
				return true
			}
			continue
		}
		if strings.Contains(lc, k) {
			return true
		}
	}
	return false
}

func loreAt(places []string, here string) bool {
	for _, p := range places {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" && strings.Contains(here, p) {
			return true
		}
	}
	return false
}

func loreJob(jobs []string, occ string) bool {
	if occ == "" {
		return false
	}
	for _, j := range jobs {
		if j = strings.TrimSpace(j); j != "" && strings.Contains(occ, j) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- parsing the pack

type loreSec struct {
	title, text string
	bullets     []string
}

func loreFiles(fsys fs.FS, dir string) []string {
	ents, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() && e.Name() != "README.md" {
			out = append(out, dir+"/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func readLore(fsys fs.FS, f string) string {
	b, _ := fs.ReadFile(fsys, f)
	return string(b)
}

var loreStatusRe = regexp.MustCompile(`(?i)Status:\s*([a-z_]+)`)

func loreStatus(s string) string {
	if m := loreStatusRe.FindStringSubmatch(s); m != nil {
		return strings.ToLower(m[1])
	}
	return "simulation"
}

// parseLoreMD: the title, the text before the first section, and the sections (text + bullet points), with
// the pack's own notes for developers left out (status lines, "verify", "provisional", file references...).
func parseLoreMD(s string) (string, string, []loreSec) {
	var title string
	var intro []string
	var secs []loreSec
	var cur *loreSec
	for _, raw := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l := strings.TrimSpace(raw)
		switch {
		case l == "":
			continue
		case strings.HasPrefix(l, "# "):
			title = strings.TrimSpace(l[2:])
			continue
		case strings.HasPrefix(l, "## ") || strings.HasPrefix(l, "### "):
			secs = append(secs, loreSec{title: strings.TrimSpace(strings.TrimLeft(l, "# "))})
			cur = &secs[len(secs)-1]
			continue
		case strings.HasPrefix(l, "|---") || strings.HasPrefix(l, "| ---"):
			continue
		}
		if loreMetaLine(l) {
			continue
		}
		if strings.HasPrefix(l, "|") {
			cells := strings.Split(strings.Trim(l, "| "), "|")
			for i := range cells {
				cells[i] = strings.TrimSpace(cells[i])
			}
			if len(cells) >= 2 && !loreHeaderRow(cells) {
				row := cells[0] + ": " + strings.Join(cells[1:], ", ")
				if cur != nil {
					cur.bullets = append(cur.bullets, row)
				} else {
					intro = append(intro, row+".")
				}
			}
			continue
		}
		if strings.HasPrefix(l, "- ") {
			b := strings.TrimSpace(l[2:])
			if loreMetaLine(b) {
				continue
			}
			if cur != nil {
				cur.bullets = append(cur.bullets, b)
			} else {
				intro = append(intro, b+".")
			}
			continue
		}
		l = loreCleanSentences(l)
		if l == "" {
			continue
		}
		if cur != nil {
			cur.text = strings.TrimSpace(cur.text + " " + l)
		} else {
			intro = append(intro, l)
		}
	}
	return title, strings.TrimSpace(strings.Join(intro, " ")), secs
}

func loreHeaderRow(c []string) bool {
	h := strings.ToLower(strings.Join(c, " "))
	return strings.Contains(h, "manufacturer") && strings.Contains(h, "reputation") || strings.HasPrefix(h, "class ") || strings.HasPrefix(h, "scope ")
}

var loreMetaWords = []string{"status:", "verify", "verified", "verification", "grand theft auto", "gta ", "gta,", "hd universe", "hd continuity", "3d-universe", "3d universe", "characters speak", "do not ", "provisional", "unverified", "canon", "developer", "dataset", "draft", "`", "simulation guidance", "official material", "rockstar", "proposed", "not official", "must not be injected", "do not inject", "see ../", "this file"}

func loreMetaLine(l string) bool {
	low := strings.ToLower(l)
	for _, w := range loreMetaWords {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// loreCleanSentences: a paragraph without its developer-facing sentences.
func loreCleanSentences(p string) string {
	parts := regexp.MustCompile(`(?:[.!?])\s+`).Split(p, -1)
	var keep []string
	for _, s := range parts {
		s = strings.TrimSpace(s)
		if s != "" && !loreMetaLine(s) {
			keep = append(keep, strings.TrimRight(s, ".")+".")
		}
	}
	return strings.Join(keep, " ")
}

func loreWords(s string) []string {
	var out []string
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.Trim(w, ".,:;()")
		if len(w) > 4 && !stopWordsVN[w] {
			out = append(out, w)
		}
	}
	return out
}

func loreSlug(s string) string {
	return strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(s), "_"), "_")
}

func loreStripParen(s string) string {
	return strings.TrimSpace(regexp.MustCompile(`\s*\(.*?\)`).ReplaceAllString(s, ""))
}

func loreParen(s string) string {
	if m := regexp.MustCompile(`\((.*?)\)`).FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// loreAcronym: "VCPD" from "Vice City Police Department (VCPD)", lower case.
func loreAcronym(s string) string {
	if p := loreParen(s); p != "" && strings.ToUpper(p) == p && len(p) <= 6 {
		return strings.ToLower(p)
	}
	return ""
}

func trimLore(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	if i := strings.LastIndexAny(cut, ".;"); i > n/2 {
		return cut[:i+1]
	}
	return strings.TrimSpace(cut) + "..."
}

// loreStatusInfo: for the dashboard.
func loreStatusInfo() map[string]any {
	l := loreList()
	cats := map[string]int{}
	for _, e := range l {
		cats[e.Category]++
	}
	loreMu.Lock()
	src := loreSource
	loreMu.Unlock()
	return map[string]any{"records": len(l), "source": src, "categories": cats, "folder": loreDir(), "budget": C().KnowledgeBudget, "enabled": C().LoreEnabled}
}

var _ = math.Max
