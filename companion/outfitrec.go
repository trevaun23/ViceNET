package main

// (2.2.41) Outfit transaction records, late verification, and per-combination dressing failures.
//
// Every outfit operation (all of them go through outfitTx) gets a record: who (name, persistent key, the live body
// it started on and the one it ended on, the body's generation), what was asked (the full items), what they had on,
// each step and reading with its time, what went on, what didn't, what's missing, their identity before and after,
// the result and any rollback. GET /api/v1/outfit/transactions, and the Outfit tab.
//
// After a change that went on, their clothes are read again (read only) 5 s and 10 s later, and everyone dressed
// in the last minute is read again after each new change: a piece that disappears later (or when someone else is
// dressed) is recorded on the change that put it on, which is then "lost later", and what they're known to wear is
// updated from the reading. Nothing is put on or taken off by these checks.
//
// DressBreaks (2.2.28: one failure stopped all automatic dressing of that person for good) is replaced by records
// of the exact combination that failed (the kits, the rig, the route, the reason, when, the game build). A
// combination that failed twice in 24 h isn't tried automatically again; one failure is retried; Fix Outfit and Fix
// Face clear the records.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type txStep struct {
	At   time.Time `json:"at"`
	What string    `json:"what"`
	Err  string    `json:"error,omitempty"`
}

type outfitTxRec struct {
	ID             int64        `json:"id"`
	Name           string       `json:"name"`
	Key            string       `json:"key,omitempty"`
	OrigPID        string       `json:"original_entity"`
	CurPID         string       `json:"current_entity"`
	Gen            int          `json:"entity_generation"`
	GenAfter       int          `json:"entity_generation_after"`
	Rev            int64        `json:"outfit_revision"`
	Op             string       `json:"operation"`
	Model          string       `json:"model,omitempty"`
	Rig            string       `json:"rig"`
	Source         string       `json:"source,omitempty"`
	SourceRig      string       `json:"source_rig,omitempty"`
	Requested      []string     `json:"requested_items,omitempty"`
	Remove         []string     `json:"remove_kits,omitempty"`
	Before         []string     `json:"before,omitempty"`
	IdentityBefore int          `json:"identity_kits_before"`
	IdentityAfter  int          `json:"identity_kits_after"`
	Steps          []txStep     `json:"steps,omitempty"`
	Verified       []string     `json:"verification_times,omitempty"`
	Applied        []string     `json:"applied,omitempty"`
	Rejected       []string     `json:"rejected,omitempty"`
	Missing        []string     `json:"missing,omitempty"`
	Result         string       `json:"result"`
	Note           string       `json:"note,omitempty"`
	Rollback       string       `json:"rollback,omitempty"`
	Persistence    string       `json:"persistence,omitempty"`
	Late           []string     `json:"late_checks,omitempty"`
	Started        time.Time    `json:"started"`
	Ended          time.Time    `json:"ended"`
	Actual         []clothPiece `json:"actual,omitempty"`
	mu             sync.Mutex
}

var (
	txSeq  int64
	txMu   sync.Mutex
	txRing []*outfitTxRec
	revSeq sync.Map // key -> *int64: the outfit revision
	// txSource: set by a caller before outfitTx (copy: whose clothes), read by txBegin (one per goroutine is not
	// needed: outfitTx holds the person's lock, and this is only informative)
	txSourceMu sync.Mutex
	txSource   = map[string][2]string{} // lock key -> source name, source rig
)

func txSetSource(pid, name string, male bool) {
	txSourceMu.Lock()
	txSource[outfitLockKey(pid)] = [2]string{name, rigName(male)}
	txSourceMu.Unlock()
}

func txBegin(key, pid, op string, add, rm []string) *outfitTxRec {
	r := &outfitTxRec{ID: atomic.AddInt64(&txSeq, 1), Name: npcName(pid), Key: key, OrigPID: pid, CurPID: pid, Op: op,
		Requested: append([]string(nil), add...), Remove: append([]string(nil), rm...), Started: time.Now(), Rig: rigName(pedIsMale(pid)), Result: "in progress"}
	if key != "" {
		r.Gen = entityGenOf(key)
		v, _ := revSeq.LoadOrStore(key, new(int64))
		r.Rev = atomic.AddInt64(v.(*int64), 1)
	}
	if w := currentWorld(); w != nil {
		if p, ok := w.ped(pid); ok {
			r.Model = p.MK
		}
	}
	txSourceMu.Lock()
	if s, ok := txSource[outfitLockKey(pid)]; ok {
		r.Source, r.SourceRig = s[0], s[1]
		delete(txSource, outfitLockKey(pid))
	}
	txSourceMu.Unlock()
	txMu.Lock()
	txRing = append(txRing, r)
	if len(txRing) > 60 {
		txRing = txRing[len(txRing)-60:]
	}
	txMu.Unlock()
	return r
}

