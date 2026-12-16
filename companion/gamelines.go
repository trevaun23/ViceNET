package main

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

// Game voice lines (1.10). GTA VI doesn't make speech on the fly: every NPC line is a recording in audio.rpf
// with its mouth movement (visemes) baked in, picked by a speech context (GENERIC_HI, GENERIC_THANKS...). So the
// closest thing to "the game's own TTS" is to have the NPC say a real recorded line of that kind, in their own
// voice, with the game's own lip sync. ViceNet can do that for lines whose meaning a recorded line covers:
//   off    every line is spoken by the TTS engine (default)
//   short  short lines that are a greeting, thanks, goodbye, yes/no, an insult, fear... use a recorded line;
//          everything else uses the TTS engine
//   all    every line uses the closest recorded line (the words differ from what the AI wrote)
// The words actually said are written down from the game's audio (like any vanilla line) and shown.

type ctxRule struct {
	re  *regexp.Regexp
	ctx string
}

var gameLineRules = []ctxRule{
	{regexp.MustCompile(`(?i)^(hey|hi|hello|yo|sup|what'?s up|wassup|ayy?|hola|oye)\b[\s\w,!.']{0,14}$`), "GENERIC_HI"},
	{regexp.MustCompile(`(?i)\b(how'?s it goin'?g?|how you doin'?g?|how are you)\b`), "GENERIC_HOWS_IT_GOING"},
	{regexp.MustCompile(`(?i)^(thanks|thank you|thx|appreciate it|gracias|preciate it)\b`), "GENERIC_THANKS"},
	{regexp.MustCompile(`(?i)^(bye|later|see ya|see you|peace|i'?m out|catch you later|adios)\b`), "GENERIC_BYE"},
	{regexp.MustCompile(`(?i)^(yeah|yes|yep|sure|ok(ay)?|alright|bet|fine)[.! ]*$`), "GENERIC_YES"},
	{regexp.MustCompile(`(?i)^(no|nah|nope|hell no|no way)[.! ]*$`), "GENERIC_NO"},
	{regexp.MustCompile(`(?i)^(whatever|who cares|don'?t care)\b`), "GENERIC_WHATEVER"},
	{regexp.MustCompile(`(?i)\b(fuck (you|off)|asshole|piece of shit|go to hell|screw you|bitch)\b`), "GENERIC_INSULT_HIGH"},
	{regexp.MustCompile(`(?i)\b(shit|damn|fuck)\b[!.]*$`), "GENERIC_CURSE_HIGH"},
	{regexp.MustCompile(`(?i)\b(please don'?t|help( me)?!|oh god|don'?t shoot|i'?m sorry)\b`), "GENERIC_FRIGHTENED_HIGH"},
}

// gameLineFor: the speech context for a line, or "" when it should go to the TTS engine.
func gameLineFor(text, tone string) string {
	mode := C().GameLines
	if mode != "short" && mode != "all" {
		return ""
	}
	t := strings.TrimSpace(text)
	words := len(strings.Fields(t))
	for _, r := range gameLineRules {
		if r.re.MatchString(t) && (mode == "all" || words <= 8) {
			return r.ctx
		}
	}
	if mode != "all" {
		return ""
	}
	// all: the closest by tone
	switch toneOf(tone).Face {
	case "angry":
		return "GENERIC_INSULT_HIGH"
	case "scared":
		return "GENERIC_FRIGHTENED_HIGH"
	case "happy", "flirty":
		return "GENERIC_HOWS_IT_GOING"
	}
	return "CHAT_STATE"
}

var (
	glMu      sync.Mutex
	glPending = map[string]time.Time{} // ped -> a game line we asked for (its transcription is shown as the subtitle)
)

func expectGameLine(id string) {
	glMu.Lock()
	glPending[id] = time.Now()
	glMu.Unlock()
}

// wasGameLine: the vanilla line from this ped is one ViceNet had it say (shown as its subtitle).
func wasGameLine(id string) bool {
	glMu.Lock()
	defer glMu.Unlock()
	t, ok := glPending[id]
	if ok && time.Since(t) < 20*time.Second {
		delete(glPending, id)
		return true
	}
	return false
}
