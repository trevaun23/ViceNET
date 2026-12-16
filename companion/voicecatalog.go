package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Cataloguing account voices (2.0.15). The voices already in your Inworld / ElevenLabs account that ViceNet
// doesn't know yet get what every ViceNet voice has: a sex, an age, an accent, a short description and a speech
// style (how that voice talks: "raspy, slow, street-smart Miami drawl"). That's what NPCs are matched on: an NPC
// whose speech style fits gets the voice. The dashboard walks you through it in a window:
//   1. read the account (every page) and show what's there, what ViceNet already has, what's new;
//   2. the AI writes the description and speech style for the ones you pick, from the voice's name, the
//      provider's description, tags and labels (in batches; you watch it go);
//   3. you check and edit what it wrote, untick any you don't want;
//   4. import: they join ViceNet's voice library, ready to be matched to NPCs.
// Voices can be deleted from the account in the same window.

type VoiceDraft struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Kind        string      `json:"kind"`
	Male        bool        `json:"male"`
	Age         int         `json:"age"`
	Accent      string      `json:"accent"`
	Style       string      `json:"style"`       // the speech style NPCs are matched on
	Description string      `json:"description"` // what the voice sounds like
	Source      string      `json:"source"`      // ai | guess
	PreviewURL  string      `json:"preview_url,omitempty"`
	Original    string      `json:"original,omitempty"` // the provider's own description / labels
	Sound       *VoiceSound `json:"sound,omitempty"`    // 2.0.21: what listening to it found
}

type DescribeJob struct {
	Provider string       `json:"provider"`
	Running  bool         `json:"running"`
	Phase    string       `json:"phase"`
	Total    int          `json:"total"`
	Done     int          `json:"done"`
	Error    string       `json:"error,omitempty"`
	Drafts   []VoiceDraft `json:"drafts"`
	Started  time.Time    `json:"started"`
	Finished time.Time    `json:"finished,omitempty"`
}

var (
	dscMu  sync.Mutex
	dscJob = map[string]*DescribeJob{}
)

func describeStatus(provider string) DescribeJob {
	dscMu.Lock()
	defer dscMu.Unlock()
	if j := dscJob[provider]; j != nil {
		c := *j
		c.Drafts = append([]VoiceDraft(nil), j.Drafts...)
		return c
	}
	return DescribeJob{Provider: provider, Phase: "idle"}
}

func startDescribe(provider string, ids []string) error { return startDescribeL(provider, ids, true) }

func startDescribeL(provider string, ids []string, listen bool) error {
	if len(ids) == 0 {
		return errors.New("pick at least one voice")
	}
	dscMu.Lock()
	if j := dscJob[provider]; j != nil && j.Running {
		dscMu.Unlock()
		return errors.New("already describing voices for " + provider)
	}
	dscJob[provider] = &DescribeJob{Provider: provider, Running: true, Phase: "Reading your voices…", Total: len(ids), Started: time.Now()}
	dscMu.Unlock()
	go func() {
		manualAI.Add(1) // started from the dashboard: runs while the game is paused or closed
		defer manualAI.Add(-1)
		defer func() {
			if r := recover(); r != nil {
				dscSet(provider, func(j *DescribeJob) { j.Running, j.Error, j.Finished = false, fmt.Sprint(r), time.Now() })
			}
		}()
		runDescribe(provider, ids, listen)
	}()
	return nil
}

func dscSet(provider string, f func(j *DescribeJob)) {
	dscMu.Lock()
	if j := dscJob[provider]; j != nil {
		f(j)
	}
	dscMu.Unlock()
}