func (r *outfitTxRec) step(what string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := txStep{At: time.Now(), What: what}
	if err != nil {
		st.Err = err.Error()
	}
	r.Steps = append(r.Steps, st)
}

func (r *outfitTxRec) verified(when string) {
	r.mu.Lock()
	r.Verified = append(r.Verified, when+" "+time.Now().Format("15:04:05.0"))
	r.mu.Unlock()
}

func txEnd(r *outfitTxRec, res *outfitResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Ended = time.Now()
	r.Result, r.Note = res.Status, res.Note
	r.Applied, r.Rejected, r.Missing = res.AppliedKits, res.RejectedKits, res.Missing
	r.Actual = res.Actual
	if r.Key != "" {
		r.CurPID = livePid(r.Key, r.OrigPID)
		r.GenAfter = entityGenOf(r.Key)
		r.IdentityAfter = len(ownBody(r.CurPID)) - len(res.Missing)
	}
	if !res.ok() && r.Rollback == "" && len(res.Removed) == 0 && res.Status != "unverified" {
		r.Rollback = "nothing changed"
	}
}

// txLate: a late reading's finding, on the change that put it on.
func txLate(id int64, s string) {
	txMu.Lock()
	defer txMu.Unlock()
	for _, r := range txRing {
		if r.ID == id {
			r.mu.Lock()
			r.Late = append(r.Late, time.Now().Format("15:04:05")+" "+s)
			if strings.Contains(s, "lost") && (r.Result == "applied" || r.Result == "repaired" || r.Result == "partially_applied") {
				r.Result = "lost_later"
			}
			r.mu.Unlock()
		}
	}
}

func txPersist(pid, mode string) {
	k := outfitLockKey(pid)
	txMu.Lock()
	defer txMu.Unlock()
	for i := len(txRing) - 1; i >= 0; i-- {
		if outfitLockKey(txRing[i].OrigPID) == k || (txRing[i].Key != "" && "k:"+txRing[i].Key == k) {
			txRing[i].mu.Lock()
			txRing[i].Persistence = mode
			txRing[i].mu.Unlock()
			return
		}
	}
}

// ---------------------------------------------------------------- late verification (read only)

type dressedWatch struct {
	tx    int64
	key   string
	pid   string
	items map[string]bool // the clothing kits they had on, verified
	at    time.Time
}

var (
	watchMu sync.Mutex
	watched = map[string]*dressedWatch{} // lock key -> the last verified change
)

// lateVerify: their clothes read again at 5 s and 10 s (read only), and everyone else dressed in the last minute
// read once now (did dressing this one take anything off them?).
func lateVerify(tx int64, key, pid string, items []string) {
	kits := map[string]bool{}
	for _, p := range wornPieces(items) {
		kits[p.ID] = true
	}
	lk := outfitLockKey(pid)
	watchMu.Lock()
	var others []*dressedWatch
	for k, w := range watched {
		if time.Since(w.at) > 60*time.Second {
			delete(watched, k)
			continue
		}
		if k != lk {
			others = append(others, w)
		}
	}
	watched[lk] = &dressedWatch{tx: tx, key: key, pid: pid, items: kits, at: time.Now()}
	watchMu.Unlock()
	go func() {
		for _, w := range others {
			lateCheck(w, "after "+npcName(pid)+" was dressed")
		}
		time.Sleep(4 * time.Second)
		lateCheck(&dressedWatch{tx: tx, key: key, pid: pid, items: kits}, "5 s after")
		time.Sleep(5 * time.Second)
		lateCheck(&dressedWatch{tx: tx, key: key, pid: pid, items: kits}, "10 s after")
	}()
}

func lateCheck(w *dressedWatch, when string) {
	if outfitBusy(w.pid) {
		return // another change of theirs is under way: it reads them itself
	}
	pid := livePid(w.key, w.pid)
	if pid != w.pid {
		txLate(w.tx, when+": they were replaced by a new body (not checked)")
		return
	}
	items, err := listWorn(pid)
	if err != nil {
		return
	}
	now := kitsIn(items)
	var lost []string
	for k := range w.items {
		if !now[k] {
			lost = append(lost, clothingName(k))
		}
	}
	if len(lost) == 0 {
		txLate(w.tx, when+": still on")
		return
	}
	sort.Strings(lost)
	msg := fmt.Sprintf("%s: lost %s", when, strings.Join(lost, ", "))
	txLate(w.tx, msg)
	outfitTxNote(fmt.Sprintf("%s: %s (read only: nothing changed by the check)", npcName(pid), msg))
	commitWorn("", pid, wornPieces(items), false) // what they're known to wear is what's really on
}

