package main

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// (2.1.12) What someone has been up to with the player lately: their newest real memories (what happened,
// not passing thoughts), always in the prompt whatever the line is about. Recall picks memories that match
// what's being said; a companion making small talk by the river got nothing about the robberies done together
// an hour before, and acted like they didn't know what kind of work the two of you do.

const latelyWindow = 6 * time.Hour // (2.1.24) was 12

func latelyFor(id string, skip []Recalled, max int) []Recalled {
	key := memKey(id)
	if key == "" {
		key = id
	}
	seen := map[int64]bool{}
	for _, r := range skip {
		seen[r.ID] = true
	}
	memMu.Lock()
	var pick []*Memory
	for _, m := range memories[key] {
		if seen[m.ID] || time.Since(m.Time) > latelyWindow || !latelyKind(m) {
			continue
		}
		pick = append(pick, m)
	}
	memMu.Unlock()
	sort.Slice(pick, func(i, j int) bool { return pick[i].Time.After(pick[j].Time) })
	if len(pick) > max {
		pick = pick[:max]
	}
	out := make([]Recalled, 0, len(pick))
	for i := len(pick) - 1; i >= 0; i-- { // oldest first: it reads like the day went
		m := pick[i]
		// (2.1.24) a short line each: background, not a story to retell
		out = append(out, Recalled{ID: m.ID, Content: truncate(m.Content, 200), Emotion: m.Emotion, Importance: m.Importance, Ago: humanAgo(m.Time), Time: m.Time, Source: m.Source})
	}
	return out
}

// latelyKind: a memory of something that happened (a summary of a stretch of time, a death, a fight, a diary
// entry), not an inner thought or a word heard in passing.
func latelyKind(m *Memory) bool {
	if strings.HasPrefix(m.Content, "I thought:") {
		return false
	}
	for _, t := range m.Tags {
		if t == "thought" || t == "hot_word" {
			return false
		}
	}
	return m.Source == "segment" || m.Source == "death" || m.Importance >= 0.6
}

var memJunkRe = regexp.MustCompile(`(?i)(^|\s)(max|under|at most) \d+ words\.?|^#+ |\n#+ |---`)

// memoryJunk: a model's answer that echoed its instructions ("Max 25 words. ## Examples ...") isn't a memory.
func memoryJunk(s string) bool {
	return memJunkRe.MatchString(s)
}
