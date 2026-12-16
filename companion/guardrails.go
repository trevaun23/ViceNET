package main

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// Guardrails (1.23):
//   - no repeating: a line that is (nearly) what this person said lately, or what someone around just said, is
//     written again once with a nudge; if it's still a repeat it isn't said;
//   - fillers: signature words (literally, babe, high-key, lowkey...) at most once per line and not in two
//     lines in a row.

var grWordRe = regexp.MustCompile(`[a-z0-9']+`)

func grWords(s string) []string { return grWordRe.FindAllString(strings.ToLower(s), -1) }

// grSimilar: how alike two lines are (0..1): shared words, plus a long run of the same words.
func grSimilar(a, b string) float64 {
	wa, wb := grWords(a), grWords(b)
	if len(wa) < 3 || len(wb) < 3 {
		if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) {
			return 1
		}
		return 0
	}
	set := map[string]bool{}
	for _, w := range wa {
		set[w] = true
	}
	inter, seen := 0, map[string]bool{}
	for _, w := range wb {
		if set[w] && !seen[w] {
			inter++
			seen[w] = true
		}
	}
	union := len(set) + len(wb) - inter
	j := float64(inter) / float64(max(1, union))
	// five words in a row the same: a copy
	ja := " " + strings.Join(wa, " ") + " "
	for i := 0; i+5 <= len(wb); i++ {
		if strings.Contains(ja, " "+strings.Join(wb[i:i+5], " ")+" ") {
			return max(j, 0.9)
		}
	}
	return j
}

// repeatOf: the earlier line this one repeats ("" none): the speaker's own recent lines, or a line said
// around them in the last 3 minutes.
func repeatOf(n NPC, speaker, line string) string {
	spoken := spokenPart(line)
	if strings.TrimSpace(spoken) == "" {
		return ""
	}
	// (1.31) their own last 25 lines (was 12), a lower bar (0.62, was 0.72), and a catchphrase check: the same
	// four spoken words in a row as in one of their last 10 lines counts as a repeat too
	var own []string
	for i := len(n.History) - 1; i >= 0 && len(own) < 25; i-- {
		if n.History[i].Speaker == n.Name {
			own = append(own, n.History[i].Text)
		}
	}
	for i, h := range own {
		if grSimilar(spokenPart(h), spoken) >= 0.62 {
			return h
		}
		if i < 10 && grSharedRun(spokenPart(h), spoken, 4) {
			return h
		}
	}
	for _, d := range lastDLines(60) {
		if time.Since(d.Time) > 5*time.Minute || d.SpeakerID == speaker {
			continue
		}
		if grSimilar(spokenPart(d.Text), spoken) >= 0.68 {
			return d.Text
		}
	}
	return ""
}

// grCommonRuns: four-word runs everyone says ("i don't know what") that aren't a catchphrase.
var grCommonRuns = map[string]bool{"i don't know what": true, "what are you doing": true, "do you want to": true, "i don't know if": true,
	"are you going to": true, "i want to be": true, "i'm not going to": true, "you know what i": true, "what do you mean": true, "i don't want to": true}

// grSharedRun: a run of k words (not a common one) appears in both.
func grSharedRun(a, b string, k int) bool {
	wa, wb := grWords(a), grWords(b)
	if len(wa) < k || len(wb) < k {
		return false
	}
	ja := " " + strings.Join(wa, " ") + " "
	for i := 0; i+k <= len(wb); i++ {
		run := strings.Join(wb[i:i+k], " ")
		if !grCommonRuns[run] && strings.Contains(ja, " "+run+" ") {
			return true
		}
	}
	return false
}

// grOpener (1.31): the opening word or interjection of a line ("Look,", "Man,", "Yo", "Okay so").
var grOpenerRe = regexp.MustCompile(`(?i)^\s*((?:\*[^*]*\*\s*)?)([a-z']+(?:\s+[a-z']+)?)\s*([,!.?]|\s—|\s-)\s*`)

// varyOpener (1.31): an opener (an interjection followed by a comma or a stop) they used in any of their last 4
// lines is dropped from this one, so lines don't all start "Look, ..." or "Man, ...".
func varyOpener(n NPC, line string) string {
	m := grOpenerRe.FindStringSubmatchIndex(line)
	if m == nil {
		return line
	}
	op := strings.ToLower(line[m[4]:m[5]])
	if len(strings.Fields(op)) > 2 || len(line)-m[1] < 8 {
		return line
	}
	k := 0
	for i := len(n.History) - 1; i >= 0 && k < 4; i-- {
		if n.History[i].Speaker != n.Name {
			continue
		}
		k++
		if pm := grOpenerRe.FindStringSubmatch(n.History[i].Text); pm != nil && strings.EqualFold(pm[2], op) {
			rest := strings.TrimSpace(line[m[1]:])
			if rest == "" {
				return line
			}
			return line[m[2]:m[3]] + strings.ToUpper(rest[:1]) + rest[1:]
		}
	}
	return line
}

