package main

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Bulk voice cloning (1.6): clone every game voice that has enough recorded samples, in one go. Starting or
// cancelling it is only possible from ViceNet's dashboard on the same PC (not the in-game menu, not from
// another machine on the network).

var (
	bulkMu     sync.Mutex
	bulkCancel atomic.Bool
	bulk       = struct {
		Running             bool
		Done, Total, Failed int
		Current, Provider   string
		Results             []bulkResult
	}{}
)

// bulkResult (2.0.15): what happened to each voice, with the provider's whole error.
type bulkResult struct {
	Voice   string   `json:"voice"`
	Names   []string `json:"names"`
	Seconds float64  `json:"seconds"`
	OK      bool     `json:"ok"`
	VoiceID string   `json:"voice_id,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// bulkPlan: the game voices with enough recordings, and whether each is cloned already on this provider.
func bulkPlan(provider string) []map[string]any {
	var out []map[string]any
	for _, r := range voiceSampleTable() {
		if !strings.HasPrefix(r.Key, "game:") {
			continue
		}
		h := strings.TrimPrefix(r.Key, "game:")
		ready := r.Seconds >= cloneMinSeconds
		cloneMu.Lock()
		id := clones[provider+"|game:"+h]
		er := cloneErr[provider+"|game:"+h]
		cloneMu.Unlock()
		out = append(out, map[string]any{"voice": h, "names": r.Names, "seconds": math.Round(r.Seconds*10) / 10, "need": cloneMinSeconds,
			"ready": ready, "cloned": id != "", "voice_id": id, "error": er, "male": r.Male})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a["ready"] != b["ready"] {
			return a["ready"].(bool)
		}
		return a["seconds"].(float64) > b["seconds"].(float64)
	})
	return out
}

func fromThisPC(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func bulkCloneStart(provider string) error {
	bulkMu.Lock()
	if bulk.Running {
		bulkMu.Unlock()
		return fmt.Errorf("a bulk clone is already running")
	}
	var todo []string
	entries, _ := os.ReadDir(filepath.Join(voicesDir(), "game"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		files := sampleFiles(e.Name())
		if len(files) == 0 || filesSeconds(files) < cloneMinSeconds {
			continue
		}
		cloneMu.Lock()
		done := clones[provider+"|game:"+e.Name()] != ""
		cloneMu.Unlock()
		if !done {
			todo = append(todo, e.Name())
		}
	}
	bulk.Running, bulk.Done, bulk.Total, bulk.Failed, bulk.Current, bulk.Provider, bulk.Results = true, 0, len(todo), 0, "", provider, nil
	bulkMu.Unlock()
	bulkCancel.Store(false)
	go func() {
		manualAI.Add(1) // started from the dashboard
		defer manualAI.Add(-1)
		for _, h := range todo {
			if bulkCancel.Load() {
				break
			}
			bulkMu.Lock()
			bulk.Current = h
			bulkMu.Unlock()
			cloneMu.Lock()
			delete(cloneErr, provider+"|game:"+h) // you asked for it: try again even if it failed a moment ago
			cloneMu.Unlock()
			files := sampleFiles(h)
			id, err := cloneFor(provider, "game:"+h, files, "voice "+h)
			res := bulkResult{Voice: h, Seconds: math.Round(filesSeconds(files)*10) / 10, OK: err == nil && id != "", VoiceID: id}
			for _, n := range allNPCs() {
				if voiceHex(n) == h && len(res.Names) < 4 {
					res.Names = append(res.Names, n.Name)
				}
			}
			if err != nil {
				res.Error = err.Error()
				logf("bulk clone %s on %s: %v", h, provider, err)
			}
			bulkMu.Lock()
			bulk.Done++
			if !res.OK {
				bulk.Failed++
			}
			bulk.Results = append(bulk.Results, res)
			bulkMu.Unlock()
		}
		bulkMu.Lock()
		bulk.Running, bulk.Current = false, ""
		bulkMu.Unlock()
		publish("voice", "", fmt.Sprintf("Bulk clone finished: %d of %d voices", bulk.Done-bulk.Failed, bulk.Total), nil)
	}()
	return nil
}

func bulkStatus() map[string]any {
	bulkMu.Lock()
	defer bulkMu.Unlock()
	return map[string]any{"running": bulk.Running, "done": bulk.Done, "total": bulk.Total, "failed": bulk.Failed, "current": bulk.Current, "provider": bulk.Provider,
		"results": append([]bulkResult{}, bulk.Results...)}
}

func registerBulkClone(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/voice-samples/bulk", func(w http.ResponseWriter, r *http.Request) { ok(w, bulkStatus()) })
	mux.HandleFunc("GET /api/fw/voice-samples/bulk/plan", func(w http.ResponseWriter, r *http.Request) {
		ok(w, bulkPlan(firstNonEmpty(r.URL.Query().Get("provider"), C().TTSEngine)))
	})
	mux.HandleFunc("POST /api/fw/voice-samples/bulk", func(w http.ResponseWriter, r *http.Request) {
		if !fromThisPC(r) {
			fail(w, 403, "bulk cloning can only be started or cancelled from the dashboard on the PC running ViceNet")
			return
		}
		var in struct {
			Cancel   bool   `json:"cancel"`
			Provider string `json:"provider"`
		}
		_ = readBody(r, &in)
		if in.Cancel {
			bulkCancel.Store(true)
			ok(w, bulkStatus())
			return
		}
		p := firstNonEmpty(in.Provider, C().TTSEngine)
		if p != "inworld" && p != "elevenlabs" {
			fail(w, 400, "pick Inworld or ElevenLabs as the voice engine first")
			return
		}
		if err := bulkCloneStart(p); err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, bulkStatus())
	})
}
