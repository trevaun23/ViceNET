package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The voices in your Inworld / ElevenLabs account (2.0.6): list them, import them into ViceNet's voice library
// (so NPCs whose speech pattern fits get them, like the voices ViceNet designed), and delete many at once.
//
// How importing works: the account's voice list comes with a name, a description and (ElevenLabs) labels such as
// gender, age and accent. ViceNet reads sex, age and accent from those and keeps the description's words, the
// same way it describes the voices it designs. Each new NPC is then matched against the whole library (Settings →
// Voice cloning sets how close a fit must be); only when nothing fits is a new voice designed.

type AccountVoice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"` // inworld: SYSTEM / IVC (instant clone) / TVD (designed) / PVC; elevenlabs: premade, cloned, generated...
	Gender      string `json:"gender,omitempty"`
	AgeGroup    string `json:"age_group,omitempty"`
	Accent      string `json:"accent,omitempty"`
	Lang        string `json:"lang,omitempty"`
	PreviewURL  string `json:"preview_url,omitempty"`
	Mine        bool   `json:"mine"` // made in the account (cloned/designed), not a stock voice
	InLibrary   bool   `json:"in_library"`
	MadeByVN    bool   `json:"made_by_vicenet"`
	Deletable   bool   `json:"deletable"`
}

func providerDo(provider, method, path string) ([]byte, error) {
	switch provider {
	case "inworld":
		return providerReq(provider, method, inworldBase()+path)
	case "elevenlabs":
		return providerReq(provider, method, elevenBase()+path)
	}
	return nil, errors.New("only Inworld and ElevenLabs")
}

// providerReq: one authenticated call to the provider at a full URL.
func providerReq(provider, method, url string) ([]byte, error) {
	key := ttsKey(provider)
	if provider != "inworld" && provider != "elevenlabs" {
		return nil, errors.New("only Inworld and ElevenLabs")
	}
	if key == "" {
		return nil, fmt.Errorf("no %s API key (API Keys page)", provider)
	}
	req, _ := http.NewRequest(method, url, nil)
	if provider == "inworld" {
		if !strings.HasPrefix(key, "Basic ") {
			key = "Basic " + key
		}
		req.Header.Set("Authorization", key)
	} else {
		req.Header.Set("xi-api-key", key)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
	}
	return raw, nil
}