// recentOwnLines (1.31): their last few lines, for the prompt: don't reuse their openings, phrases or jokes.
func recentOwnLines(n NPC, k int) []string {
	var out []string
	for i := len(n.History) - 1; i >= 0 && len(out) < k; i-- {
		if n.History[i].Speaker == n.Name && time.Since(n.History[i].Time) < 2*time.Hour {
			out = append(out, truncate(spokenPart(n.History[i].Text), 110))
		}
	}
	return out
}

var grFillers = []string{"literally", "high-key", "highkey", "high key", "lowkey", "low-key", "low key", "obsessed", "vibe check", "slay", "no cap", "deadass", "on god", "for real for real"}

// vocatives: pet names said TO someone ("nah bro,"), only removed where they're a form of address.
var grVocatives = []string{"bro", "bruh", "babe", "bestie", "fam", "brah", "dawg", "sweetheart", "sweetie", "honey", "hon", "darling", "darlin'", "papi", "mami", "mija", "mijo"}

// tameFillers (1.25: stricter): a filler or pet name only now and then: none if they used one in either of
// their last two lines, otherwise at most one, and never one they used in their last three lines.
func tameFillers(n NPC, line string) string {
	var prev []string
	for i := len(n.History) - 1; i >= 0 && len(prev) < 3; i-- {
		if n.History[i].Speaker == n.Name {
			prev = append(prev, strings.ToLower(n.History[i].Text))
		}
	}
	has := func(t, w string) bool {
		return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(w) + `\b`).MatchString(t)
	}
	recent := func(w string, k int) bool {
		for i := 0; i < len(prev) && i < k; i++ {
			if has(prev[i], w) {
				return true
			}
		}
		return false
	}
	budget := 1
	for _, w := range append(append([]string{}, grFillers...), grVocatives...) {
		if recent(w, 2) {
			budget = 0
			break
		}
	}
	used := 0
	strip := func(w string, re *regexp.Regexp) {
		locs := re.FindAllStringIndex(line, -1)
		if len(locs) == 0 {
			return
		}
		keep := 0
		if used < budget && !recent(w, 3) {
			keep = 1
			used++
		}
		k := 0
		line = re.ReplaceAllStringFunc(line, func(m string) string {
			k++
			if k <= keep {
				return m
			}
			t := strings.TrimSpace(m)
			end := ""
			if t != "" && strings.ContainsAny(t[len(t)-1:], ".!?") {
				end = t[len(t)-1:]
			}
			switch {
			case end != "":
				return end + " "
			case strings.HasSuffix(t, ",") && k > 0 && !strings.HasPrefix(strings.TrimSpace(line), t):
				return ", "
			}
			return " "
		})
	}
	for _, v := range grVocatives {
		// a form of address: "Bro, ..." at the start, or before a comma, a full stop or the end ("nah bro, ...")
		q := regexp.QuoteMeta(v)
		strip(v, regexp.MustCompile(`(?i)^\s*`+q+`\b\s*,?|,?\s*\b`+q+`\b\s*(?:,|[.!?]|$)`))
	}
	for _, f := range grFillers {
		strip(f, regexp.MustCompile(`(?i)(,\s*)?\b`+regexp.QuoteMeta(f)+`\b(\s*,)?`))
	}
	line = regexp.MustCompile(`\s{2,}`).ReplaceAllString(line, " ")
	line = regexp.MustCompile(`\s+([,.!?])`).ReplaceAllString(line, "$1")
	line = regexp.MustCompile(`^[,\s]+`).ReplaceAllString(line, "")
	line = regexp.MustCompile(`,\s*,`).ReplaceAllString(line, ",")
	if line != "" {
		line = strings.ToUpper(line[:1]) + line[1:]
	}
	return strings.TrimSpace(line)
}

// plainThought (1.26): thoughts (and the memories made from them) are plain English: no fillers, pet names or
// interjections from someone's speech style. Their traits shape what they think, not how it's worded.
var plainDrop = regexp.MustCompile(`(?i)(,\s*)?\b(literally|high[- ]?key|low[- ]?key|no cap|deadass|on god|bro|bruh|babe|bestie|fam|brah|dawg|sweetheart|sweetie|honey|darling|coño|oye|asere|sak pase|wah gwan|like,)\b(\s*[,!]+)?`)

func plainThought(t string) string {
	t = plainDrop.ReplaceAllString(t, " ")
	t = regexp.MustCompile(`\s{2,}`).ReplaceAllString(t, " ")
	t = regexp.MustCompile(`\s+([,.!?])`).ReplaceAllString(t, "$1")
	t = regexp.MustCompile(`^[,\s]+`).ReplaceAllString(t, "")
	t = strings.TrimSpace(t)
	if t != "" {
		t = strings.ToUpper(t[:1]) + t[1:]
	}
	return t
}

// varietyNote (1.31): the line that goes into the prompt with their own recent lines.
func varietyNote(n NPC) []string {
	l := recentOwnLines(n, 5)
	if len(l) < 2 {
		return nil
	}
	return []string{"Things you said lately (say something NEW: don't reuse their openings, phrases, jokes, questions or topics; vary how you start): \"" + strings.Join(l, "\" / \"") + "\""}
}

