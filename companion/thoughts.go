package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Inner thoughts (1.17, after SkyrimNet's npc_thoughts): every line an NPC says comes with what they actually
// think: the honest, private basis for it. A stranger asking "how are you?" may get "just waiting on a ride",
// while the thought says "Javier's twenty minutes late again, and this guy's staring at my bag". The thought is
// written in the same AI call as the line (a THOUGHT: line first), kept (the last ThoughtsKept per person),
// indexed in their memory (recall by meaning), and shown back to them next time so it guides what they say.

type Thought struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
	Said string    `json:"said,omitempty"` // what they said out loud with it
	To   string    `json:"to,omitempty"`   // who they were talking to
}

var thoughtLineRe = regexp.MustCompile(`(?im)^[\s*_>\-]*(?:inner\s+)?(?:thought|thinks|thinking|\(thought)\s*[:\-–]\s*(.+?)\)?\s*$`)

// splitThought takes the THOUGHT: line(s) out of a reply. Without one the reply is returned as it is.
func splitThought(reply string) (rest, thought string) {
	ms := thoughtLineRe.FindAllStringSubmatchIndex(reply, -1)
	if len(ms) == 0 {
		return reply, ""
	}
	var parts []string
	out := reply
	for i := len(ms) - 1; i >= 0; i-- {
		m := ms[i]
		parts = append([]string{strings.TrimSpace(reply[m[2]:m[3]])}, parts...)
		out = out[:m[0]] + out[m[1]:]
	}
	t := strings.Trim(strings.Join(parts, " "), " \"'*()")
	return strings.TrimSpace(out), t
}

func thoughtsKept() int {
	k := C().ThoughtsKept
	if k <= 0 {
		k = 15
	}
	if k > 200 {
		k = 200
	}
	return k
}

// keepThought stores one thought for an NPC (the newest ThoughtsKept), indexes it as a memory and shows it on the
// Live Feed.
func keepThought(id, thought, said, to string) {
	thought = plainThought(strings.TrimSpace(thought))
	if id == "" || id == "player" || thought == "" || !C().Thoughts {
		return
	}
	k := thoughtsKept()
	name := ""
	withNPC(id, func(n *NPC) {
		n.Thoughts = append(n.Thoughts, Thought{Time: time.Now(), Text: thought, Said: said, To: to})
		if len(n.Thoughts) > k {
			n.Thoughts = n.Thoughts[len(n.Thoughts)-k:]
		}
		name = n.Name
	})
	if name == "" {
		return
	}
	publish("thought", name, thought, map[string]any{"said": said})
	docWrite("thought", name+" thinks: "+thought)
	go storeMemory(id, "I thought: "+thought, MemoryOpts{Importance: 0.35, Tags: []string{"thought"}})
}

// thoughtsText: their recent thoughts for the prompt, oldest first (at most max).
func thoughtsText(id string, max int) []string {
	n := npcSnapshot(id)
	t := n.Thoughts
	if max > 0 && len(t) > max {
		t = t[len(t)-max:]
	}
	var out []string
	for _, x := range t {
		line := fmt.Sprintf("[%s] %s", agoText(time.Since(x.Time)), x.Text)
		if x.Said != "" {
			line += fmt.Sprintf(" (you said: \"%s\")", truncate(x.Said, 90))
		}
		out = append(out, line)
	}
	return out
}

func agoText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// migrateChattyPlugins (1.17): the Agency lenses ask far more often and speak up even without a strong reason, so
// followers and bodyguards bring things up on their own; the Intel Director starts stories around the player more.
func migrateChattyPlugins(c *Config) {
	if c.Plugins == nil {
		c.Plugins = map[string]PluginState{}
	}
	set := func(id string, kv map[string]any) {
		st := c.Plugins[id]
		if st.Settings == nil {
			st.Settings = map[string]any{}
		}
		for k, v := range kv {
			st.Settings[k] = v
		}
		c.Plugins[id] = st
	}
	set("agency", map[string]any{"interval_min": 2.0, "cooldown_min": 3.0, "cue_gap_s": 25.0, "forcing": 0.5, "include_friends": true})
	set("intel", map[string]any{"director_min": 4.0, "director_chance": 0.65})
}
