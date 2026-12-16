package main

import (
	"strings"
	"time"
)

// Dialect pass (1.17): the speaker's speech style (their quick bio or bio) is used as a translator. The line the
// dialogue model wrote is re-said the way this exact person talks: accent spelled out, their grammar, slang,
// fillers, languages mixed in. Same meaning, same length, same names. A fast model (the Meta role when it's set
// up) does it; if it's slow or fails, the original line is kept. Not used in fights (speed first).

func dialectPass(n NPC, id, line, tone string) string {
	style := strings.TrimSpace(speechStyleFor(n, id))
	if style == "" || strings.TrimSpace(line) == "" {
		return line
	}
	role := translatorRole()
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		out, err := chatL(role, []Msg{{Role: "user", Content: renderPrompt("dialect", map[string]any{
			"Name": n.Name, "Style": style, "Line": line, "Tone": tone, "IsWoman": !n.Male, "Job": n.Occupation, "Manner": mannerFor(n, id), "Extra": C().TranslatorExtra,
		})}}, n.Name+" (voice)")
		ch <- res{out, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return line
		}
		out := cleanSpeech(r.s)
		out, _ = splitTone(out)
		out = strings.TrimSpace(strings.Trim(out, "\"“”"))
		// a translation, not a new line: refuse anything far longer or empty
		if out == "" || len([]rune(out)) > 2*len([]rune(line))+40 {
			return line
		}
		docWrite("dialect", n.Name+": \""+line+"\" -> \""+out+"\"")
		return noConspiracy(out)
	case <-time.After(6 * time.Second):
		return line
	}
}

// dialectGM: the same for a Game Master scene, all lines in one call (A and B each in their own voice).
func dialectGM(na, nb NPC, ida, idb string, lines []gmLine) []gmLine {
	sa, sb := strings.TrimSpace(speechStyleFor(na, ida)), strings.TrimSpace(speechStyleFor(nb, idb))
	if (sa == "" && sb == "") || len(lines) == 0 {
		return lines
	}
	var b strings.Builder
	for _, l := range lines {
		if l.b {
			b.WriteString("B: " + l.text + "\n")
		} else {
			b.WriteString("A: " + l.text + "\n")
		}
	}
	role := translatorRole()
	out, err := chatL(role, []Msg{{Role: "user", Content: renderPrompt("dialect_scene", map[string]any{
		"A": na.Name, "B": nb.Name, "StyleA": sa, "StyleB": sb, "Lines": b.String(), "Extra": C().TranslatorExtra,
	})}}, na.Name+" & "+nb.Name+" (voices)")
	if err != nil {
		return lines
	}
	got := parseGMLines(out, len(lines))
	if len(got) != len(lines) {
		return lines
	}
	for i := range got {
		if got[i].b != lines[i].b || len([]rune(got[i].text)) > 2*len([]rune(lines[i].text))+40 {
			return lines
		}
		got[i].tone, got[i].thought = lines[i].tone, lines[i].thought
		got[i].text = noConspiracy(got[i].text)
	}
	return got
}
