package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 1.3: persistent NPCs, relationships, save chains, streets (dashboard + ViceNet API).

type personaView struct {
	NPC
	Relations []map[string]any `json:"relations"`
	Memories  int              `json:"memory_count"`
	Online    bool             `json:"online"`
	Distance  float64          `json:"distance"`
}

func personaViews() []personaView {
	s := currentWorld()
	out := []personaView{}
	for _, n := range personasAll() {
		v := personaView{NPC: n, Relations: relationsOf(n.Key, 0.5), Memories: memoryCount(n.Key), Distance: -1}
		v.History = nil
		if s != nil && n.ID != "" {
			if p, ok := s.ped(n.ID); ok {
				v.Online, v.Distance = true, s.distToPlayer(p)
			}
		}
		out = append(out, v)
	}
	return out
}

func webV3(mux *http.ServeMux) {
	// ---- dashboard
	mux.HandleFunc("GET /api/fw/persistent", func(w http.ResponseWriter, r *http.Request) {
		c := C()
		ok(w, map[string]any{"chain": c.SaveChain, "chains": listChains(), "personas": personaViews(), "relations": allRelations(),
			"settings": map[string]any{"persist_friends": c.PersistFriends, "persist_friends_of_contacts": c.PersistFriendsOfContacts,
				"acquaintance_at": c.AcquaintanceAt, "friend_at": c.FriendAt, "keep_alive_max": c.KeepAliveMax, "confidant_familiarity": c.ConfidantFam, "confidant_affinity": c.ConfidantAff}, "dir": chainDir()})
	})
	mux.HandleFunc("GET /api/fw/persistent/portrait", func(w http.ResponseWriter, r *http.Request) {
		f := filepath.Base(r.URL.Query().Get("file"))
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeFile(w, r, filepath.Join(chainDir(), "portraits", f))
	})
	mux.HandleFunc("POST /api/fw/persistent/persist", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID, Reason string }
		_ = readBody(r, &in)
		vn, err := persistNPC(in.ID, firstNonEmpty(in.Reason, "made persistent on the dashboard"))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]string{"vn_id": vn})
	})
	mux.HandleFunc("POST /api/fw/persistent/recall", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			VN     string `json:"vn"`
			WalkUp bool   `json:"walk_up"`
		}
		_ = readBody(r, &in)
		res, err := recallPersona(in.VN, in.WalkUp)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, res)
	})
	mux.HandleFunc("POST /api/fw/persistent/describe", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ VN string }
		_ = readBody(r, &in)
		n, found := personaByID(in.VN)
		if !found {
			fail(w, 404, "no such persistent NPC")
			return
		}
		ap := describeAppearance(n.Key)
		if ap.Source != "vision" {
			fail(w, 409, n.Name+" has to be on screen, close by (and the vision role needs a key)")
			return
		}
		withNPC(n.Key, func(x *NPC) {
			x.Appearance = ap
			if x.Bio != nil {
				x.Bio.Looks, x.Bio.Tattoos, x.Bio.Clothing = ap.Description, ap.Tattoos, ap.Clothing
			}
		})
		ok(w, ap)
	})
	mux.HandleFunc("POST /api/fw/persistent/forget", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ VN string }
		_ = readBody(r, &in)
		n, found := personaByID(in.VN)
		if !found {
			fail(w, 404, "no such persistent NPC")
			return
		}
		if n.ID != "" {
			sendCmd("ACT", "release", n.ID, noID, "")
		}
		npcMu.Lock()
		delete(npcs, n.Key)
		if n.ID != "" {
			delete(byEntity, n.ID)
		}
		npcMu.Unlock()
		memMu.Lock()
		delete(memories, n.Key)
		memDirty = true
		memMu.Unlock()
		relMu.Lock()
		for k, rr := range rels {
			if rr.A == n.Key || rr.B == n.Key {
				delete(rels, k)
			}
		}
		relMu.Unlock()
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/persistent/edit", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ VN, Name, Nickname, DOB string }
		_ = readBody(r, &in)
		n, found := personaByID(in.VN)
		if !found {
			fail(w, 404, "no such persistent NPC")
			return
		}
		if in.Name != "" && !strings.EqualFold(in.Name, n.Name) && takenNames()[strings.ToLower(in.Name)] {
			fail(w, 409, "another persistent NPC already has that name")
			return
		}
		if in.DOB != "" {
			if _, err := time.Parse("2006-01-02", in.DOB); err != nil {
				fail(w, 400, "date of birth: YYYY-MM-DD")
				return
			}
		}
		withNPC(n.Key, func(x *NPC) {
			if in.Name != "" {
				x.Name = in.Name
				x.First, x.Middle, x.Last = "", "", ""
				splitNameParts(x)
				x.Spoken = max(x.Spoken, 2) // a name set by hand shows in full
				applyName(x)
			}
			x.Nickname = in.Nickname
			if in.DOB != "" {
				x.DOB = in.DOB
			}
			if x.Bio != nil {
				x.Bio.FullName, x.Bio.DateOfBirth = x.Name, x.DOB
			}
		})
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/savechain", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		_ = readBody(r, &in)
		if err := switchChain(in.Name); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
	mux.HandleFunc("GET /api/fw/streets", func(w http.ResponseWriter, r *http.Request) { ok(w, streetsSeen()) })
	mux.HandleFunc("POST /api/fw/streets/label", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Hash, Label string }
		_ = readBody(r, &in)
		updateConfig(func(c *Config) {
			if strings.TrimSpace(in.Label) == "" {
				delete(c.StreetLabels, in.Hash)
			} else {
				c.StreetLabels[strings.ToUpper(in.Hash)] = strings.TrimSpace(in.Label)
			}
		})
		ok(w, nil)
	})

	// ---- ViceNet API
	mux.HandleFunc("GET /api/v1/persistent", func(w http.ResponseWriter, r *http.Request) { ok(w, personaViews()) })
	mux.HandleFunc("GET /api/v1/persistent/{vn}", func(w http.ResponseWriter, r *http.Request) {
		for _, p := range personaViews() {
			if p.VNID == r.PathValue("vn") {
				ok(w, p)
				return
			}
		}
		fail(w, 404, "no such persistent NPC")
	})
	mux.HandleFunc("POST /api/v1/persistent", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Actor, Reason string }
		_ = readBody(r, &in)
		vn, err := persistNPC(in.Actor, firstNonEmpty(in.Reason, "made persistent by "+modName(r, "")))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, map[string]string{"vn_id": vn})
	})
	mux.HandleFunc("POST /api/v1/persistent/{vn}/recall", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			WalkUp *bool `json:"walkUp"`
		}
		_ = readBody(r, &in)
		res, err := recallPersona(r.PathValue("vn"), in.WalkUp == nil || *in.WalkUp)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, res)
	})
	mux.HandleFunc("GET /api/v1/relationships", func(w http.ResponseWriter, r *http.Request) {
		if a := r.URL.Query().Get("actor"); a != "" {
			ok(w, relationsOf(a, 0))
			return
		}
		ok(w, allRelations())
	})
	mux.HandleFunc("POST /api/v1/relationships", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			A, B        string
			Familiarity float64
			Affinity    float64
			Note        string
			Contact     bool
		}
		if readBody(r, &in) != nil || in.A == "" || in.B == "" {
			fail(w, 400, "a and b are required")
			return
		}
		rel := bumpRelation(in.A, in.B, in.Familiarity, in.Affinity, in.Note)
		if in.Contact && (in.A == "player" || in.B == "player") {
			setContact(firstNonEmpty(map[bool]string{true: in.B, false: in.A}[in.A == "player"]))
		}
		ok(w, rel)
	})
	mux.HandleFunc("GET /api/v1/savechain", func(w http.ResponseWriter, r *http.Request) {
		ok(w, map[string]any{"current": C().SaveChain, "chains": listChains()})
	})
	mux.HandleFunc("POST /api/v1/savechain", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		_ = readBody(r, &in)
		if err := switchChain(in.Name); err != nil {
			fail(w, 400, err.Error())
			return
		}
		ok(w, nil)
	})
}

var _ = os.Stat
