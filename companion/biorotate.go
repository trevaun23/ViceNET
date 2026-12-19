package main

import (
	"fmt"
	"strings"
	"sync"
)

// (2.1.58) Not the whole bio on every line. A dialogue line gets the core of who someone is (what the game made
// them, summary, job, personality, how they talk, traits, nicknames) plus a few of the rest (car, background,
// looks, skills, relationships, aspirations, home, birthday, quirks), in turn: a different few each line, so over
// a conversation all of it comes up, and any part the conversation is about right now (the words in the line
// they're answering) is always in. Settings: "Bio blocks per line" (0 = the whole bio every time, as before).

var (
	bioRotMu sync.Mutex
	bioRotAt = map[string]int{} // npc key -> where the rotation is
)

type bioBlock struct {
	title, text string
	words       []string // the line mentions one of these: this block is in
}

func bioTextFor(n NPC, context string) string {
	k := C().BioBlocksPerLine
	if k <= 0 || n.Bio == nil {
		return bioText(n)
	}
	var b strings.Builder
	sec := func(t, v string) {
		if strings.TrimSpace(v) != "" {
			fmt.Fprintf(&b, "### %s\n%s\n", t, strings.TrimSpace(v))
		}
	}
	fmt.Fprintf(&b, "## %s\n", n.Name)
	sec("What the game made you", n.PedType)
	sec("Summary", n.Bio.Summary)
	sec("Occupation", occupationNow(n)) // (2.1.62) their job for the player, in every prompt
	sec("Personality", n.Bio.Personality)
	sec("Speech style", n.Bio.SpeechStyle)
	b.WriteString(traitsSection(n))
	b.WriteString(nicknamesSection(n))
	var rest []bioBlock
	add := func(t, v string, w ...string) {
		if strings.TrimSpace(v) != "" {
			rest = append(rest, bioBlock{t, strings.TrimSpace(v), w})
		}
	}
	if n.Car != nil {
		add("Your car", carText(n.Car), "car", "ride", "drive", "wheels", "whip")
	}
	add("Background", n.Bio.Background, "grew up", "from", "family", "past", "background", "childhood", "before")
	add("Appearance", n.Bio.Appearance, "look", "wearing", "outfit", "hair", "tattoo", "clothes", "pretty", "cute", "fit")
	add("Skills", n.Bio.Skills, "can you", "good at", "skill", "know how", "able")
	add("Relationships", n.Bio.Relationships, "girlfriend", "boyfriend", "wife", "husband", "kid", "family", "mom", "dad", "brother", "sister", "friend", "single", "married")
	add("Aspirations", n.Bio.Aspirations, "dream", "want", "plan", "future", "goal", "someday")
	if a := n.Bio.Address; a != nil {
		home := "You live at " + a.Text + "."
		if a.Homeless {
			home = a.Text + " (homeless)"
		} else if a.Visitor {
			home = "You're visiting Vice City; you're staying at " + a.Text + "."
			if a.Hometown != "" {
				home = "You're visiting Vice City from " + a.Hometown + "; you're staying at " + a.Text + "."
			}
		}
		add("Home", home, "live", "home", "place", "crib", "address", "stay")
	}
	if n.Bio.DateOfBirth != "" {
		add("Born", n.Bio.DateOfBirth, "birthday", "old", "age", "born")
	}
	b.WriteString(jobSection(n)) // (2.1.64) always in, never rotated out
	if q := strings.TrimSpace(quirkSection(n)); q != "" {
		rest = append(rest, bioBlock{"", q, nil}) // has its own heading
	}
	low := strings.ToLower(context)
	in := make([]bool, len(rest))
	for i, r := range rest {
		for _, w := range r.words {
			if strings.Contains(low, w) {
				in[i] = true
				break
			}
		}
	}
	if len(rest) > 0 {
		bioRotMu.Lock()
		start := bioRotAt[n.Key]
		bioRotAt[n.Key] = (start + k) % len(rest)
		bioRotMu.Unlock()
		for j := 0; j < k && j < len(rest); j++ {
			in[(start+j)%len(rest)] = true
		}
	}
	for i, r := range rest {
		if !in[i] {
			continue
		}
		if r.title == "" {
			b.WriteString(r.text + "\n")
		} else {
			sec(r.title, r.text)
		}
	}
	return b.String()
}
