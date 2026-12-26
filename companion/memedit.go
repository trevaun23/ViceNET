package main

// (2.2.51) Memories and diary entries edited or removed by hand from the dashboard (an NPC's Memories tab).

import (
	"net/http"
	"strings"
	"time"
)

// editMemory: new words for one memory (its embedding goes: it's made again from the new words when needed).
func editMemory(id int64, content string) bool {
	content = strings.TrimSpace(content)
	if content == "" {
		return false
	}
	memMu.Lock()
	defer memMu.Unlock()
	for _, l := range memories {
		for _, m := range l {
			if m.ID == id {
				m.Content, m.Embedding, m.EmbedModel = content, nil, ""
				m.Source = firstNonEmpty(m.Source, "manual")
				memDirty = true
				return true
			}
		}
	}
	return false
}

// editDiary: one diary entry (found by its time) changed, or removed when text is "".
func editDiary(key string, at time.Time, text string, remove bool) bool {
	done := false
	withNPC(key, func(n *NPC) {
		for i, d := range n.Diary {
			if d.Time.Equal(at) {
				if remove {
					n.Diary = append(n.Diary[:i], n.Diary[i+1:]...)
				} else {
					n.Diary[i].Text = strings.TrimSpace(text)
				}
				done = true
				return
			}
		}
	})
	if done {
		go saveNPCStore()
	}
	return done
}

func webMemEdit(mux *http.ServeMux) {
	webNPCEdit(mux) // (2.2.53)
	mux.HandleFunc("POST /api/fw/memory/edit", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID         int64
			Content    string
			Importance *float64 // (2.2.53) 0..1, alone or with new words
		}
		_ = readBody(r, &in)
		if in.Importance != nil && strings.TrimSpace(in.Content) == "" {
			if !setMemoryImportance(in.ID, *in.Importance) {
				fail(w, 400, "no such memory")
				return
			}
			go saveMemories()
			ok(w, nil)
			return
		}
		if in.Importance != nil {
			setMemoryImportance(in.ID, *in.Importance)
		}
		if !editMemory(in.ID, in.Content) {
			fail(w, 400, "no such memory, or no words")
			return
		}
		go saveMemories()
		ok(w, nil)
	})
	mux.HandleFunc("POST /api/fw/diary/edit", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key, Time, Text string
			Delete          bool
		}
		_ = readBody(r, &in)
		at, err := time.Parse(time.RFC3339Nano, in.Time)
		if err != nil {
			fail(w, 400, "the entry's time")
			return
		}
		if !in.Delete && strings.TrimSpace(in.Text) == "" {
			fail(w, 400, "no words (use delete to remove it)")
			return
		}
		if !editDiary(in.Key, at, in.Text, in.Delete) {
			fail(w, 404, "no such diary entry")
			return
		}
		ok(w, nil)
	})
}
