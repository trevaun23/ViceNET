package main

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Vanilla lines, written down: every line an NPC (or the player character) says in the game is recorded from
// the game's own audio and run through speech-to-text, so the logs, the conversation history and the people
// nearby know what was actually said ("Hey, watch it, pendejo!"), not "(says something)". NPCs react to them
// through the event bus like to anything else. The lines also become style examples for that game voice.

func transcribeWanted() bool {
	c := C()
	if !c.TranscribeVanilla || !c.LogVanillaSpeech || !runtimeIsWindows || c.STTProvider == "" {
		return false
	}
	if c.STTProvider == "whisper_local" {
		running, _ := whisperStatus()["running"].(bool)
		return running
	}
	p, ok := providerByID(c.STTProvider)
	return ok && (!p.NeedKey || providerKey(p) != "")
}

// placeholders waiting for the real text: logged as "(greets someone)" only if no text comes
var (
	vanMu      sync.Mutex
	vanPending = map[string]vanillaPending{}
)

type vanillaPending struct {
	speaker, text, ctx string
	player             bool
	at                 time.Time
}

func vanillaUnheard(id string) {
	vanMu.Lock()
	p, ok := vanPending[id]
	delete(vanPending, id)
	vanMu.Unlock()
	if ok {
		logVanillaPlaceholder(id, p)
	}
}

// logVanillaPlaceholder: a game line whose words couldn't be written down (too far, overlapping, speech-to-text
// off or failed). Nothing is shown or stored: not the conversation log, the history, any prompt, nor the Live
// Feed (1.13). Only the log file counts it; Settings shows the transcription status.
var vanUnwritten atomic.Int64

func logVanillaPlaceholder(id string, p vanillaPending) {
	vanUnwritten.Add(1)
	logf("game line not written down: %s [%s]", npcName(p.speaker), p.ctx)
}

// flushVanillaPending: placeholders whose text never came (say, speech-to-text is slow or failed).
func flushVanillaPending() {
	vanMu.Lock()
	var due []string
	for id, p := range vanPending {
		if time.Since(p.at) > 20*time.Second {
			due = append(due, id)
		}
	}
	vanMu.Unlock()
	for _, id := range due {
		vanillaUnheard(id)
	}
}

var whisperJunk = []string{"you", "thank you", "thanks for watching", "subtitles", "bye", "[music]", "(music)", "[silence]", "♪"}

func transcribeVanilla(id, hex, who string, player bool, pcm *PCM) {
	text, err := transcribe(resample(pcm, 16000))
	text = strings.TrimSpace(text)
	low := strings.ToLower(strings.Trim(text, ".!?, "))
	junk := err != nil || len([]rune(low)) < 2 || len([]rune(text)) > 240
	for _, j := range whisperJunk {
		if low == j || strings.Contains(low, "subtitles by") {
			junk = true
		}
	}
	if !junk {
		var ok bool
		if text, ok = cleanVanillaText(id, text); !ok {
			junk = true // (1.27) music, lyrics, "(upbeat music)": not speech
		}
	}
	if junk {
		vanillaUnheard(id)
		return
	}
	vanMu.Lock()
	p, had := vanPending[id]
	delete(vanPending, id)
	vanMu.Unlock()
	speaker := id
	if player {
		speaker = "player"
	}
	ctx := p.ctx
	if !had {
		ctx = "game line"
	}
	addDialogue(speaker, "", text, "vanilla", true, ctx)
	name := npcName(speaker)
	if !player {
		addHistory(id, name, text)
		saveVoiceLine(hex, who, text)
	}
	publish("vanilla", name, fmt.Sprintf("%q [%s]", text, ctx), nil)
	if wasGameLine(id) {
		showSubtitleFor(id, name, text, 0) // a game line ViceNet had them say: its real words
	} else if C().OverheadVanilla && !player {
		showSubtitleFor(id, name, text, 0xD8D8D8FF) // written down after the line: shown briefly over their head
	}
	docDialogue(fmt.Sprintf("[game] %s: %s", name, text))
	// the people around heard it: an event like any other, so they can react
	emitEvent("vanilla_line", map[string]any{"speaker": name, "text": text, "context": ctx}, speaker, "", EmitOpts{Text: fmt.Sprintf("%s said: \"%s\"", name, text), ShortLived: true, Importance: 3, Source: "game"})
}

// ---------------------------------------------------------------- the game's dialogue level

var (
	levelMu   sync.Mutex
	vanLevels []levelSample // recent vanilla lines: how loud the game played them, and from how far
)

type levelSample struct{ dist, db float64 }

func noteVanillaLevel(p *PCM, dist float64) {
	r := activeRMS(p)
	if r <= 0 || dist <= 0 || dist > 45 {
		return
	}
	levelMu.Lock()
	vanLevels = append(vanLevels, levelSample{dist, 20 * math.Log10(r)})
	if len(vanLevels) > 80 {
		vanLevels = vanLevels[len(vanLevels)-80:]
	}
	levelMu.Unlock()
}

// speechCurve: how loud the game plays NPC dialogue at a distance, fitted to the lines it measured:
// level(d) = at1m + slope*log10(d) dBFS. Until 8 lines are measured: -23 dBFS at 1 m, -20 dB per tenfold distance
// (inverse distance), which is close to RAGE's default speech rolloff.
func speechCurve() (at1m, slope float64, measured int) {
	levelMu.Lock()
	v := append([]levelSample(nil), vanLevels...)
	levelMu.Unlock()
	at1m, slope = -23, -20
	if len(v) < 8 {
		return at1m, slope, len(v)
	}
	var sx, sy, sxx, sxy float64
	for _, s := range v {
		x := math.Log10(math.Max(s.dist, 1))
		sx += x
		sy += s.db
		sxx += x * x
		sxy += x * s.db
	}
	n := float64(len(v))
	den := n*sxx - sx*sx
	if den > 1e-6 {
		slope = (n*sxy - sx*sy) / den
	}
	slope = math.Max(-35, math.Min(-8, slope))
	at1m = (sy - slope*sx) / n
	at1m = math.Max(-40, math.Min(-12, at1m))
	return at1m, slope, len(v)
}