// accountVoices (2.0.13): the whole list, page by page (both providers page their lists; before this only the first
// page was read). progress, if set, is told how many have been read so far.
func accountVoices(provider string, progress func(read, page int)) ([]AccountVoice, error) {
	dvMu.Lock()
	loadDesigned()
	have := map[string]bool{}
	inLib := map[string]bool{}
	for _, v := range dvVoices {
		if v.Provider == provider {
			inLib[v.VoiceID] = true
			if v.Kind != "imported" {
				have[v.VoiceID] = true
			}
		}
	}
	dvMu.Unlock()
	var out []AccountVoice
	switch provider {
	case "inworld":
		token := ""
		for page := 1; page <= 50; page++ {
			path := "/voices/v1/voices?pageSize=500"
			if token != "" {
				path += "&pageToken=" + neturl.QueryEscape(token)
			}
			raw, err := providerDo(provider, "GET", path)
			if err != nil {
				if page > 1 {
					break // keep what was read
				}
				return nil, err
			}
			var r struct {
				Voices []struct {
					VoiceID      string   `json:"voiceId"`
					DisplayName  string   `json:"displayName"`
					Description  string   `json:"description"`
					Source       string   `json:"source"`
					Tags         []string `json:"tags"`
					Gender       string   `json:"gender"`
					AgeGroup     string   `json:"ageGroup"`
					LangCode     string   `json:"langCode"`
					LanguageCode string   `json:"languageCode"`
				} `json:"voices"`
				Next string `json:"nextPageToken"`
			}
			if err := json.Unmarshal(raw, &r); err != nil {
				return nil, fmt.Errorf("Inworld's voice list didn't parse: %v", err)
			}
			for _, v := range r.Voices {
				src := strings.ToUpper(strings.TrimSpace(v.Source))
				mine := src == "IVC" || src == "TVD" || src == "PVC" || strings.Contains(v.VoiceID, "__")
				kind := map[string]string{"SYSTEM": "system", "IVC": "instant clone", "TVD": "designed", "PVC": "pro clone", "OTHER": "other"}[src]
				if kind == "" {
					kind = firstNonEmpty(strings.ToLower(src), map[bool]string{true: "custom", false: "system"}[mine])
				}
				desc := strings.TrimSpace(v.Description + " " + strings.Join(v.Tags, " "))
				out = append(out, AccountVoice{ID: v.VoiceID, Name: firstNonEmpty(v.DisplayName, v.VoiceID), Description: desc, Kind: kind,
					Gender: strings.ToLower(v.Gender), AgeGroup: strings.ToLower(v.AgeGroup), Accent: firstNonEmpty(accentOf(desc), voiceNameHints(firstNonEmpty(v.DisplayName, v.VoiceID)).Accent), Lang: firstNonEmpty(v.LangCode, v.LanguageCode),
					Mine: mine, InLibrary: inLib[v.VoiceID], MadeByVN: have[v.VoiceID], Deletable: mine})
			}
			if progress != nil {
				progress(len(out), page)
			}
			if r.Next == "" || len(r.Voices) == 0 {
				break
			}
			token = r.Next
		}
	case "elevenlabs":
		token := ""
		for page := 1; page <= 100; page++ {
			url := "https://api.elevenlabs.io/v2/voices?page_size=100&include_total_count=true"
			if token != "" {
				url += "&next_page_token=" + neturl.QueryEscape(token)
			}
			raw, err := providerReq(provider, "GET", url)
			if err != nil {
				if page > 1 {
					break
				}
				// older keys / proxies: the v1 list (one page, everything)
				raw, err = providerDo(provider, "GET", "/voices")
				if err != nil {
					return nil, err
				}
				token = ""
			}
			var r struct {
				Voices []struct {
					VoiceID     string            `json:"voice_id"`
					Name        string            `json:"name"`
					Category    string            `json:"category"`
					Description string            `json:"description"`
					Labels      map[string]string `json:"labels"`
					PreviewURL  string            `json:"preview_url"`
				} `json:"voices"`
				HasMore bool   `json:"has_more"`
				Next    string `json:"next_page_token"`
			}
			if err := json.Unmarshal(raw, &r); err != nil {
				return nil, fmt.Errorf("ElevenLabs' voice list didn't parse: %v", err)
			}
			for _, v := range r.Voices {
				var lab []string
				for k, x := range v.Labels {
					lab = append(lab, k+": "+x)
				}
				sort.Strings(lab)
				desc := strings.TrimSpace(v.Description + " " + strings.Join(lab, ", "))
				mine := v.Category != "premade" && v.Category != ""
				out = append(out, AccountVoice{ID: v.VoiceID, Name: v.Name, Description: desc, Kind: firstNonEmpty(v.Category, "voice"),
					Gender: strings.ToLower(v.Labels["gender"]), AgeGroup: strings.ToLower(v.Labels["age"]), Accent: firstNonEmpty(v.Labels["accent"], accentOf(desc), voiceNameHints(v.Name).Accent),
					PreviewURL: v.PreviewURL, Mine: mine, InLibrary: inLib[v.VoiceID], MadeByVN: have[v.VoiceID], Deletable: mine})
			}
			if progress != nil {
				progress(len(out), page)
			}
			if !r.HasMore || r.Next == "" || len(r.Voices) == 0 {
				break
			}
			token = r.Next
		}
	default:
		return nil, errors.New("only Inworld and ElevenLabs")
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Mine != out[j].Mine {
			return out[i].Mine
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

var ageNumRe = regexp.MustCompile(`\b(\d{2})\b`)

// voiceSexAge: sex and age from the provider's own fields first, then the name and description.
func voiceSexAge(v AccountVoice) (bool, int) {
	low := " " + strings.ToLower(v.Name+". "+v.Description) + " "
	male := !strings.Contains(low, "female") && !strings.Contains(low, " woman") && !strings.Contains(low, " girl") && !strings.Contains(low, " lady")
	if h := voiceNameHints(v.Name); h.Sex != "" { // (2.0.32) a name like femaleuniquedelphine_en_us
		male = h.Sex == "male"
	}
	switch v.Gender {
	case "male", "man":
		male = true
	case "female", "woman":
		male = false
	}
	age := 35
	switch {
	case strings.Contains(low, "young") || strings.Contains(low, "teen"):
		age = 23
	case strings.Contains(low, "middle"):
		age = 45
	case strings.Contains(low, " old") || strings.Contains(low, "elder") || strings.Contains(low, "senior"):
		age = 66
	}
	switch strings.ReplaceAll(v.AgeGroup, " ", "_") {
	case "young":
		age = 24
	case "middle_aged":
		age = 44
	case "elderly", "old":
		age = 67
	}
	if m := ageNumRe.FindStringSubmatch(low); m != nil {
		if a, _ := strconv.Atoi(m[1]); a >= 16 && a <= 90 {
			age = a
		}
	}
	return male, age
}

// The import job (2.0.13): runs in the background, the dashboard polls it.
type ImportedRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Male   bool   `json:"male"`
	Age    int    `json:"age"`
	Accent string `json:"accent,omitempty"`
	Status string `json:"status"` // imported | already | skipped | failed
	Why    string `json:"why,omitempty"`
}

type ImportJob struct {
	Provider string        `json:"provider"`
	Scope    string        `json:"scope"`
	Running  bool          `json:"running"`
	Phase    string        `json:"phase"`
	Read     int           `json:"read"`  // voices in the account
	Total    int           `json:"total"` // the ones this run looks at (scope)
	Done     int           `json:"done"`
	Imported int           `json:"imported"`
	Already  int           `json:"already"`
	Skipped  int           `json:"skipped"`
	Failed   int           `json:"failed"`
	Error    string        `json:"error,omitempty"`
	Started  time.Time     `json:"started"`
	Finished time.Time     `json:"finished,omitempty"`
	Rows     []ImportedRow `json:"rows"`
	Library  int           `json:"library"` // voices from this provider in the library after the run
}

var (
	impMu  sync.Mutex
	impJob = map[string]*ImportJob{}
)

func importStatus(provider string) ImportJob {
	impMu.Lock()
	defer impMu.Unlock()
	if j := impJob[provider]; j != nil {
		c := *j
		c.Rows = append([]ImportedRow(nil), j.Rows...)
		return c
	}
	return ImportJob{Provider: provider, Phase: "idle"}
}

func impSet(provider string, f func(j *ImportJob)) {
	impMu.Lock()
	if j := impJob[provider]; j != nil {
		f(j)
	}
	impMu.Unlock()
}

// startImport: scope "mine" (voices made in the account), "all", or "selected" (ids).
func startImport(provider, scope string, ids []string) error {
	if provider != "inworld" && provider != "elevenlabs" {
		return errors.New("only Inworld and ElevenLabs")
	}
	if ttsKey(provider) == "" {
		return fmt.Errorf("no %s API key (API Keys page)", provider)
	}
	impMu.Lock()
	if j := impJob[provider]; j != nil && j.Running {
		impMu.Unlock()
		return errors.New("an import from " + provider + " is already running")
	}
	impJob[provider] = &ImportJob{Provider: provider, Scope: scope, Running: true, Phase: "Reading the voice list…", Started: time.Now()}
	impMu.Unlock()
	go runImport(provider, scope, ids)
	return nil
}

func runImport(provider, scope string, ids []string) {
	defer func() {
		if r := recover(); r != nil {
			impSet(provider, func(j *ImportJob) {
				j.Running, j.Error, j.Phase, j.Finished = false, fmt.Sprint(r), "failed", time.Now()
			})
		}
	}()
	list, err := accountVoices(provider, func(read, page int) {
		impSet(provider, func(j *ImportJob) {
			j.Phase = fmt.Sprintf("Reading the voice list… page %d, %d voices so far", page, read)
		})
	})
	if err != nil {
		logf("voice import (%s): %v", provider, err)
		impSet(provider, func(j *ImportJob) { j.Running, j.Error, j.Phase, j.Finished = false, err.Error(), "failed", time.Now() })
		return
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	considered := 0
	for _, v := range list {
		if (scope == "selected" && want[v.ID]) || (scope == "mine" && v.Mine) || scope == "all" {
			considered++
		}
	}
	impSet(provider, func(j *ImportJob) {
		j.Read, j.Total, j.Phase = len(list), considered, "Reading the names in the voices' names…"
	})
	{ // (2.0.33) human names in the voice names: a man's or a woman's (the Meta model), before sex is decided
		var names []string
		for _, v := range list {
			if (scope == "selected" && want[v.ID]) || (scope == "mine" && v.Mine) || scope == "all" {
				names = append(names, v.Name)
			}
		}
		learnNameSexes(names)
	}
	impSet(provider, func(j *ImportJob) { j.Phase = "Adding voices to the library…" })
	dvMu.Lock()
	loadDesigned()
	fixLibrarySexesLocked(provider)
	inLib := map[string]bool{}
	for _, v := range dvVoices {
		if v.Provider == provider {
			inLib[v.VoiceID] = true
		}
	}
	var rows []ImportedRow
	imported, already, skipped, failed, leftOut := 0, 0, 0, 0, 0
	for _, v := range list {
		male, age := voiceSexAge(v)
		row := ImportedRow{ID: v.ID, Name: v.Name, Kind: v.Kind, Male: male, Age: age, Accent: v.Accent}
		switch {
		case v.ID == "":
			row.Status, row.Why = "failed", "no voice id"
			failed++
		case scope == "selected" && !want[v.ID]:
			leftOut++
			continue // not picked: stays out of the results
		case scope == "mine" && !v.Mine:
			leftOut++
			continue
		case inLib[v.ID]:
			row.Status = "already"
			already++
		case v.Lang != "" && !strings.HasPrefix(strings.ToLower(v.Lang), "en"):
			row.Status, row.Why = "skipped", "not an English voice ("+v.Lang+")"
			skipped++
		default:
			desc := strings.TrimSpace(v.Name + ". " + v.Description)
			dvVoices = append(dvVoices, DesignedVoice{Provider: provider, VoiceID: v.ID, Prompt: desc, Male: male, Age: age, Accent: firstNonEmpty(v.Accent, accentOf(desc)),
				Words: styleWords(desc), For: v.Name, Made: time.Now(), Kind: "imported", Style: desc, PreviewURL: v.PreviewURL})
			inLib[v.ID] = true
			row.Status = "imported"
			imported++
		}
		rows = append(rows, row)
		im, al, sk, fa := imported, already, skipped, failed
		impSet(provider, func(j *ImportJob) { j.Done, j.Imported, j.Already, j.Skipped, j.Failed = len(rows), im, al, sk, fa })
	}
	if imported > 0 {
		dvFull[provider] = false
		saveDesignedLocked()
	}
	lib := 0
	for _, v := range dvVoices {
		if v.Provider == provider {
			lib++
		}
	}
	dvMu.Unlock()
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Status == "imported" && rows[j].Status != "imported" })
	msg := fmt.Sprintf("voice import (%s, %s): %d voices in the account, %d left out by the choice, %d imported, %d already in the library, %d skipped, %d failed; library now has %d %s voices",
		provider, scope, len(list), leftOut, imported, already, skipped, failed, lib, provider)
	logf("%s", msg)
	docWrite("voices", msg)
	impSet(provider, func(j *ImportJob) {
		j.Running, j.Finished, j.Rows, j.Library = false, time.Now(), rows, lib
		j.Done, j.Imported, j.Already, j.Skipped, j.Failed = len(rows), imported, already, skipped, failed
		j.Phase = "done"
	})
}

// removeFromLibrary: takes voices out of ViceNet's library (and their assignments) without touching the account.
func removeFromLibrary(provider string, ids []string) int {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	keep := dvVoices[:0]
	n := 0
	for _, v := range dvVoices {
		if v.Provider == provider && set[v.VoiceID] {
			n++
			continue
		}
		keep = append(keep, v)
	}
	dvVoices = keep
	for k, a := range dvAssign {
		if set[a.VoiceID] && strings.HasPrefix(k, provider+"|") {
			delete(dvAssign, k)
		}
	}
	dvFull[provider] = false
	saveDesignedLocked()
	return n
}

// deleteAccountVoices: deletes these voices from the account, and from ViceNet's library and assignments.
func deleteAccountVoices(provider string, ids []string) (int, []string) {
	var errs []string
	done := 0
	for _, id := range ids {
		path := "/voices/v1/voices/" + id
		if provider == "elevenlabs" {
			path = "/voices/" + id
		}
		if _, err := providerDo(provider, "DELETE", path); err != nil {
			errs = append(errs, id+": "+err.Error())
			continue
		}
		done++
		dvMu.Lock()
		loadDesigned()
		keep := dvVoices[:0]
		for _, v := range dvVoices {
			if !(v.Provider == provider && v.VoiceID == id) {
				keep = append(keep, v)
			}
		}
		dvVoices = keep
		for k, a := range dvAssign {
			if a.VoiceID == id && strings.HasPrefix(k, provider+"|") {
				delete(dvAssign, k)
			}
		}
		dvFull[provider] = false
		saveDesignedLocked()
		dvMu.Unlock()
		time.Sleep(150 * time.Millisecond)
	}
	return done, errs
}

func voiceAccountAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/voices/account", func(w http.ResponseWriter, r *http.Request) {
		list, err := accountVoices(r.URL.Query().Get("provider"), nil)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if list == nil {
			list = []AccountVoice{}
		}
		writeJSON(w, list)
	})
	mux.HandleFunc("GET /api/voices/account/import", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, importStatus(r.URL.Query().Get("provider")))
	})
	mux.HandleFunc("POST /api/voices/account/import", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider string
			Scope    string
			IDs      []string `json:"ids"`
		}
		_ = readJSON(r, &in)
		if in.Scope == "" {
			in.Scope = "mine"
		}
		if err := startImport(in.Provider, in.Scope, in.IDs); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, importStatus(in.Provider))
	})
	mux.HandleFunc("POST /api/voices/library/remove", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider string
			IDs      []string `json:"ids"`
		}
		_ = readJSON(r, &in)
		writeJSON(w, map[string]any{"removed": removeFromLibrary(in.Provider, in.IDs)})
	})
	mux.HandleFunc("POST /api/voices/account/delete", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider string
			IDs      []string `json:"ids"`
		}
		_ = readJSON(r, &in)
		n, errs := deleteAccountVoices(in.Provider, in.IDs)
		logf("voice delete (%s): %d deleted, %d failed", in.Provider, n, len(errs))
		writeJSON(w, map[string]any{"deleted": n, "errors": errs})
	})
}

// fixLibrarySexesLocked (2.0.33, dvMu held): voices already in the library are corrected by what their names say
// (female/male, a woman's or man's name) - they kept the sex the pitch gave them before.
func fixLibrarySexesLocked(provider string) int {
	n := 0
	for i := range dvVoices {
		v := &dvVoices[i]
		if v.Provider != provider || v.Kind != "imported" {
			continue
		}
		if h := voiceNameHints(v.For); h.Sex != "" && v.Male != (h.Sex == "male") {
			v.Male = h.Sex == "male"
			n++
		}
	}
	if n > 0 {
		saveDesignedLocked()
		logf("voice library (%s): %d voices' sex corrected from their names", provider, n)
	}
	return n
}
