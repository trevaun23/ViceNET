package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Emote corrections (1.7). The emote names come from Kerosene's labels, and some are wrong (the "cellphone"
// that isn't a phone). Three ways to fix them:
//  - by hand on the Emotes page: rename an emote or mark it wrong (wrong ones are never played);
//  - the vision check: when ViceNet plays an emote on an NPC who is on screen, the vision role looks at the
//    NPC a moment later and says what they're actually doing; a mismatch renames the emote (or marks it wrong);
//  - what the game itself does: the scenario every ambient ped is using is reported, so the page shows which
//    emotes real NPCs use and how often.

type EmoteFix struct {
	Name    string    `json:"name,omitempty"`  // corrected label ("" = keep)
	Wrong   bool      `json:"wrong,omitempty"` // never play it
	Seen    string    `json:"seen,omitempty"`  // what the vision check saw
	Checked time.Time `json:"checked,omitempty"`
	By      string    `json:"by,omitempty"` // you, vision
}

var (
	fixMu      sync.Mutex
	emoteFixes = map[string]*EmoteFix{} // "0x924F0761" -> fix
	scenSeen   = map[uint32]int{}       // scenario hash -> times seen on ambient peds
	phoneScen  = map[uint32]int{}       // scenario hash -> times seen with the ped on their phone
	verifyAt   time.Time
)

func emoteFixFile() string { return filepath.Join(baseDir, "emote_fixes.json") }

func loadEmoteFixes() {
	b, err := os.ReadFile(emoteFixFile())
	if err != nil {
		return
	}
	fixMu.Lock()
	defer fixMu.Unlock()
	_ = json.Unmarshal(b, &emoteFixes)
	// (2.0.54) undo the vision check's relabels that only said the emote never started ("Stand Idle", "Stand
	// Still"): the game hadn't played it (re-tasked a moment later), it wasn't a wrong name
	n := 0
	for k, f := range emoteFixes {
		if f != nil && f.By == "vision" && (idleSeen(f.Name) || idleSeen(f.Seen) && f.Name != "") {
			delete(emoteFixes, k)
			n++
		}
	}
	if n > 0 {
		saveEmoteFixesLocked()
		logf("emotes: %d relabel(s) by the vision check undone (they only saw the emote not starting)", n)
	}
}

// idleSeen (2.0.54): what the vision check saw (or relabelled it to) is just someone standing / walking / idle.
func idleSeen(s string) bool {
	l := strings.ToLower(s)
	for _, w := range []string{"stand still", "standing still", "idle", "standing and looking", "standing with arms", "stand idle", "idle stand", "standing looking", "walking", "standing facing", "standing near", "standing in"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return l == "standing" || l == "stand"
}

func saveEmoteFixesLocked() {
	b, _ := json.MarshalIndent(emoteFixes, "", "  ")
	_ = os.WriteFile(emoteFixFile(), b, 0o644)
}

func hashKey(h uint32) string { return fmt.Sprintf("0x%08X", h) }

// emoteLabel: the emote's name with any correction applied, and whether it's marked wrong.
func emoteLabel(e emoteRow) (string, bool) {
	fixMu.Lock()
	defer fixMu.Unlock()
	if f := emoteFixes[hashKey(e.Hash)]; f != nil {
		name := e.Name
		if f.Name != "" {
			name = f.Name
		}
		return name, f.Wrong
	}
	return e.Name, false
}

func setEmoteFix(hash string, f func(x *EmoteFix)) {
	fixMu.Lock()
	defer fixMu.Unlock()
	x := emoteFixes[hash]
	if x == nil {
		x = &EmoteFix{}
		emoteFixes[hash] = x
	}
	f(x)
	if x.Name == "" && !x.Wrong && x.Seen == "" {
		delete(emoteFixes, hash)
	}
	saveEmoteFixesLocked()
}

// noteScenarios: the scenarios ambient peds are using (from the snapshot).
func noteScenarios(s *Snapshot) {
	if s == nil {
		return
	}
	fixMu.Lock()
	defer fixMu.Unlock()
	for _, p := range s.Peds {
		if p.Scnt != 0 && p.PC == 0 {
			scenSeen[uint32(p.Scnt)]++
			if p.Ph {
				phoneScen[uint32(p.Scnt)]++
			}
		}
	}
}

// verifyEmote: a moment after an emote starts on an NPC who is on screen and close, the vision role looks at
// them; if what they do doesn't match the label, the label is corrected (or the emote marked wrong).
func verifyEmote(npcID, hash, label string) {
	c := C()
	if !c.EmoteVerify || !roleUsable("vision") || time.Since(verifyAt) < 20*time.Second {
		return
	}
	verifyAt = time.Now()
	time.Sleep(3500 * time.Millisecond) // the clip is under way
	s := currentWorld()
	if s == nil {
		return
	}
	p, ok := s.ped(npcID)
	if !ok || p.SX == nil || p.SY == nil || s.distToPlayer(p) > 15 {
		return
	}
	img, err := captureGame()
	if err != nil {
		return
	}
	img = downscale(img, 1024)
	var buf bytes.Buffer
	if jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}) != nil {
		return
	}
	prompt := fmt.Sprintf(`In this Grand Theft Auto VI screenshot, look at the person whose head is at about %.0f%% from the left and %.0f%% from the top.
They are supposed to be playing the animation "%s".
Reply with JSON only: {"visible": true/false, "doing": "what their body is doing, 3-8 words", "matches": true/false, "label": "a corrected animation name in the same style as the one above, if it doesn't match"}
"matches" is false if the main action differs (e.g. the label says cellphone but no phone is in their hands, or the label says dancing but they stand still).`,
		*p.SX*100, *p.SY*100, label)
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: prompt},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
	}}}, "Emote check")
	if err != nil {
		return
	}
	var r struct {
		Visible bool   `json:"visible"`
		Doing   string `json:"doing"`
		Matches bool   `json:"matches"`
		Label   string `json:"label"`
	}
	m := jsonObjRe.FindString(out)
	if m == "" || json.Unmarshal([]byte(m), &r) != nil || !r.Visible {
		return
	}
	if !r.Matches && idleSeen(r.Doing) {
		// (2.0.54) they're just standing there: the emote didn't play (or was cut short) - nothing to relabel
		publish("emote", "Emote check", fmt.Sprintf("%s %s: seen %q: the emote didn't play (no relabel)", label, hash, r.Doing), nil)
		return
	}
	setEmoteFix(hash, func(x *EmoteFix) {
		if x.By == "you" {
			x.Seen, x.Checked = r.Doing, time.Now() // a hand fix stays
			return
		}
		x.Seen, x.Checked, x.By = r.Doing, time.Now(), "vision"
		if !r.Matches {
			if l := strings.TrimSpace(r.Label); l != "" {
				x.Name = l
			} else {
				x.Wrong = true
			}
		}
	})
	verdict := "matches"
	if !r.Matches {
		verdict = "doesn't match: relabelled " + firstNonEmpty(r.Label, "(marked wrong)")
	}
	publish("emote", "Emote check", fmt.Sprintf("%s %s: seen %q, %s", label, hash, r.Doing, verdict), nil)
}

