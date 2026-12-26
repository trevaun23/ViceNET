package main

// (2.2.51) Loading an earlier save. ViceNet's memories, diaries, missions and visits went on as if the newer
// timeline had happened. ViceNet now keeps a timeline of (real time, game time) samples for the save chain; when
// the game's clock comes back BEHIND the furthest point ViceNet has seen (an earlier save loaded), it asks once,
// in game and on the dashboard: wipe everything that hasn't happened yet? Yes wipes what ViceNet wrote after the
// real moment the game last stood at the loaded time: memories, diary entries, missions and hangouts made since,
// business visits and what they set in motion. No keeps it all (and stops asking for that load).
// Not wound back: relationships' numbers, people met since (they stay, without the memories), money on BuckMe.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type tlSample struct {
	Real time.Time `json:"r"`
	Game int64     `json:"g"` // game minutes since year 0
}

var (
	tlMu      sync.Mutex
	tlSamples []tlSample
	tlLoaded  string // the chain they were loaded for
	tlPending *rollbackAsk
	tlAsked   int64 // the game minute already asked about (don't ask again for the same load)
	tlBehind  int   // readings in a row behind the furthest point (a passing odd reading while loading isn't a load)
	tlKeptMax int64 // "No, keep it" for loads behind this furthest point: not asked again, the timeline goes on
)

type rollbackAsk struct {
	GameNow  int64     `json:"game_now"`
	GameMax  int64     `json:"game_max"`
	Cutoff   time.Time `json:"cutoff"`
	NowText  string    `json:"now"`
	MaxText  string    `json:"max"`
	Memories int       `json:"memories"`
	Diaries  int       `json:"diaries"`
	Quests   int       `json:"quests"`
	Visits   int       `json:"visits"`
}

func tlFile() string { return filepath.Join(chainDir(), "timeline.json") }

func tlLoadLocked() {
	if tlLoaded == C().SaveChain {
		return
	}
	tlLoaded, tlSamples = C().SaveChain, nil
	if b, err := os.ReadFile(tlFile()); err == nil {
		_ = json.Unmarshal(b, &tlSamples)
	}
}

func tlSaveLocked() {
	if len(tlSamples) > 20000 {
		tlSamples = tlSamples[len(tlSamples)-20000:]
	}
	if b, err := json.Marshal(tlSamples); err == nil {
		_ = os.WriteFile(tlFile()+".tmp", b, 0o644)
		_ = os.Rename(tlFile()+".tmp", tlFile())
	}
}

func gameMinutes(s *Snapshot) (int64, bool) {
	k := s.Clock
	if k.Yr < 1990 || k.Day < 1 {
		return 0, false
	}
	t := time.Date(k.Yr, time.Month(month0(k.Mon)+1), k.Day, k.H, k.M, 0, 0, time.UTC)
	return t.Unix() / 60, true
}

func gameMinText(m int64) string {
	return time.Unix(m*60, 0).UTC().Format("Jan 2, 2006 3:04 PM")
}

func runTimeline() {
	for {
		time.Sleep(10 * time.Second)
		if !isConnected() || !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		g, ok := gameMinutes(s)
		if !ok {
			continue
		}
		timelineTick(g, time.Now())
	}
}

// timelineTick: a sample every real minute (or when the game time moved on); a load that put the clock more than
// 30 game minutes behind the furthest point seen asks once.
func timelineTick(g int64, now time.Time) {
	tlMu.Lock()
	defer tlMu.Unlock()
	tlLoadLocked()
	var max int64
	for _, x := range tlSamples {
		if x.Game > max {
			max = x.Game
		}
	}
	behind := max > 0 && g < max-30 && max != tlKeptMax
	if behind && tlPending == nil {
		tlBehind++
	} else {
		tlBehind = 0
	}
	if behind && tlPending == nil && tlAsked != g/60 && tlBehind >= 2 {
		// the real moment the game last stood at (or before) the loaded time, on the way to the furthest point
		var cut time.Time
		for _, x := range tlSamples {
			if x.Game <= g && x.Real.After(cut) {
				cut = x.Real
			}
		}
		if cut.IsZero() {
			return // nothing known from before this point: nothing to wipe
		}
		ask := &rollbackAsk{GameNow: g, GameMax: max, Cutoff: cut, NowText: gameMinText(g), MaxText: gameMinText(max)}
		ask.Memories, ask.Diaries, ask.Quests, ask.Visits = rollbackCount(cut, g)
		tlAsked = g / 60
		if ask.Memories+ask.Diaries+ask.Quests+ask.Visits == 0 {
			tlTruncateLocked(cut)
			return
		}
		tlPending = ask
		go rollbackPrompt(*ask)
		return
	}
	if tlPending != nil || tlBehind > 0 {
		return // waiting on the answer (or a second reading): no samples from the loaded timeline yet
	}
	if n := len(tlSamples); n == 0 || now.Sub(tlSamples[n-1].Real) >= time.Minute || g != tlSamples[n-1].Game && now.Sub(tlSamples[n-1].Real) >= 10*time.Second {
		tlSamples = append(tlSamples, tlSample{now, g})
		tlSaveLocked()
	}
}

// tlTruncateLocked: the timeline after the cutoff is gone (it didn't happen).
func tlTruncateLocked(cut time.Time) {
	var keep []tlSample
	for _, x := range tlSamples {
		if !x.Real.After(cut) {
			keep = append(keep, x)
		}
	}
	tlSamples = keep
	tlSaveLocked()
}

