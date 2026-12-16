package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

// Diaries (1.23, like SkyrimNet): people who've lived through something since their last entry write about it
// in their own diary, in their own words, with the Diary Generation role. Entries are kept on their record
// (the NPC page shows them), stored as memories (so what they wrote colours what they say), and announced as
// a diary_entry_created event for triggers.

type DiaryEntry struct {
	Time     time.Time `json:"time"`
	GameTime string    `json:"game_time,omitempty"`
	Text     string    `json:"text"`
}

func diaryRole() string {
	if roleUsable("DiaryGeneration") {
		return "DiaryGeneration"
	}
	return "memory"
}

func translatorRole() string {
	switch {
	case roleUsable("UniversalTranslator"):
		return "UniversalTranslator"
	case roleUsable("meta"):
		return "meta"
	}
	return "default"
}

func addDiary(id, text string) {
	gt := ""
	if t, ok := gameNowT(); ok {
		gt = t.Format("Mon Jan 2, 3:04 PM")
	}
	withNPC(id, func(n *NPC) {
		n.Diary = append(n.Diary, DiaryEntry{Time: time.Now(), GameTime: gt, Text: text})
		if len(n.Diary) > 60 {
			n.Diary = n.Diary[len(n.Diary)-60:]
		}
	})
}

// runDiaries: every few minutes, the person with the most new to write about (and nothing written for a while)
// writes an entry.
func runDiaries() {
	for {
		time.Sleep(90 * time.Second)
		c := C()
		if !c.Diaries || !gameActive() {
			continue
		}
		every := time.Duration(c.DiaryMinutes) * time.Minute
		if every < 5*time.Minute {
			every = 5 * time.Minute
		}
		type cand struct {
			n    NPC
			news int
		}
		var best *cand
		for _, n := range allNPCs() {
			if n.Police || isAnimalModel(n.ModelName) || len(n.History) < 4 {
				continue
			}
			last := time.Time{}
			if len(n.Diary) > 0 {
				last = n.Diary[len(n.Diary)-1].Time
			}
			if time.Since(last) < every {
				continue
			}
			news := 0
			for _, l := range n.History {
				if l.Time.After(last) {
					news++
				}
			}
			if n.Persistent || n.Following || n.Guard {
				news += 3
			}
			if news >= 6 && (best == nil || news > best.news) {
				best = &cand{n, news}
			}
		}
		if best == nil || rand.Intn(3) == 0 {
			continue
		}
		go diaryFor(best.n)
	}
}

func diaryFor(n NPC) {
	last := time.Time{}
	if len(n.Diary) > 0 {
		last = n.Diary[len(n.Diary)-1].Time
	}
	var lines []string
	for _, l := range n.History {
		if l.Time.After(last) {
			lines = append(lines, l.Speaker+": "+l.Text)
		}
	}
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	var mems []string
	for _, m := range n.Memories {
		mems = append(mems, m)
	}
	if len(mems) > 8 {
		mems = mems[len(mems)-8:]
	}
	situation := fmt.Sprintf("Their day so far. What was said around them:\n%s\nWhat they remember lately:\n%s",
		strings.Join(lines, "\n"), strings.Join(mems, "\n"))
	id := n.ID
	if id == "" {
		id = n.Key
	}
	if _, err := writeDiary(id, situation); err != nil {
		logf("diary for %s: %v", n.Name, err)
	}
}

// refreshPublic (1.23): after a diary entry, what anyone can see about them (face, mood, what they're into,
// tone, how they talk, how they come across) is brought up to date with how their day went.
func refreshPublic(id, entry string) {
	n := npcSnapshot(id)
	if n.Key == "" {
		if p, ok := personaByKey(id); ok {
			n = p
		} else {
			return
		}
	}
	var cur *PublicProfile
	if n.Bio != nil && n.Bio.Public != nil {
		cur = n.Bio.Public
	} else if n.Quick != nil && n.Quick.Public != nil {
		cur = n.Quick.Public
	}
	if cur == nil {
		return
	}
	cj, _ := json.Marshal(cur)
	role := "meta"
	if !roleUsable(role) {
		role = "default"
	}
	prompt := fmt.Sprintf("%s's public profile (what anyone around can see and tell about them in a few seconds):\n%s\n\nThey just wrote this in their diary:\n%s\n\nUpdate the public profile so it fits how they are now (mood on their face, how they come across); keep what hasn't changed. Same JSON fields (face_mood, likes, tone, age, speech_style, description), short values. Reply with the JSON object only.", n.Name, string(cj), entry)
	out, err := chatMin(role, []Msg{{Role: "user", Content: prompt}}, n.Name+" (public)", 600)
	if err != nil {
		return
	}
	out = stripThinking(out)
	if i, j := strings.Index(out, "{"), strings.LastIndex(out, "}"); i >= 0 && j > i {
		out = out[i : j+1]
	}
	var np PublicProfile
	if json.Unmarshal([]byte(out), &np) != nil || strings.TrimSpace(np.Description+np.FaceMood) == "" {
		return
	}
	if np.Age == "" {
		np.Age = cur.Age
	}
	withNPC(n.Key, func(x *NPC) {
		if x.Bio != nil && x.Bio.Public != nil {
			x.Bio.Public = &np
		} else if x.Quick != nil {
			x.Quick.Public = &np
		}
	})
}