func registerEmoteFixes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/emotes/fixes", func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			Hash     string    `json:"hash"`
			Original string    `json:"original"`
			Group    string    `json:"group"`
			Fix      *EmoteFix `json:"fix,omitempty"`
			Seen     int       `json:"seen_ambient"`
			Phone    int       `json:"seen_on_phone"`
		}
		var out []row
		fixMu.Lock()
		for _, e := range emoteRows {
			k := hashKey(e.Hash)
			f, n, ph := emoteFixes[k], scenSeen[e.Hash], phoneScen[e.Hash]
			if f == nil && n == 0 {
				continue
			}
			var fc *EmoteFix
			if f != nil {
				c := *f
				fc = &c
			}
			out = append(out, row{k, e.Name, emoteGroups[e.Group], fc, n, ph})
		}
		fixMu.Unlock()
		writeJSON(w, out)
	})
	mux.HandleFunc("POST /api/emotes/fixes", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Hash  string `json:"hash"`
			Name  string `json:"name"`
			Wrong bool   `json:"wrong"`
			Clear bool   `json:"clear"`
		}
		if readJSON(r, &in) != nil || in.Hash == "" {
			fail(w, 400, "hash is required")
			return
		}
		setEmoteFix(in.Hash, func(x *EmoteFix) {
			if in.Clear {
				*x = EmoteFix{}
				return
			}
			x.Name, x.Wrong, x.By = strings.TrimSpace(in.Name), in.Wrong, "you"
		})
		writeJSON(w, map[string]bool{"ok": true})
	})
}

// isPhoneScenario: ambient peds were seen on their phone while using it (the game says so).
func isPhoneScenario(h uint32) bool {
	fixMu.Lock()
	defer fixMu.Unlock()
	return phoneScen[h] >= 3
}

// standCellphone (2.0.86): the game's stand_cellphone scenario, the one ambient peds use. "Stand Cellphone #1"
// (0x924F0761) is prop_pullupbar_pullup_205cm in this build's runtime list: the player grabbed a pull-up bar
// with both arms up. Found and tested by the user.
const standCellphone uint32 = 0xA98783F1

// bestPhoneScenario: the standing phone scenario ambient peds were most often seen using on their phone;
// stand_cellphone when nothing has been learned.
func bestPhoneScenario() uint32 {
	fixMu.Lock()
	defer fixMu.Unlock()
	best := standCellphone
	n := 0
	for _, e := range emoteRows {
		if c := phoneScen[e.Hash]; c >= 3 && c > n && strings.HasPrefix(e.Name, "Stand") {
			best, n = e.Hash, c
		}
	}
	return best
}
