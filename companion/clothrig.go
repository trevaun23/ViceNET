package main

// (2.2.41) Clothing rig compatibility: whose body a piece of clothing is made for, from authoritative data only.
//
// ViceNet ships its own versioned compatibility catalogue (clothcat_1.0.2.1.tsv, built into ViceNet.exe), so it
// no longer depends on Hot-CofVIe being installed: each of the game's clothing items with its internal name, rig,
// category, slots and the protagonists the game lists it for. The rig comes from the internal name:
//
//	GARMENT_S01_TSHIRTCREWNECK_MR1_013_024  -> MR1: the male rig
//	GARMENT_S01_TANKTOPCASUAL_FR1_000_010_703 -> FR1: the female rig
//	COSTUME_S01_AIR_TRAIN_F_001             -> a costume's _F_ token: female (only when it has no MR/FR token)
//
// Checked against the whole catalogue for build 1.0.2.1: every GARMENT_ item carries MR1 or FR1 (no other MR/FR
// numbers occur); 61 costumes carry only _M_ / _F_; 30 items have no internal name at all. A live Hot-CofVIe
// catalogue next to ViceNet (if installed) is read too and adds what the shipped one lacks.
//
// The states: male, female, unisex (verified: only from a native capture of the game's own clothing on someone of
// the other rig, never from words), unknown. Unknown is NOT compatible with everyone: it goes on someone only with
// native evidence that it fits their rig (it was read, as the game put it, on someone with the same rig). A
// garment's description ("shirt", "skirt") never decides a rig.

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed clothcat_1.0.2.1.tsv
var clothCatTSV string

const clothCatVersion = "1.0.2.1-v1"

type rigState string

const (
	rigMale    rigState = "male"
	rigFemale  rigState = "female"
	rigUnisex  rigState = "unisex"
	rigUnknown rigState = "unknown"
)

type clothRecord struct {
	Kit          string   `json:"kit"`
	Name         string   `json:"name,omitempty"` // the full internal component name
	Rig          rigState `json:"rig"`
	RigToken     string   `json:"rig_token,omitempty"` // MR1, FR1, costume _M_ / _F_
	Category     string   `json:"category,omitempty"`
	CategoryName string   `json:"category_name,omitempty"`
	Slots        []string `json:"slots,omitempty"`
	Fits         string   `json:"fits,omitempty"` // the protagonists the game lists it for (L, J)
	Source       string   `json:"source"`
	Version      string   `json:"catalogue_version"`
}

var (
	rigOnce   sync.Once
	rigMu     sync.Mutex
	rigCat    = map[string]*clothRecord{}
	rigStats  = map[string]int{}
	rigTokRe  = regexp.MustCompile(`_((?:M|F)R\d*)_`)
	rigCosRe  = regexp.MustCompile(`_(M|F)_`)
	rigLookup struct {
		Missing map[string]int // kit -> times asked about with no record
	}
)

// rigFromName: the rig an internal name says (MR/FR token, else a costume's _M_ / _F_), and the token.
func rigFromName(name string) (rigState, string) {
	n := strings.ToUpper(name)
	if m := rigTokRe.FindStringSubmatch(n); m != nil {
		if m[1][0] == 'M' {
			return rigMale, m[1]
		}
		return rigFemale, m[1]
	}
	if strings.HasPrefix(n, "COSTUME_") {
		if m := rigCosRe.FindStringSubmatch(n + "_"); m != nil {
			if m[1] == "M" {
				return rigMale, "costume _M_"
			}
			return rigFemale, "costume _F_"
		}
	}
	return rigUnknown, ""
}