// repeatedTopicNote (2.0.31): a word this person keeps coming back to in their own recent lines and texts (three
// or more of their last dozen): they're told to leave it alone this time. Someone with a health detail in their
// profile ("check my levels") brought it up at every meeting; this costs no extra AI call.
var topicStop = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`about above after again against almost alone along already always another anyone anything around
	because before being better between bring can't could didn't doesn't doing don't down enough every everything gonna gotta
	going great having here just know like little looking maybe might more much need never nothing really right should since
	some something still sure take tell than thank thanks that that's their them then there these they thing things think
	this those though through today tonight told toward under until wanna want well were what when where which while who
	whole will with without would yeah your you're you've yours jason lucia sweetheart honey darlin' baby people place
	night time coming come gonna right okay alright today later first last around`) {
		topicStop[w] = true
	}
}

func repeatedTopicNote(n NPC) []string {
	var lines []string
	for i := len(n.History) - 1; i >= 0 && len(lines) < 12; i-- {
		if n.History[i].Speaker == n.Name && time.Since(n.History[i].Time) < 24*time.Hour {
			lines = append(lines, spokenPart(n.History[i].Text))
		}
	}
	th := thread(n.Key)
	for i, k := len(th)-1, 0; i >= 0 && k < 8; i-- {
		if th[i].From == "npc" {
			lines = append(lines, th[i].Text)
			k++
		}
	}
	if len(lines) < 3 {
		return nil
	}
	count := map[string]int{}
	for _, l := range lines {
		seen := map[string]bool{}
		for _, w := range strings.FieldsFunc(strings.ToLower(l), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r == '\'')
		}) {
			w = strings.Trim(w, "'")
			if len(w) < 5 || topicStop[w] || seen[w] {
				continue
			}
			seen[w] = true
			count[w]++
		}
	}
	var hot []string
	for w, c := range count {
		if c >= 3 && c*3 >= len(lines) {
			hot = append(hot, w)
		}
	}
	if len(hot) == 0 {
		return nil
	}
	sort.Strings(hot)
	if len(hot) > 4 {
		hot = hot[:4]
	}
	return []string{"You keep bringing up the same thing (" + strings.Join(hot, ", ") + "): don't mention it at all this time, and don't use it as a reason to leave. Talk about something else."}
}

// tameSpanish (2.0.53): Spanish interjections ("mira", "coño", "oye", "mijo") at most one in a line, and none if
// they used one in any of their last five lines. The dialect pass and the dialogue model sprinkled them into
// nearly every Hispanic character's line ("Mira... you needin' a loan or somethin', coño?"), which nobody really
// talks like. Real swearing in Spanish ("carajo", "pendejo") is left alone.
var spanishTics = []string{"mira", "coño", "cono", "oye", "ay", "asere", "mijo", "mija"}

var spanishTicRe = regexp.MustCompile(`(?i)(^|[^\p{L}])(` + strings.Join(spanishTics, "|") + `)([^\p{L}]|$)`)

func tameSpanish(n NPC, line string) string {
	budget := 1
	k := 0
	for i := len(n.History) - 1; i >= 0 && k < 5; i-- {
		if n.History[i].Speaker == n.Name {
			k++
			if spanishTicRe.MatchString(n.History[i].Text) {
				budget = 0
			}
		}
	}
	kept := 0
	for {
		loc := spanishTicRe.FindStringSubmatchIndex(line)
		if loc == nil {
			break
		}
		ws, we := loc[4], loc[5]
		if kept < budget {
			kept++
			// keep this one: look for more after it
			rest := tameSpanishAfter(line[we:], &kept, budget)
			line = line[:we] + rest
			break
		}
		line = dropWord(line, ws, we)
	}
	line = regexp.MustCompile(`\s{2,}`).ReplaceAllString(line, " ")
	line = regexp.MustCompile(`\s+([,.!?])`).ReplaceAllString(line, "$1")
	line = regexp.MustCompile(`^[,.\s]+`).ReplaceAllString(line, "")
	line = regexp.MustCompile(`,\s*([,.!?])`).ReplaceAllString(line, "$1")
	line = strings.TrimSpace(line)
	if line != "" {
		r := []rune(line)
		line = strings.ToUpper(string(r[0])) + string(r[1:])
	}
	return line
}

func tameSpanishAfter(s string, kept *int, budget int) string {
	for {
		loc := spanishTicRe.FindStringSubmatchIndex(s)
		if loc == nil {
			return s
		}
		s = dropWord(s, loc[4], loc[5])
	}
}

// dropWord: the word at [ws, we) out, with a comma or "..." right after it.
func dropWord(line string, ws, we int) string {
	end := we
	for end < len(line) && (line[end] == ',' || line[end] == '.' && strings.HasPrefix(line[end:], "...")) {
		if line[end] == '.' {
			end += 3
		} else {
			end++
		}
	}
	return line[:ws] + " " + line[end:]
}
