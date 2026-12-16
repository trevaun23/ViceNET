package main

import (
	"regexp"
	"strings"
)

// What the player told each person about themselves, and what they've already asked the player (2.0.16).
// Valentina kept asking "so what do you do for a living?" after being told twice. Now every person keeps:
//   - the player's own self-disclosures said to them ("I'm a banker", "I do offshore banking for the government",
//     "I'm from Little Cuba", "I'm single"), in the player's words, newest last (up to 12);
//   - the questions they've asked the player (up to 10).
// Both go in their prompt while they talk to the player ("you know this: never ask again"), in the Agency
// prompt, and are kept on their record across sessions.

var pfSentence = regexp.MustCompile(`[^.!?\n]+[.!?]?`)
var pfSelf = regexp.MustCompile(`(?i)^\s*(i'?m|im|i am|i was|i work|i do|i did|i live|i grew|i have|i've|ive|i got|i own|i drive|i used to|i like|i love|i hate|my|me and|mine)\b`)
var pfTopic = regexp.MustCompile(`(?i)\b(job|work|living|bank|banker|business|company|boss|office|money|from|live|grew up|born|years old|age|single|married|girlfriend|boyfriend|wife|husband|kids?|family|house|car|name|call me|school|college)\b`)

// notePlayerSaid: the player said this to them.
func notePlayerSaid(id, text string) {
	var keep []string
	for _, sen := range pfSentence.FindAllString(text, -1) {
		sen = strings.TrimSpace(sen)
		w := len(strings.Fields(sen))
		if w < 2 || w > 30 || strings.HasSuffix(sen, "?") {
			continue
		}
		if pfSelf.MatchString(sen) || (pfTopic.MatchString(sen) && regexp.MustCompile(`(?i)\b(i|i'?m|my|me)\b`).MatchString(sen)) {
			keep = append(keep, sen)
		}
	}
	if len(keep) == 0 {
		return
	}
	withNPC(id, func(n *NPC) {
		for _, k := range keep {
			dup := false
			for _, o := range n.PlayerSaid {
				if strings.EqualFold(o, k) {
					dup = true
				}
			}
			if !dup {
				n.PlayerSaid = append(n.PlayerSaid, k)
			}
		}
		if len(n.PlayerSaid) > 12 {
			n.PlayerSaid = n.PlayerSaid[len(n.PlayerSaid)-12:]
		}
	})
}

// noteAskedPlayer: they asked the player something.
func noteAskedPlayer(id, line string) {
	var qs []string
	for _, sen := range pfSentence.FindAllString(stripAsterisks(line), -1) {
		sen = strings.TrimSpace(sen)
		if strings.HasSuffix(sen, "?") && len(strings.Fields(sen)) >= 3 {
			qs = append(qs, sen)
		}
	}
	if len(qs) == 0 {
		return
	}
	withNPC(id, func(n *NPC) {
		n.AskedPlayer = append(n.AskedPlayer, qs...)
		if len(n.AskedPlayer) > 10 {
			n.AskedPlayer = n.AskedPlayer[len(n.AskedPlayer)-10:]
		}
	})
}

func stripAsterisks(s string) string {
	return regexp.MustCompile(`\*[^*]*\*`).ReplaceAllString(s, " ")
}

// playerKnownText: for their prompt.
func playerKnownText(n NPC) string {
	var b []string
	if len(n.PlayerSaid) > 0 {
		var q []string
		for _, s := range n.PlayerSaid {
			q = append(q, "\""+s+"\"")
		}
		b = append(b, "What "+playerName()+" has told you about themselves (you KNOW this; never ask about it again, refer to it instead): "+strings.Join(q, " / "))
	}
	if len(n.AskedPlayer) > 0 {
		var q []string
		for _, s := range n.AskedPlayer[max(0, len(n.AskedPlayer)-6):] {
			q = append(q, "\""+s+"\"")
		}
		b = append(b, "Questions you've already asked "+playerName()+" (don't ask them again, in any wording): "+strings.Join(q, " / "))
	}
	return strings.Join(b, "\n")
}

func playerKnownNote(n NPC, target string) []string {
	if target != "player" {
		return nil
	}
	if t := playerKnownText(n); t != "" {
		return strings.Split(t, "\n")
	}
	return nil
}
