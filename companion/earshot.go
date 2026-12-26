package main

import (
	"fmt"
	"regexp"
	"strings"
)

// (2.1.45) Within earshot: who's close enough to hear a line. People don't talk about someone in the third
// person while that person stands right there and hears every word ("he's been acting weird" with him two
// steps away): they talk to them, or about something else.

const earshotM = 15.0

// earshotPeople: the player (when close enough to any of the speakers) and the other people around them,
// nearest first, by how the first speaker knows them (a name they know, otherwise the look). The speakers
// themselves aren't listed.
func earshotPeople(s *Snapshot, speakers []string) (playerNear bool, playerM float64, others []string) {
	if s == nil || len(speakers) == 0 {
		return false, 0, nil
	}
	var sp []Ped
	skip := map[string]bool{}
	for _, id := range speakers {
		skip[id] = true
		if id == "player" {
			continue
		}
		if p, ok := s.ped(id); ok {
			sp = append(sp, p)
		}
	}
	if len(sp) == 0 {
		return false, 0, nil
	}
	near := func(x, y, z float64) float64 {
		best := 1e9
		for _, p := range sp {
			if d := dist3(p.X, p.Y, p.Z, x, y, z); d < best {
				best = d
			}
		}
		return best
	}
	if !skip["player"] {
		if d := near(s.Player.X, s.Player.Y, s.Player.Z); d <= earshotM {
			playerNear, playerM = true, d
		}
	}
	first := speakers[0]
	for _, x := range s.Peds {
		if len(others) >= 5 {
			break
		}
		if skip[x.ID] || !x.Human || x.Dead || x.Down {
			continue
		}
		if near(x.X, x.Y, x.Z) > earshotM {
			continue
		}
		name := npcName(x.ID)
		if !knowsNameOf(first, x.ID) || name == "" || name == "someone" {
			name = lookOf(x)
		}
		if name != "" {
			others = append(others, name)
		}
	}
	return
}

// earshotNote: the rule, for a line or a scene the speakers say out loud. Empty when nobody's close.
func earshotNote(s *Snapshot, speakers []string, talkingTo string) string {
	pn, pm, others := earshotPeople(s, speakers)
	var who []string
	if pn && talkingTo != "player" {
		who = append(who, fmt.Sprintf("%s (right here, %.0f m away)", playerName(), pm))
	}
	for _, o := range others {
		if o != npcName(talkingTo) {
			who = append(who, o)
		}
	}
	if len(who) == 0 {
		return ""
	}
	return "Within earshot (they hear every word): " + strings.Join(who, ", ") + ". Never talk about someone who's within earshot in the third person as if they weren't there (no \"he's been...\", \"she always...\", gossip, judging them, guessing what they're up to): say it to them, include them, or talk about something else."
}

// (2.1.74) talking about the player in the third person while they're right there.
//   - aboutPlayerThird: a line (said to someone else) that refers to the player as somebody absent: "the stranger"
//     (what ViceNet calls them to people who don't know their name, so it's always them), or their name not used
//     to address them.
//   - playerRightHereNote: the note scenes and replies get when the player is within earshot.
var strangerRe = regexp.MustCompile(`(?i)\b(the|that|this|our|your) stranger\b`)

func aboutPlayerThird(text string) bool {
	sp := spokenPart(text)
	if strangerRe.MatchString(sp) {
		return true
	}
	return aboutNameThird(text, playerFirstName())
}

// presentNames (2.1.85): the first names of the people with a name (companions and anyone ViceNet knows) within
// earshot of the speakers, the speakers themselves not included: talking about them in the third person while
// they stand right there is gossip behind their back in front of them.
func presentNames(s *Snapshot, speakers []string) []string {
	if s == nil {
		return nil
	}
	skip := map[string]bool{}
	var sp []Ped
	for _, id := range speakers {
		skip[id] = true
		if p, ok := s.ped(id); ok {
			sp = append(sp, p)
		}
	}
	var out []string
	for _, x := range s.Peds {
		if skip[x.ID] || !x.Human || x.Dead {
			continue
		}
		close := false
		for _, p := range sp {
			if dist3(p.X, p.Y, p.Z, x.X, x.Y, x.Z) <= earshotM {
				close = true
			}
		}
		if !close {
			continue
		}
		if n := npcSnapshot(x.ID); n.Key != "" && n.Name != "" {
			if f := strings.Fields(n.Name)[0]; len(f) >= 3 {
				out = append(out, f)
			}
		}
	}
	return out
}

// aboutPresentThird (2.1.85): the first of those names the line talks about (not to), or "".
func aboutPresentThird(text string, names []string) string {
	for _, f := range names {
		if aboutNameThird(text, f) {
			return f
		}
	}
	return ""
}

// aboutNameThird (2.1.85): the line mentions that first name without saying it to them.
func aboutNameThird(text, first string) bool {
	sp := spokenPart(text)
	if first == "" || len(first) < 3 {
		return false
	}
	re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(first) + `\b`)
	for _, m := range re.FindAllStringIndex(sp, -1) {
		before := strings.Trim(sp[:m[0]], " \t\"“”'")
		after := strings.Trim(sp[m[1]:], " \t\"“”")
		// "Jason, ..." / "..., Jason." / "Hey Jason": said to them, not about them
		// (2.2.52) also after the end of a sentence: "Smart call. Tyrone, hand him the cash." is said TO Tyrone
		startsSentence := before == "" || strings.HasSuffix(before, ".") || strings.HasSuffix(before, "!") || strings.HasSuffix(before, "?") || strings.HasSuffix(before, ":") || strings.HasSuffix(before, "*")
		vocative := startsSentence && strings.HasPrefix(after, ",") ||
			strings.HasSuffix(before, ",") && (after == "" || strings.HasPrefix(after, ".") || strings.HasPrefix(after, "!") || strings.HasPrefix(after, "?")) ||
			regexp.MustCompile(`(?i)\b(hey|yo|oi|man|bro)$`).MatchString(before)
		if !vocative {
			return true
		}
	}
	return false
}

func playerRightHereNote(s *Snapshot, ids []string) string {
	pn, pm, _ := earshotPeople(s, ids)
	if !pn {
		return ""
	}
	who := playerName()
	return fmt.Sprintf("%s is RIGHT HERE with them (%.0f m away) and hears every word. Nobody talks about %s as if %s weren't there: no \"he/she\", \"him/her\", \"the stranger\", \"that guy\", \"this one\", no gossip, guessing or judging about %s. Anything about %s is said TO %s (\"you\"), or it isn't said at all.", who, pm, who, who, who, who, who)
}