// ---------------------------------------------------------------- dressing failures (replaces DressBreaks)

type DressFail struct {
	Kits   []string  `json:"kits"`
	Rig    string    `json:"rig"`
	Route  string    `json:"route"`
	Reason string    `json:"reason"`
	Count  int       `json:"count"`
	Last   time.Time `json:"last"`
	Build  string    `json:"build"`
}

func comboKey(kits []string) string {
	var k []string
	for _, x := range kits {
		k = append(k, kitOf(x))
	}
	sort.Strings(k)
	return strings.Join(k, ",")
}

// noteDressFail: that combination took part of their face or hair off.
func noteDressFail(pid string, add []string, reason string) {
	n := npcSnapshot(pid)
	if n.Key == "" || len(add) == 0 {
		return
	}
	ck := comboKey(add)
	withNPC(n.Key, func(x *NPC) {
		for i := range x.DressFails {
			if comboKey(x.DressFails[i].Kits) == ck {
				x.DressFails[i].Count++
				x.DressFails[i].Last, x.DressFails[i].Reason = time.Now(), reason
				return
			}
		}
		var kits []string
		for _, a := range add {
			kits = append(kits, kitOf(a))
		}
		x.DressFails = append(x.DressFails, DressFail{Kits: kits, Rig: rigName(n.Male), Route: "outfit change (CLOTHSET)", Reason: reason, Count: 1, Last: time.Now(), Build: "1.0.2.1"})
		if len(x.DressFails) > 20 {
			x.DressFails = x.DressFails[len(x.DressFails)-20:]
		}
	})
}

// dressBlocked: this exact set of pieces failed on them twice in the last day: not tried automatically again.
func dressBlocked(n NPC, items []string) (bool, string) {
	ck := comboKey(items)
	for _, f := range n.DressFails {
		if comboKey(f.Kits) == ck && f.Count >= 2 && time.Since(f.Last) < 24*time.Hour {
			return true, f.Reason
		}
	}
	return false, ""
}

// clearDressFails: Fix Outfit / Fix Face: recoverable failures are forgotten and tried again.
func clearDressFails(key string) {
	withNPC(key, func(x *NPC) { x.DressFails, x.DressBreaks = nil, false })
}

func webOutfitTx(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/outfit/transactions", func(w http.ResponseWriter, r *http.Request) {
		who := strings.ToLower(r.URL.Query().Get("who"))
		txMu.Lock()
		var out []map[string]any
		for i := len(txRing) - 1; i >= 0; i-- {
			t := txRing[i]
			t.mu.Lock()
			if who == "" || strings.Contains(strings.ToLower(t.Name), who) || t.Key == who || t.OrigPID == who {
				out = append(out, map[string]any{"id": t.ID, "name": t.Name, "key": t.Key, "original_entity": t.OrigPID,
					"current_entity": t.CurPID, "entity_generation": t.Gen, "entity_generation_after": t.GenAfter,
					"outfit_revision": t.Rev, "operation": t.Op, "model": t.Model, "rig": t.Rig, "source": t.Source,
					"source_rig": t.SourceRig, "requested_items": t.Requested, "remove_kits": t.Remove, "before": t.Before,
					"identity_kits_before": t.IdentityBefore, "identity_kits_after": t.IdentityAfter, "steps": t.Steps,
					"verification_times": t.Verified, "applied": t.Applied, "rejected": t.Rejected, "missing": t.Missing,
					"result": t.Result, "note": t.Note, "rollback": t.Rollback, "persistence": t.Persistence,
					"late_checks": t.Late, "started": t.Started, "ended": t.Ended, "actual": t.Actual,
					"native": nativeOutfitState()})
			}
			t.mu.Unlock()
		}
		txMu.Unlock()
		writeJSON(w, map[string]any{"transactions": out})
	})
}

// ---------------------------------------------------------------- the native side

var (
	clothNativeMu sync.Mutex // one CLOTHSET in flight at a time
	nativeMu      sync.Mutex
	nativeLast    map[string]any
)

func nativeOutfitNote(pid, state string, extra map[string]any) {
	nativeMu.Lock()
	defer nativeMu.Unlock()
	m := map[string]any{"entity": pid, "name": npcName(pid), "task_state": state, "at": time.Now()}
	for k, v := range extra {
		m[k] = v
	}
	nativeLast = m
}

func nativeOutfitState() map[string]any {
	nativeMu.Lock()
	defer nativeMu.Unlock()
	out := map[string]any{}
	for k, v := range nativeLast {
		out[k] = v
	}
	return out
}