func loadRigCatalogue() {
	rigOnce.Do(func() {
		rigMu.Lock()
		defer rigMu.Unlock()
		rigLookup.Missing = map[string]int{}
		for _, l := range strings.Split(clothCatTSV, "\n") {
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			c := strings.Split(l, "\t")
			if len(c) < 7 || len(c[0]) != 8 || !isHex(c[0]) {
				continue
			}
			r := &clothRecord{Kit: strings.ToUpper(c[0]), Name: c[2], Category: c[3], CategoryName: c[4], Slots: strings.Fields(c[5]), Fits: c[6], Source: "ViceNet catalogue " + clothCatVersion, Version: clothCatVersion}
			r.Rig, r.RigToken = rigFromName(r.Name)
			rigCat[r.Kit] = r
			rigStats["shipped"]++
		}
		// a live Hot-CofVIe catalogue adds what the shipped one lacks (a newer game build's items)
		if d := hotCofVIeDir(); d != "" {
			readTSVLines(filepath.Join(d, "catalogue_names.tsv"), func(c []string) {
				if len(c) < 2 || len(c[0]) != 8 || !isHex(c[0]) {
					return
				}
				k := strings.ToUpper(c[0])
				if rigCat[k] == nil {
					r := &clothRecord{Kit: k, Name: strings.TrimSpace(c[1]), Source: "Hot-CofVIe catalogue (installed)", Version: "live"}
					r.Rig, r.RigToken = rigFromName(r.Name)
					if !strings.HasPrefix(strings.ToUpper(r.Name), "GARMENT") && !strings.HasPrefix(strings.ToUpper(r.Name), "COSTUME") {
						return
					}
					rigCat[k] = r
					rigStats["live"]++
				}
			})
		}
		loadRigEvidence()
		for _, r := range rigCat {
			rigStats[string(r.Rig)]++
		}
		logf("clothing rigs: %d items in ViceNet's catalogue %s (%d male, %d female, %d without a rig in their name)", rigStats["shipped"], clothCatVersion, rigStats["male"], rigStats["female"], rigStats["unknown"])
	})
}

func readTSVLines(path string, f func([]string)) {
	fh, err := os.Open(path)
	if err != nil {
		return
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if l := sc.Text(); l != "" && !strings.HasPrefix(l, "#") {
			f(strings.Split(l, "\t"))
		}
	}
}

// clothRec: the catalogue record of a kit (8 or 16 hex), or nil.
func clothRec(kit string) *clothRecord {
	loadRigCatalogue()
	k := kitOf(kit)
	rigMu.Lock()
	defer rigMu.Unlock()
	if r := rigCat[k]; r != nil {
		return r
	}
	if len(rigLookup.Missing) < 2000 {
		rigLookup.Missing[k]++
	}
	return nil
}

// ---------------------------------------------------------------- native evidence (verified unisex, unknown kits)

// rigEvidence: kit -> the rigs the game itself was seen dressing with it (in someone's own, game-made clothing,
// before ViceNet changed anything on them). Saved in rig_evidence.json.
type rigEv struct {
	Male   int       `json:"male,omitempty"`
	Female int       `json:"female,omitempty"`
	Last   time.Time `json:"last"`
}

var (
	rigEvMu    sync.Mutex
	rigEvid    = map[string]*rigEv{}
	rigEvDirty bool
)

func rigEvidencePath() string { return filepath.Join(baseDir, "rig_evidence.json") }

func loadRigEvidence() {
	b, err := os.ReadFile(rigEvidencePath())
	if err != nil {
		return
	}
	rigEvMu.Lock()
	_ = json.Unmarshal(b, &rigEvid)
	rigEvMu.Unlock()
}

func saveRigEvidence() {
	rigEvMu.Lock()
	if !rigEvDirty {
		rigEvMu.Unlock()
		return
	}
	b, _ := json.MarshalIndent(rigEvid, "", " ")
	rigEvDirty = false
	rigEvMu.Unlock()
	_ = os.WriteFile(rigEvidencePath(), b, 0o644)
}

// noteRigEvidence: the clothing the game itself put on someone (their own first reading): each kit is evidence that
// it fits their rig.
func noteRigEvidence(male bool, items []string) {
	rigEvMu.Lock()
	for _, it := range items {
		k := kitOf(it)
		if len(k) != 8 {
			continue
		}
		e := rigEvid[k]
		if e == nil {
			e = &rigEv{}
			rigEvid[k] = e
		}
		if male {
			e.Male++
		} else {
			e.Female++
		}
		e.Last = time.Now()
		rigEvDirty = true
	}
	rigEvMu.Unlock()
	go saveRigEvidence()
}