func rollbackCount(cut time.Time, g int64) (mem, dia, qs, vis int) {
	memMu.Lock()
	for _, l := range memories {
		for _, m := range l {
			if m.Time.After(cut) {
				mem++
			}
		}
	}
	memMu.Unlock()
	npcMu.Lock()
	for _, n := range npcs {
		for _, d := range n.Diary {
			if d.Time.After(cut) {
				dia++
			}
		}
	}
	npcMu.Unlock()
	questMu.Lock()
	for _, q := range questByID {
		if q.CreatedAt.After(cut) {
			qs++
		}
	}
	questMu.Unlock()
	day := time.Unix(g*60, 0).UTC().Format("2006-01-02")
	staffMu.Lock()
	for _, v := range staff.BizHistory {
		if v.Day > day {
			vis++
		}
	}
	for _, c := range staff.BizConseq {
		if c.At.After(cut) {
			vis++
		}
	}
	staffMu.Unlock()
	return
}

// rollbackPrompt: asked in game (Yes / No) and on the dashboard; the first answer counts.
func rollbackPrompt(a rollbackAsk) {
	docWrite("system", fmt.Sprintf("an earlier save was loaded (game time %s; ViceNet has seen up to %s): asking whether to wipe what hasn't happened yet", a.NowText, a.MaxText))
	noticeInfo("", "Earlier save loaded", "ViceNet remembers things that haven't happened yet in this save. Answer on screen or on the dashboard.")
	for t0 := time.Now(); time.Since(t0) < 10*time.Minute; time.Sleep(2 * time.Second) {
		tlMu.Lock()
		still := tlPending != nil && tlPending.GameNow == a.GameNow
		tlMu.Unlock()
		if !still {
			return
		}
		if openForm(&formDef{Title: "Earlier save loaded",
			Fields: []formField{{Key: "info", Kind: "info", Label: fmt.Sprintf("This save is at %s, but ViceNet has seen up to %s.", a.NowText, a.MaxText),
				Help: fmt.Sprintf("Wipe everything that hasn't happened yet in this save? %d memories, %d diary entries, %d missions/hangouts, %d business visit records.", a.Memories, a.Diaries, a.Quests, a.Visits)}},
			Buttons: []string{"Yes, wipe it", "No, keep it"},
			OnDone: func(btn int, f *formDef) {
				rollbackAnswer(btn == 0)
			}}) {
			return
		}
	}
}

// rollbackAnswer: yes wipes, no keeps; either way the question is closed.
func rollbackAnswer(wipe bool) (rollbackAsk, bool) {
	tlMu.Lock()
	a := tlPending
	tlPending = nil
	if a != nil && wipe {
		tlTruncateLocked(a.Cutoff)
	} else if a != nil {
		tlKeptMax = a.GameMax // kept: not asked again for loads behind this point, and the timeline goes on
	}
	tlMu.Unlock()
	if a == nil {
		return rollbackAsk{}, false
	}
	if !wipe {
		docWrite("system", "earlier save: kept everything ViceNet remembers")
		return *a, true
	}
	cut, day := a.Cutoff, time.Unix(a.GameNow*60, 0).UTC().Format("2006-01-02")
	memMu.Lock()
	for k, l := range memories {
		var keep []*Memory
		for _, m := range l {
			if !m.Time.After(cut) {
				keep = append(keep, m)
			}
		}
		memories[k] = keep
	}
	memDirty = true
	memMu.Unlock()
	saveMemories()
	npcMu.Lock()
	for _, n := range npcs {
		var keep []DiaryEntry
		for _, d := range n.Diary {
			if !d.Time.After(cut) {
				keep = append(keep, d)
			}
		}
		n.Diary = keep
	}
	npcMu.Unlock()
	saveNPCStore()
	questMu.Lock()
	for id, q := range questByID {
		if q.CreatedAt.After(cut) {
			delete(questByID, id)
		}
	}
	saveQuestsLocked()
	questMu.Unlock()
	staffMu.Lock()
	var hist []BizVisit
	for _, v := range staff.BizHistory {
		if v.Day <= day {
			hist = append(hist, v)
		}
	}
	staff.BizHistory = hist
	var cons []BizConsequence
	for _, c := range staff.BizConseq {
		if !c.At.After(cut) {
			cons = append(cons, c)
		}
	}
	staff.BizConseq = cons
	saveStaffLocked()
	staffMu.Unlock()
	bizMu.Lock()
	bizPlans = nil
	bizMu.Unlock()
	docWrite("system", fmt.Sprintf("earlier save: wiped what hadn't happened yet (%d memories, %d diary entries, %d missions/hangouts, %d business visit records)", a.Memories, a.Diaries, a.Quests, a.Visits))
	noticeInfo("", "Earlier save", "ViceNet forgot everything that hasn't happened yet in this save.")
	return *a, true
}

func apiRollback(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("GET /api/v1/rollback", func(w http.ResponseWriter, r *http.Request) {
		tlMu.Lock()
		a := tlPending
		tlMu.Unlock()
		ok(w, map[string]any{"pending": a})
	})
	h("POST /api/v1/rollback", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Wipe bool `json:"wipe"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		a, done := rollbackAnswer(in.Wipe)
		if done && formOpen() {
			finishForm(2) // the in-game question closes too
		}
		ok(w, map[string]any{"done": done, "wiped": in.Wipe && done, "asked": a})
	})
}