func runDescribe(provider string, ids []string, listen bool) {
	list, err := accountVoices(provider, nil)
	if err != nil {
		dscSet(provider, func(j *DescribeJob) {
			j.Running, j.Error, j.Phase, j.Finished = false, err.Error(), "failed", time.Now()
		})
		return
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var pick []AccountVoice
	for _, v := range list {
		if want[v.ID] {
			pick = append(pick, v)
		}
	}
	dscSet(provider, func(j *DescribeJob) { j.Total = len(pick) })
	{ // (2.0.33) the human names in the voices' names and tags, man's or woman's (the Meta model)
		var names []string
		for _, v := range pick {
			names = append(names, v.Name)
		}
		dscSet(provider, func(j *DescribeJob) { j.Phase = "Reading the names in the voices' names" })
		learnNameSexes(names)
	}
	const batch = 12
	useAI := roleUsable(charRole())
	for i := 0; i < len(pick); i += batch {
		end := min(i+batch, len(pick))
		part := pick[i:end]
		b, n := i/batch+1, (len(pick)+batch-1)/batch
		dscSet(provider, func(j *DescribeJob) {
			j.Phase = fmt.Sprintf("The AI is listening to the names and descriptions: batch %d of %d (%d voices)", b, n, len(part))
		})
		// (2.0.21) listen first: each voice says a test line, ViceNet measures it (and a Listening model hears it)
		sounds := map[string]*VoiceSound{}
		if listen {
			var smu sync.Mutex
			sem := make(chan struct{}, 3)
			var wg sync.WaitGroup
			done := 0
			for _, v := range part {
				wg.Add(1)
				sem <- struct{}{}
				go func(v AccountVoice) {
					defer wg.Done()
					defer func() { <-sem }()
					vs, lerr := listenToVoice(provider, v)
					smu.Lock()
					if lerr == nil {
						sounds[v.ID] = &vs
					} else {
						logf("voice catalogue (%s): couldn't voice %s: %v", provider, v.Name, lerr)
					}
					done++
					d := done
					smu.Unlock()
					dscSet(provider, func(j *DescribeJob) {
						j.Phase = fmt.Sprintf("Listening to each voice: batch %d of %d, %d of %d voices heard", b, n, d, len(part))
					})
				}(v)
			}
			wg.Wait()
			dscSet(provider, func(j *DescribeJob) {
				j.Phase = fmt.Sprintf("Writing descriptions from what was heard: batch %d of %d", b, n)
			})
		}
		var drafts []VoiceDraft
		if useAI {
			drafts, err = aiDescribeVoices(part, sounds)
			if err != nil {
				logf("voice catalogue (%s): AI batch %d failed: %v (guessed instead)", provider, b, err)
			}
		}
		got := map[string]VoiceDraft{}
		for _, d := range drafts {
			got[d.ID] = d
		}
		for _, v := range part {
			d, ok := got[v.ID]
			if !ok || d.Style == "" {
				d = guessDraft(v)
			}
			d.ID, d.Name, d.Kind, d.PreviewURL, d.Original = v.ID, v.Name, v.Kind, v.PreviewURL, truncate(v.Description, 300)
			if d.Accent == "" {
				d.Accent = v.Accent
			}
			if vs := sounds[v.ID]; vs != nil {
				d.Sound = vs
				switch {
				case vs.HeardMale != nil:
					d.Male = *vs.HeardMale
				case vs.Sex == "male":
					d.Male = true
				case vs.Sex == "female":
					d.Male = false
				}
				if vs.HeardAge >= 16 && vs.HeardAge <= 95 {
					d.Age = vs.HeardAge
				} else if d.Age < 16 || d.Age > 95 {
					d.Age = ageFromBand(vs.AgeBand, 0)
				}
				if vs.HeardAccnt != "" && (d.Accent == "" || d.Source == "guess") {
					d.Accent = vs.HeardAccnt
				}
				if vs.HeardStyle != "" && (d.Style == "" || d.Source == "guess") {
					d.Style = vs.HeardStyle
				}
				if vs.Heard != "" && (d.Description == "" || d.Source == "guess") {
					d.Description = vs.Heard
				}
				if d.Source == "guess" {
					d.Source = "listened"
				} else {
					d.Source = "listened+ai"
				}
			}
			if d.Age < 16 || d.Age > 95 {
				_, d.Age = voiceSexAge(v)
			}
			// (2.0.32) the name decides over the pitch: female/male, a first name, a locale code (en_us)
			if h := voiceNameHints(v.Name); h.Sex != "" || h.Accent != "" {
				if h.Sex != "" {
					d.Male = h.Sex == "male"
				}
				if h.Accent != "" {
					d.Accent = h.Accent
				}
				if d.Source == "guess" && len(h.Words) > 0 {
					d.Style = strings.TrimSpace(strings.Join(h.Words, ", ") + "; " + d.Style)
				}
			}
			dd := d
			dscSet(provider, func(j *DescribeJob) { j.Drafts = append(j.Drafts, dd); j.Done = len(j.Drafts) })
		}
	}
	logf("voice catalogue (%s): %d voices described, ready to review", provider, len(pick))
	dscSet(provider, func(j *DescribeJob) { j.Running, j.Phase, j.Finished = false, "ready", time.Now() })
}

// guessDraft: without the AI, from the provider's own fields.
func guessDraft(v AccountVoice) VoiceDraft {
	male, age := voiceSexAge(v)
	desc := strings.TrimSpace(v.Description)
	if desc == "" {
		desc = v.Name
	}
	acc := v.Accent
	if h := voiceNameHints(v.Name); acc == "" && h.Accent != "" {
		acc = h.Accent // (2.0.32) en_us in the name: American
	}
	return VoiceDraft{Male: male, Age: age, Accent: acc, Style: truncate(desc, 160), Description: desc, Source: "guess"}
}

// aiDescribeVoices: one call for a batch.
func aiDescribeVoices(vs []AccountVoice, sounds map[string]*VoiceSound) ([]VoiceDraft, error) {
	var b strings.Builder
	for _, v := range vs {
		fmt.Fprintf(&b, "- id %s | name %q | kind %s", v.ID, v.Name, v.Kind)
		if v.Gender != "" {
			fmt.Fprintf(&b, " | gender %s", v.Gender)
		}
		if v.AgeGroup != "" {
			fmt.Fprintf(&b, " | age group %s", v.AgeGroup)
		}
		if v.Accent != "" {
			fmt.Fprintf(&b, " | accent %s", v.Accent)
		}
		if v.Lang != "" {
			fmt.Fprintf(&b, " | language %s", v.Lang)
		}
		if v.Description != "" {
			fmt.Fprintf(&b, " | provider says: %s", truncate(v.Description, 400))
		}
		if h := voiceNameHints(v.Name); h.Sex != "" || h.Accent != "" || len(h.Words) > 0 {
			b.WriteString(" | the NAME says:")
			if h.Sex != "" {
				fmt.Fprintf(&b, " %s (%s);", h.Sex, h.Why)
			}
			if h.Accent != "" {
				fmt.Fprintf(&b, " accent %s;", h.Accent)
			}
			if len(h.Words) > 0 {
				fmt.Fprintf(&b, " %s", strings.Join(h.Words, ", "))
			}
		}
		if so := sounds[v.ID]; so != nil {
			if so.F0 > 0 {
				fmt.Fprintf(&b, " | MEASURED from its audio: median pitch %.0f Hz (%s), pitch movement %.1f semitones", so.F0, so.Sex, so.F0Spread)
				if so.Words != "" {
					fmt.Fprintf(&b, ", sounds %s", so.Words)
				}
			}
			if so.Heard != "" {
				fmt.Fprintf(&b, " | a listener HEARD: %s", so.Heard)
				if so.HeardAge > 0 {
					fmt.Fprintf(&b, " (about %d", so.HeardAge)
					if so.HeardMale != nil {
						fmt.Fprintf(&b, ", %s", map[bool]string{true: "male", false: "female"}[*so.HeardMale])
					}
					if so.HeardAccnt != "" {
						fmt.Fprintf(&b, ", %s accent", so.HeardAccnt)
					}
					b.WriteString(")")
				}
			}
		}
		b.WriteString("\n")
	}
	prompt := "These are text-to-speech voices that will be given to characters in a GTA VI (Vice City, Leonida: Miami/Florida) role-play: locals, hustlers, tourists, cops, rich people, gang members, retirees.\n" +
		"For each voice, write the following. When the NAME says male or female (the words female/male, woman/man, or a first name: Maven and Delphine are women, Marcus a man), that decides male/female over the pitch; a locale code in the name (en_us, en_gb, es_mx...) gives the accent (en_us: American). Otherwise what was MEASURED or HEARD from its audio is the truth about how it sounds (names like \"csv_anjavoice\" say nothing; under about 155 Hz is a man, over about 175 Hz a woman). Use descriptive words in the name (young, eager, deep...) for the style:\n" +
		"- male: true/false; age: a number (best guess);\n- accent: a short accent label (\"Miami Cuban\", \"Southern\", \"New York\", \"British\", \"General American\"...);\n" +
		"- style: the speech style a character with this voice has, 6-14 words, concrete (pace, pitch, texture, attitude, the kind of person): \"slow raspy drawl, tired, streetwise, a smoker's laugh\";\n" +
		"- description: one sentence on how the voice sounds.\nDon't invent things the name and description contradict. Answer with a JSON array only: [{\"id\":\"...\",\"male\":true,\"age\":34,\"accent\":\"...\",\"style\":\"...\",\"description\":\"...\"}]\n\nVoices:\n" + b.String()
	out, err := chatMin(charRole(), []Msg{{Role: "user", Content: prompt}}, "Voice catalogue", 2500)
	if err != nil {
		return nil, err
	}
	out = stripThinking(out)
	i, j := strings.Index(out, "["), strings.LastIndex(out, "]")
	if i < 0 || j <= i {
		return nil, fmt.Errorf("not a JSON list: %s", truncate(out, 120))
	}
	var raw []struct {
		ID          string `json:"id"`
		Male        *bool  `json:"male"`
		Age         int    `json:"age"`
		Accent      string `json:"accent"`
		Style       string `json:"style"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(out[i:j+1]), &raw); err != nil {
		return nil, err
	}
	var ds []VoiceDraft
	for _, r := range raw {
		d := VoiceDraft{ID: r.ID, Age: r.Age, Accent: strings.TrimSpace(r.Accent), Style: strings.TrimSpace(r.Style), Description: strings.TrimSpace(r.Description), Source: "ai"}
		if r.Male != nil {
			d.Male = *r.Male
		}
		ds = append(ds, d)
	}
	return ds, nil
}

// importDrafts: the reviewed voices join the library (an existing entry with the same id is updated).
func importDrafts(provider string, ds []VoiceDraft) (int, int) {
	dvMu.Lock()
	defer dvMu.Unlock()
	loadDesigned()
	added, updated := 0, 0
	for _, d := range ds {
		if d.ID == "" {
			continue
		}
		prompt := strings.TrimSpace(d.Name + ". " + d.Description)
		style := strings.TrimSpace(d.Style)
		v := DesignedVoice{Provider: provider, VoiceID: d.ID, Prompt: prompt, Male: d.Male, Age: d.Age, Accent: d.Accent,
			Words: styleWords(style + " " + d.Description + " " + d.Accent), For: d.Name, Made: time.Now(), Kind: "imported", Style: style, PreviewURL: d.PreviewURL}
		found := false
		for i := range dvVoices {
			if dvVoices[i].Provider == provider && dvVoices[i].VoiceID == d.ID {
				v.Made, v.Preview, v.Samples = dvVoices[i].Made, dvVoices[i].Preview, dvVoices[i].Samples
				if dvVoices[i].Kind != "imported" {
					v.Kind = dvVoices[i].Kind
				}
				dvVoices[i] = v
				found, updated = true, updated+1
				break
			}
		}
		if !found {
			dvVoices = append(dvVoices, v)
			added++
		}
	}
	dvFull[provider] = false
	saveDesignedLocked()
	logf("voice catalogue (%s): %d imported, %d updated", provider, added, updated)
	return added, updated
}

func voiceCatalogAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/voices/account/describe", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, describeStatus(r.URL.Query().Get("provider")))
	})
	mux.HandleFunc("POST /api/voices/account/describe", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider string   `json:"provider"`
			IDs      []string `json:"ids"`
			Listen   *bool    `json:"listen"` // 2.0.21: listen to each voice first (default on)
		}
		_ = readJSON(r, &in)
		if err := startDescribeL(in.Provider, in.IDs, in.Listen == nil || *in.Listen); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, describeStatus(in.Provider))
	})
	mux.HandleFunc("POST /api/voices/account/catalog", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider string       `json:"provider"`
			Voices   []VoiceDraft `json:"voices"`
		}
		if err := readJSON(r, &in); err != nil || in.Provider == "" {
			fail(w, 400, "need provider and voices")
			return
		}
		a, u := importDrafts(in.Provider, in.Voices)
		writeJSON(w, map[string]any{"added": a, "updated": u})
	})
}