func rigEvidenceFor(kit string) rigEv {
	rigEvMu.Lock()
	defer rigEvMu.Unlock()
	if e := rigEvid[kitOf(kit)]; e != nil {
		return *e
	}
	return rigEv{}
}

// ---------------------------------------------------------------- the decision

// rigOfKit: the kit's rig state and where it comes from. A piece made for one rig that the game itself was seen
// putting on the other is verified unisex.
func rigOfKit(kit string) (rigState, string) {
	ev := rigEvidenceFor(kit)
	if r := clothRec(kit); r != nil && r.Rig != rigUnknown {
		if (r.Rig == rigMale && ev.Female > 0) || (r.Rig == rigFemale && ev.Male > 0) {
			return rigUnisex, r.RigToken + " in its name, and the game itself was seen putting it on the other rig"
		}
		return r.Rig, r.RigToken + " in its internal name"
	}
	switch {
	case ev.Male > 0 && ev.Female > 0:
		return rigUnisex, "no rig in its name; the game itself put it on both rigs"
	case ev.Male > 0:
		return rigMale, "no rig in its name; the game itself put it on the male rig"
	case ev.Female > 0:
		return rigFemale, "no rig in its name; the game itself put it on the female rig"
	}
	return rigUnknown, "no catalogue record and no native evidence"
}

// rigFits: the kit can go on someone of that rig. Unknown never means yes; sourceRig (the rig of the person it was
// read on, when it comes from a capture of the game's own outfit; nil otherwise) is native evidence for that rig.
func rigFits(kit string, male bool, sourceRig *bool) (bool, string) {
	st, why := rigOfKit(kit)
	switch st {
	case rigUnisex:
		return true, why
	case rigMale:
		if male {
			return true, why
		}
		return false, "a male-rig garment (" + why + ") rejected for a female rig"
	case rigFemale:
		if !male {
			return true, why
		}
		return false, "a female-rig garment (" + why + ") rejected for a male rig"
	}
	if sourceRig != nil && *sourceRig == male {
		return true, "not in the catalogue, but the game had it on someone of the same rig"
	}
	return false, "unknown rig (" + why + "): not put on without native evidence"
}

func rigName(male bool) string {
	if male {
		return "male"
	}
	return "female"
}

// ---------------------------------------------------------------- diagnostics

func webClothRigs(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/clothing/rigs", func(w http.ResponseWriter, r *http.Request) {
		loadRigCatalogue()
		if k := r.URL.Query().Get("kit"); k != "" {
			st, why := rigOfKit(k)
			writeJSON(w, map[string]any{"kit": kitOf(k), "rig": st, "why": why, "record": clothRec(k), "evidence": rigEvidenceFor(k)})
			return
		}
		rigMu.Lock()
		type miss struct {
			Kit   string `json:"kit"`
			Asked int    `json:"asked"`
		}
		var ms []miss
		for k, n := range rigLookup.Missing {
			ms = append(ms, miss{k, n})
		}
		st := map[string]int{}
		for k, v := range rigStats {
			st[k] = v
		}
		rigMu.Unlock()
		sort.Slice(ms, func(i, j int) bool { return ms[i].Asked > ms[j].Asked })
		if len(ms) > 100 {
			ms = ms[:100]
		}
		rigEvMu.Lock()
		evN := len(rigEvid)
		rigEvMu.Unlock()
		writeJSON(w, map[string]any{"catalogue_version": clothCatVersion, "counts": st, "hotcofvie_installed": hotCofVIeDir() != "",
			"evidence_kits": evN, "missing_records": ms,
			"note": "Rig from the internal name (MR = male, FR = female). Unknown pieces never go on anyone without native evidence."})
	})
}