// vanillaLevelDB: kept for the dashboard: the game's dialogue level at 1 m.
func vanillaLevelDB(def float64) float64 {
	a, _, n := speechCurve()
	if n < 8 {
		return def
	}
	return a
}

// dialogueTargetDB: what AI voices are levelled to before distance and the volume setting.
func dialogueTargetDB() float64 {
	db, _, _ := speechCurve() // AI lines are levelled to the game's level at 1 m; distance is applied when played
	if db < -34 {
		db = -34
	}
	if db > -18 {
		db = -18
	}
	return db
}

// speakerNear: the speaker of a game line is within "nearby" (or is the player).
func speakerNear(id string) bool {
	w := currentWorld()
	if w == nil {
		return false
	}
	if p, ok := w.ped(id); ok {
		return w.distToPlayer(p) <= nearbyR()+5
	}
	return id == w.Player.ID
}

// sttSlot: at most 3 game lines are being written down at once (a crowd can't run up a bill).
var sttBusy = make(chan struct{}, 3)

func sttSlot() bool {
	select {
	case sttBusy <- struct{}{}:
		go func() { time.Sleep(12 * time.Second); <-sttBusy }()
		return true
	default:
		return false
	}
}

// vanillaTextStatus: why game lines are (not) written down, for the dashboard and a one-time notice.
func vanillaTextStatus() string {
	c := C()
	switch {
	case !c.TranscribeVanilla:
		return "off (Settings → Game audio → Write down what game lines say)"
	case !c.LogVanillaSpeech:
		return "off (Log the game's own NPC lines is off)"
	case !runtimeIsWindows:
		return "needs Windows"
	case c.STTProvider == "":
		return "no speech-to-text provider (Voice input page / Whisper page)"
	case c.STTProvider == "whisper_local" && !transcribeWanted():
		return "local Whisper isn't running (Whisper page)"
	case !transcribeWanted():
		return "the speech-to-text provider has no API key"
	}
	if !loopbackRunning() {
		return "game audio capture isn't running (it needs Windows 10 2004+; see the log)"
	}
	return "on"
}

var vanStatusNoted bool

func noteVanillaTextStatus() {
	if vanStatusNoted {
		return
	}
	if st := vanillaTextStatus(); st != "on" && C().TranscribeVanilla {
		vanStatusNoted = true
		notify("Game lines can't be written down: " + st)
		publish("system", "", "Game lines aren't written down: "+st, nil)
	}
}

// activeRMS: the RMS of the parts of a clip that are louder than -50 dBFS (the speech, not the pauses).
func activeRMS(p *PCM) float64 {
	if p == nil {
		return 0
	}
	var sum float64
	n := 0
	for _, v := range p.Data {
		f := float64(v) / 32768
		if math.Abs(f) > 0.003 {
			sum += f * f
			n++
		}
	}
	if n < len(p.Data)/10 || n == 0 {
		return 0
	}
	return math.Sqrt(sum / float64(n))
}

func speechCurveText() string {
	a, s, n := speechCurve()
	src := fmt.Sprintf("measured from %d game lines", n)
	if n < 8 {
		src = fmt.Sprintf("default until 8 game lines are measured (%d so far)", n)
	}
	return fmt.Sprintf("%.0f dBFS at 1 m, %.0f dB at 5 m, %.0f dB at 15 m (%s)", a, a+s*math.Log10(5), a+s*math.Log10(15), src)
}

var (
	bracketRe   = regexp.MustCompile(`[\(\[\{][^\)\]\}]*[\)\]\}]`)
	musicWordRe = regexp.MustCompile(`(?i)\b(music|song|singing|sings|instrumental|beat|melody|lyrics?|radio|humming)\b`)
	recentVan   = map[string]time.Time{} // normalised line -> when it was heard (lyrics repeat)
)

// cleanVanillaText (1.27): what speech-to-text made of a game line, minus what isn't speech: sound captions in
// brackets ("(upbeat music)", "[laughs]"), music notes and song lyrics. Lines heard near a playing car radio,
// lines with music notes or a music caption, and the same words twice within two minutes are dropped: they're
// the radio, not a person.
func cleanVanillaText(id, text string) (string, bool) {
	if strings.ContainsAny(text, "♪♫♬♩") {
		return "", false
	}
	for _, m := range bracketRe.FindAllString(text, -1) {
		if musicWordRe.MatchString(m) {
			return "", false
		}
	}
	t := strings.TrimSpace(bracketRe.ReplaceAllString(text, " "))
	t = strings.Join(strings.Fields(t), " ")
	if len([]rune(strings.Trim(t, ".!?,- "))) < 2 {
		return "", false
	}
	if w := currentWorld(); w != nil && w.Player.Veh && radioOn(w.Player.Radio) {
		if p, ok := w.ped(id); ok && p.Inpv {
			return "", false // the radio in the car, not the passenger
		}
	}
	key := strings.ToLower(strings.Trim(t, ".!?, "))
	vanMu.Lock()
	defer vanMu.Unlock()
	if at, ok := recentVan[key]; ok && time.Since(at) < 2*time.Minute && len(key) > 8 {
		return "", false
	}
	recentVan[key] = time.Now()
	if len(recentVan) > 300 {
		for k, at := range recentVan {
			if time.Since(at) > 5*time.Minute {
				delete(recentVan, k)
			}
		}
	}
	return t, true
}
