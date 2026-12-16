package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// (2.1.15) The Voices & Cloning page: deleting many voices at once in every area (recordings, clones, the voice
// library, overrides, Piper voices), and when each thing was made.

// ---- when each clone was made (clones.json only holds the voice id; clones made before 2.1.15 have no time)

var cloneAt = map[string]time.Time{} // "provider|sampleKey" -> when it was cloned (cloneMu)

func cloneTimesFile() string { return filepath.Join(voicesDir(), "clone_times.json") }

func loadCloneTimes() {
	b, err := os.ReadFile(cloneTimesFile())
	if err != nil {
		return
	}
	cloneMu.Lock()
	_ = json.Unmarshal(b, &cloneAt)
	cloneMu.Unlock()
}

func saveCloneTimes() {
	cloneMu.Lock()
	b, _ := json.MarshalIndent(cloneAt, "", "  ")
	cloneMu.Unlock()
	_ = os.WriteFile(cloneTimesFile(), b, 0o644)
}

// fileTimes: each file's modified time, and the earliest and latest of them.
func fileTimes(files []string) (map[string]time.Time, time.Time, time.Time) {
	m := map[string]time.Time{}
	var first, last time.Time
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		t := st.ModTime()
		m[filepath.Base(f)] = t
		if first.IsZero() || t.Before(first) {
			first = t
		}
		if t.After(last) {
			last = t
		}
	}
	return m, first, last
}

// ---- deleting

var hexVoiceRe = regexp.MustCompile(`^[0-9A-F]{8}$`)

// refKeyVariants: a reference key as the page shows it (npc:pc_X, from the file name) and as clones are kept (npc:pc:X).
func refKeyVariants(k string) []string {
	out := []string{k}
	if rest, ok := strings.CutPrefix(k, "npc:"); ok && strings.Contains(rest, "_") && !strings.Contains(rest, ":") {
		out = append(out, "npc:"+strings.Replace(rest, "_", ":", 1))
	}
	return out
}

// deleteRecordings: every recording behind a reference key.
func deleteRecordings(key string) error {
	switch {
	case strings.HasPrefix(key, "game:"):
		h := strings.ToUpper(strings.TrimPrefix(key, "game:"))
		if !hexVoiceRe.MatchString(h) {
			return fmt.Errorf("bad game voice %q", key)
		}
		return os.RemoveAll(filepath.Join(voicesDir(), "game", h))
	case strings.HasPrefix(key, "npc:"):
		p := filepath.Join(voicesDir(), "npc", filepath.Base(npcFileKey(strings.TrimPrefix(key, "npc:")))+".wav")
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return fmt.Errorf("unknown reference %q", key)
}

// cloneIDs: the cloned voice ids behind a reference key, per provider.
func cloneIDs(key string, providers []string) map[string][]string {
	out := map[string][]string{}
	cloneMu.Lock()
	defer cloneMu.Unlock()
	for _, k := range refKeyVariants(key) {
		for _, pv := range providers {
			if id := clones[pv+"|"+k]; id != "" {
				out[pv] = append(out[pv], id)
			}
		}
	}
	return out
}

type bulkVoiceIn struct {
	Area string `json:"area"` // refs | library | game | piper
	// refs: reference keys (game:HEX, npc:KEY); what to delete
	Keys       []string `json:"keys"`
	Recordings bool     `json:"recordings"`
	Clones     []string `json:"clones"`  // providers whose clones are forgotten
	Account    bool     `json:"account"` // also delete those clones / library voices from the provider account
	// library: voices in the voice library
	Items []struct {
		Provider string `json:"provider"`
		ID       string `json:"id"`
	} `json:"items"`
	// game: game voice rows
	Hashes   []string `json:"hashes"`
	Override bool     `json:"override"`
	Reset    bool     `json:"reset"` // the people with that game voice get a new voice
	// piper: voice model names
	Names []string `json:"names"`
}

func bulkVoiceDelete(in bulkVoiceIn) (map[string]int, []string) {
	n := map[string]int{}
	var errs []string
	switch in.Area {
	case "refs":
		account := map[string][]string{}
		for _, k := range in.Keys {
			if len(in.Clones) > 0 {
				for pv, ids := range cloneIDs(k, in.Clones) {
					account[pv] = append(account[pv], ids...)
				}
				for _, pv := range in.Clones {
					for _, kk := range refKeyVariants(k) {
						cloneMu.Lock()
						_, had := clones[pv+"|"+kk]
						delete(cloneAt, pv+"|"+kk)
						cloneMu.Unlock()
						forgetClone(pv, kk)
						if had {
							n["clones"]++
						}
					}
				}
			}
			if in.Recordings {
				if err := deleteRecordings(k); err != nil {
					errs = append(errs, k+": "+err.Error())
				} else {
					n["recordings"]++
				}
			}
		}
		saveCloneTimes()
		if in.Account {
			for pv, ids := range account {
				d, e := deleteAccountVoices(pv, ids)
				n["account"] += d
				errs = append(errs, e...)
			}
		}
	case "library":
		by := map[string][]string{}
		for _, it := range in.Items {
			by[it.Provider] = append(by[it.Provider], it.ID)
		}
		for pv, ids := range by {
			if in.Account {
				d, e := deleteAccountVoices(pv, ids) // also takes them out of the library
				n["account"] += d
				errs = append(errs, e...)
			}
			n["library"] += removeFromLibrary(pv, ids)
		}
	case "game":
		set := map[string]bool{}
		for _, h := range in.Hashes {
			set[strings.ToUpper(h)] = true
		}
		if in.Override {
			updateConfig(func(c *Config) {
				for h := range set {
					if c.VoiceOverrides[h] != "" {
						delete(c.VoiceOverrides, h)
						n["overrides"]++
					}
				}
			})
		}
		if in.Reset {
			eng := C().TTSEngine
			for _, nn := range allNPCs() {
				if set[voiceHex(nn)] {
					forgetDesigned(eng, nn.Key) // their kept voice and their designed/matched voice go
					n["people"]++
				}
			}
		}
	case "piper":
		for _, name := range in.Names {
			name = filepath.Base(name)
			p := filepath.Join(piperDir(), "voices", name+".onnx")
			if !fileExists(p) {
				errs = append(errs, name+": not found")
				continue
			}
			_ = os.Remove(p + ".json")
			if err := os.Remove(p); err != nil {
				errs = append(errs, name+": "+err.Error())
				continue
			}
			n["piper"]++
		}
	default:
		errs = append(errs, "unknown area "+in.Area)
	}
	logf("voices deleted (%s): %v; %d errors", in.Area, n, len(errs))
	return n, errs
}

func webVoiceDelete(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/voices/bulk-delete", func(w http.ResponseWriter, r *http.Request) {
		var in bulkVoiceIn
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad request")
			return
		}
		n, errs := bulkVoiceDelete(in)
		ok(w, map[string]any{"done": n, "errors": errs})
	})
}
