package main

import (
	"net/http"
	"sort"
	"time"
)

// (2.1.12) Clearing NPC records.
//   - At every game start a share of the non-persistent people (no ViceNet ID) is wiped, the least recently
//     seen first: StartupNPCWipe "half" (default), "75" (75%), "all", or "off". Keeps the store light.
//   - The NPCs page: clear everyone, only the persistent, only the non-persistent, or the ones you select.
// Never cleared: your companions with you right now. A cleared person someone is standing next to just gets a
// fresh record when they're next seen.

// clearNPCKeys: the records (and their memories and relationships) gone. Returns how many.
func clearNPCKeys(keys []string) int {
	if len(keys) == 0 {
		return 0
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var release []string
	removed := map[string]bool{}
	npcMu.Lock()
	for k, n := range npcs {
		if !want[k] && !(n.UUID != "" && want[n.UUID]) {
			continue
		}
		if n.Following || n.Guard {
			continue // a companion with you stays
		}
		if n.ID != "" {
			if n.VNID != "" {
				release = append(release, n.ID)
			}
			if byEntity[n.ID] == k {
				delete(byEntity, n.ID)
			}
		}
		delete(npcs, k)
		removed[k] = true
	}
	npcMu.Unlock()
	if len(removed) == 0 {
		return 0
	}
	for _, id := range release {
		sendCmd("ACT", "release", id, noID, "") // a persistent person kept from despawning goes back to the game
	}
	memMu.Lock()
	for k := range removed {
		if _, ok := memories[k]; ok {
			delete(memories, k)
			memDirty = true
		}
	}
	memMu.Unlock()
	relMu.Lock()
	for k, r := range rels {
		if removed[r.A] || removed[r.B] {
			delete(rels, k)
		}
	}
	relMu.Unlock()
	saveNPCStore()
	saveRelations()
	return len(removed)
}

// npcKeysWhere: the keys of every record that passes.
func npcKeysWhere(pass func(n *NPC) bool) []string {
	npcMu.Lock()
	defer npcMu.Unlock()
	var out []string
	for k, n := range npcs {
		if pass(n) {
			out = append(out, k)
		}
	}
	return out
}

// wipeOnStart: the startup share of the non-persistent people, least recently seen first.
func wipeOnStart() {
	frac := map[string]float64{"half": 0.5, "75": 0.75, "all": 1}[C().StartupNPCWipe]
	if frac == 0 {
		return
	}
	type kt struct {
		k string
		t time.Time
	}
	var l []kt
	npcMu.Lock()
	for k, n := range npcs {
		if n.VNID == "" && !n.Persistent && !n.Following && !n.Guard {
			l = append(l, kt{k, n.LastSeen})
		}
	}
	npcMu.Unlock()
	sort.Slice(l, func(i, j int) bool { return l[i].t.Before(l[j].t) })
	n := int(float64(len(l))*frac + 0.5)
	keys := make([]string, 0, n)
	for _, x := range l[:n] {
		keys = append(keys, x.k)
	}
	got := clearNPCKeys(keys)
	logf("game start: %d of %d non-persistent people wiped (%s)", got, len(l), C().StartupNPCWipe)
}

func npcClearAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/fw/npcs/clear", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Mode string   `json:"mode"` // all | persistent | nonpersistent | keys
			Keys []string `json:"keys"`
		}
		_ = readBody(r, &in)
		var keys []string
		switch in.Mode {
		case "all":
			keys = npcKeysWhere(func(n *NPC) bool { return true })
		case "persistent":
			keys = npcKeysWhere(func(n *NPC) bool { return n.VNID != "" })
		case "nonpersistent":
			keys = npcKeysWhere(func(n *NPC) bool { return n.VNID == "" })
		case "keys":
			keys = in.Keys
		default:
			fail(w, 400, "mode: all, persistent, nonpersistent or keys")
			return
		}
		ok(w, map[string]int{"cleared": clearNPCKeys(keys)})
	})
}
