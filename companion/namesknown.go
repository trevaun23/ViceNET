package main

import (
	"regexp"
	"strings"
	"time"
)

// Who knows the player's name (1.15). Strangers don't: until they hear it, their prompts call the player
// "the stranger" (their look stays). They learn it when the player says it in earshot ("I'm Jason", "name's
// Jason", "it's Jason"), when someone nearby calls the player by name, when they swap numbers, or because
// they're a story character who knows the protagonist.

var introRe = regexp.MustCompile(`(?i)\b(i'?m|i am|my name'?s|my name is|name'?s|call me|it'?s|this is|they call me)\s+`)

func knowsPlayerName(id string) bool {
	if id == "" || id == "player" || id == noID {
		return true
	}
	n := npcSnapshot(id)
	if n.Key == "" {
		return false
	}
	// (2.1.5) being persistent isn't knowing it: a friend someone brought along, a person who knows someone
	// you know, or one kept from the dashboard hasn't met you. Who had met you when they were kept learned it
	// then (namesFromPersistReason, run once at load).
	return n.KnowsName || hasContact(n.Key)
}

// namesFromPersistReason (2.1.5): before 2.1.5 every persistent person counted as knowing the player's name.
// Those kept because of something they did WITH the player (swapped numbers, became their friend or partner,
// followed them, planned a meet, were kept after talking) keep knowing it; the rest (brought along as someone's
// friend, knowing another person, kept from the dashboard or by a mod) don't until they meet or hear of them.
func namesFromPersistReason(n *NPC) {
	if n.KnowsName || !n.Persistent {
		return
	}
	r := strings.ToLower(n.PersistReason)
	for _, k := range []string{"their number", "became ", "has been following", "plans to meet", "chose to keep"} {
		if strings.Contains(r, k) {
			n.KnowsName = true
			return
		}
	}
}

// npcForWho (2.1.5): the person an AI call is made for, from its label ("Kim Pena", "Kim Pena (text)"):
// the one NPC by that name (the nearest when there are several), else none.
func npcForWho(who string) (string, bool) {
	name := strings.TrimSpace(who)
	if i := strings.Index(name, " ("); i > 0 {
		name = name[:i]
	}
	if name == "" || strings.Contains(name, ":") {
		return "", false
	}
	s := currentWorld()
	best, bd := "", 1e18
	for _, kv := range npcsNamed(name) { // (2.1.12) no copy of every record per AI call (that lagged the game)
		d := 1e17
		if s != nil && kv[1] != "" {
			if p, ok := s.ped(kv[1]); ok {
				d = s.distToPlayer(p)
			}
		}
		if d < bd {
			best, bd = kv[0], d
		}
	}
	return best, best != ""
}

func learnPlayerName(id, how string) {
	learned := false
	withNPC(id, func(n *NPC) {
		if !n.KnowsName {
			n.KnowsName, learned = true, true
		}
	})
	if learned {
		addMemory(id, "You know their name now: "+playerName()+" ("+how+").")
		publish("system", npcName(id), "now knows your name ("+how+")", nil)
	}
}

func playerFirstName() string {
	f := strings.Fields(playerName())
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// noteNameHeard: a line was said near these people; if it gives the player's name, they learn it.
func noteNameHeard(speaker, text string) {
	first := playerFirstName()
	if first == "" || !regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(first)+`\b`).MatchString(text) {
		return
	}
	if speaker == "player" {
		// the player saying their own name counts only as an introduction ("I'm Jason"), or signing off
		if !introRe.MatchString(text) && !regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(first)+`\b\s*[.!]?\s*$`).MatchString(text) {
			return
		}
	}
	s := currentWorld()
	if s == nil {
		return
	}
	how := "heard someone call them that"
	if speaker == "player" {
		how = "they introduced themselves"
	}
	for _, p := range earshot(s, 8, speaker) {
		if s.distToPlayer(p) <= nearbyR() {
			learnPlayerName(p.ID, how)
		}
	}
}

// maskPlayerName: what an NPC who doesn't know the player's name gets instead of it.
func maskPlayerName(id string, msgs []Msg) []Msg {
	if knowsPlayerName(id) {
		return msgs
	}
	full, first := playerName(), playerFirstName()
	if first == "" {
		return msgs
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(full) + `\b|\b` + regexp.QuoteMeta(first) + `\b`)
	out := make([]Msg, len(msgs))
	for i, m := range msgs {
		switch c := m.Content.(type) {
		case string:
			m.Content = re.ReplaceAllString(c, "the stranger")
		case []Part:
			cp := append([]Part(nil), c...)
			for k := range cp {
				cp[k].Text = re.ReplaceAllString(cp[k].Text, "the stranger")
			}
			m.Content = cp
		}
		out[i] = m
	}
	if len(out) > 0 {
		if c, ok := out[len(out)-1].Content.(string); ok && !strings.Contains(c, "You don't know the stranger's name") {
			out[len(out)-1].Content = c + "\n(You don't know the stranger's name: they haven't told you. Don't use or guess a name.)"
		}
	}
	return out
}

var _ = time.Now
