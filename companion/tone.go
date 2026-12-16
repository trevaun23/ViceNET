package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Tone of voice per line (1.5). The dialogue model ends each reply with "TONE: word"; the word changes how the
// line is spoken on every engine (ElevenLabs voice settings or v3 audio tags, Inworld emotion markup and speed,
// OpenAI gpt-4o-mini-tts instructions, Windows voices' rate and pitch, Piper's speed), and picks the facial
// mood. Without one the default tone is used, which is deliberately not cheerful.

type toneDef struct {
	Name      string
	Inworld   string  // Inworld markup tag at the start of the text ("" = none)
	Rate      float64 // speed multiplier (1 = normal)
	Stability float64 // ElevenLabs stability (lower = more expressive)
	Style     float64 // ElevenLabs style exaggeration
	SapiRate  int     // -10..10 added to the voice's rate
	SapiPitch string  // SSML pitch ("" = the voice's own)
	Direction string  // spoken-direction for instruction-following TTS
	Face      string  // facial mood: neutral, angry, happy, sad, scared, flirty, drunk, tired
}

var tones = map[string]toneDef{
	"neutral":     {Inworld: "", Rate: 1, Stability: 0.55, Style: 0.1, Direction: "flat, matter-of-fact, unimpressed, not cheerful", Face: "neutral"},
	"bored":       {Inworld: "", Rate: 0.93, Stability: 0.65, Style: 0.05, SapiRate: -2, SapiPitch: "low", Direction: "bored, flat, monotone, can't be bothered", Face: "tired"},
	"tired":       {Inworld: "[sigh]", Rate: 0.9, Stability: 0.6, Style: 0.1, SapiRate: -2, SapiPitch: "low", Direction: "worn out, sighing, low energy", Face: "tired"},
	"annoyed":     {Inworld: "[angry]", Rate: 1.05, Stability: 0.4, Style: 0.35, SapiRate: 1, Direction: "irritated, clipped, impatient", Face: "angry"},
	"angry":       {Inworld: "[angry]", Rate: 1.1, Stability: 0.3, Style: 0.6, SapiRate: 2, SapiPitch: "high", Direction: "angry, loud, aggressive", Face: "angry"},
	"shouting":    {Inworld: "[angry]", Rate: 1.12, Stability: 0.25, Style: 0.75, SapiRate: 3, SapiPitch: "x-high", Direction: "yelling, furious, at full volume", Face: "angry"},
	"threatening": {Inworld: "[angry]", Rate: 0.92, Stability: 0.45, Style: 0.5, SapiRate: -1, SapiPitch: "low", Direction: "low, cold, menacing, slow and quiet", Face: "angry"},
	"suspicious":  {Inworld: "", Rate: 0.96, Stability: 0.5, Style: 0.3, SapiRate: -1, Direction: "suspicious, guarded, wary", Face: "neutral"},
	"sarcastic":   {Inworld: "", Rate: 1, Stability: 0.4, Style: 0.45, Direction: "dry, sarcastic, mocking", Face: "neutral"},
	"amused":      {Inworld: "[laughing]", Rate: 1.03, Stability: 0.4, Style: 0.4, Direction: "amused, chuckling, smirking", Face: "happy"},
	"happy":       {Inworld: "[happy]", Rate: 1.05, Stability: 0.4, Style: 0.4, SapiRate: 1, SapiPitch: "high", Direction: "genuinely pleased", Face: "happy"},
	"excited":     {Inworld: "[happy]", Rate: 1.12, Stability: 0.3, Style: 0.65, SapiRate: 2, SapiPitch: "high", Direction: "hyped, excited, fast", Face: "happy"},
	"flirty":      {Inworld: "[whispering]", Rate: 0.95, Stability: 0.4, Style: 0.5, SapiRate: -1, Direction: "flirty, teasing, low and smooth", Face: "flirty"},
	"nervous":     {Inworld: "[fearful]", Rate: 1.08, Stability: 0.3, Style: 0.45, SapiRate: 2, Direction: "nervous, shaky, stammering", Face: "scared"},
	"scared":      {Inworld: "[fearful]", Rate: 1.15, Stability: 0.25, Style: 0.7, SapiRate: 3, SapiPitch: "high", Direction: "terrified, panicked, breathless", Face: "scared"},
	"sad":         {Inworld: "[sad]", Rate: 0.9, Stability: 0.5, Style: 0.45, SapiRate: -2, SapiPitch: "low", Direction: "sad, quiet, defeated", Face: "sad"},
	"disgusted":   {Inworld: "[disgusted]", Rate: 1, Stability: 0.4, Style: 0.5, Direction: "disgusted, repulsed", Face: "angry"},
	"surprised":   {Inworld: "[surprised]", Rate: 1.08, Stability: 0.35, Style: 0.5, SapiRate: 1, SapiPitch: "high", Direction: "caught off guard, surprised", Face: "neutral"},
	"whispering":  {Inworld: "[whispering]", Rate: 0.92, Stability: 0.55, Style: 0.3, SapiRate: -2, SapiPitch: "low", Direction: "whispering, hushed", Face: "neutral"},
	"drunk":       {Inworld: "", Rate: 0.88, Stability: 0.25, Style: 0.6, SapiRate: -3, Direction: "drunk, slurring, loose", Face: "drunk"},
	"confident":   {Inworld: "", Rate: 1, Stability: 0.5, Style: 0.35, SapiPitch: "low", Direction: "cocky, confident, laid back", Face: "neutral"},
	"pleading":    {Inworld: "[sad]", Rate: 1.05, Stability: 0.3, Style: 0.6, SapiRate: 1, SapiPitch: "high", Direction: "begging, desperate", Face: "scared"},
}

var toneSyn = map[string]string{
	"irritated": "annoyed", "impatient": "annoyed", "grumpy": "annoyed", "frustrated": "annoyed", "rude": "annoyed", "dismissive": "bored",
	"furious": "angry", "mad": "angry", "hostile": "angry", "aggressive": "angry", "yelling": "shouting", "screaming": "scared",
	"menacing": "threatening", "cold": "threatening", "intimidating": "threatening", "guarded": "suspicious", "wary": "suspicious",
	"mocking": "sarcastic", "dry": "sarcastic", "teasing": "flirty", "seductive": "flirty", "laughing": "amused", "playful": "amused",
	"cheerful": "happy", "friendly": "happy", "warm": "happy", "hyped": "excited", "anxious": "nervous", "afraid": "scared",
	"terrified": "scared", "panicked": "scared", "fearful": "scared", "upset": "sad", "depressed": "sad", "calm": "neutral",
	"flat": "neutral", "casual": "neutral", "indifferent": "bored", "exhausted": "tired", "sleepy": "tired", "shocked": "surprised",
	"hushed": "whispering", "quiet": "whispering", "cocky": "confident", "smug": "confident", "begging": "pleading", "desperate": "pleading",
	"tipsy": "drunk", "high": "drunk", "grossed out": "disgusted",
}

// normTone: a tone word from the model (or a setting) as one of the known tones, "" if not recognised.
func normTone(w string) string {
	w = strings.ToLower(strings.Trim(strings.TrimSpace(w), "[]().,!*\"'"))
	if f := strings.Fields(w); len(f) > 0 {
		w = f[0]
	}
	if _, ok := tones[w]; ok {
		return w
	}
	return toneSyn[w]
}

func toneOf(name string) toneDef {
	if t, ok := tones[normTone(name)]; ok {
		t.Name = normTone(name)
		return t
	}
	d := normTone(C().DefaultTone)
	if d == "" {
		d = "neutral"
	}
	t := tones[d]
	t.Name = d
	return t
}

var toneLineRe = regexp.MustCompile(`(?im)^\s*\**tone\**\s*[:=]\s*\[?([a-z ]{2,30})\]?\s*$`)
var toneTagRe = regexp.MustCompile(`^\s*[\[(]([a-zA-Z ]{3,20})[\])]\s*`)

// splitTone takes "TONE: annoyed" (or a leading "[annoyed]") out of a reply.
// (1.31) a tone word the model put in the line itself ("Dry *checks phone* Worry about...", "...right. Dry"):
// taken out of what's said and used as the tone
var (
	leadToneRe  = regexp.MustCompile(`^\s*([A-Za-z]+)\s*(?:[:—–]|-\s|\*)`)
	trailToneRe = regexp.MustCompile(`([.!?…])\s+([A-Za-z]+)\.?\s*$`)
)

func stripToneWords(line string) (string, string) {
	if m := leadToneRe.FindStringSubmatchIndex(line); m != nil {
		if t := normTone(line[m[2]:m[3]]); t != "" {
			rest := strings.TrimLeft(line[m[3]:], " :—–-")
			if strings.TrimSpace(rest) != "" {
				return strings.TrimSpace(rest), t
			}
		}
	}
	if m := trailToneRe.FindStringSubmatchIndex(line); m != nil {
		if t := normTone(line[m[4]:m[5]]); t != "" {
			return strings.TrimSpace(line[:m[3]]), t
		}
	}
	return line, ""
}

func splitTone(reply string) (string, string) {
	r, t := splitToneRaw(reply)
	r2, t2 := stripToneWords(r)
	if t == "" {
		t = t2
	}
	return r2, t
}

func splitToneRaw(reply string) (string, string) {
	if m := toneLineRe.FindStringSubmatchIndex(reply); m != nil {
		t := normTone(reply[m[2]:m[3]])
		return strings.TrimSpace(reply[:m[0]] + reply[m[1]:]), t
	}
	if m := toneTagRe.FindStringSubmatchIndex(reply); m != nil {
		if t := normTone(reply[m[2]:m[3]]); t != "" {
			return strings.TrimSpace(reply[m[1]:]), t
		}
	}
	return reply, ""
}

func toneNames() []string {
	var l []string
	for _, k := range []string{"neutral", "bored", "tired", "annoyed", "angry", "shouting", "threatening", "suspicious", "sarcastic", "amused", "happy", "excited", "flirty", "nervous", "scared", "sad", "disgusted", "surprised", "whispering", "drunk", "confident", "pleading"} {
		l = append(l, k)
	}
	return l
}

// sapiToneSpec: the Windows voice spec with the tone's rate and pitch applied.
func sapiToneSpec(spec string, t toneDef) string {
	if t.SapiRate == 0 && t.SapiPitch == "" {
		return spec
	}
	name, rate, pitch := parseVoiceSpecAny(spec)
	rate += t.SapiRate
	if rate > 10 {
		rate = 10
	}
	if rate < -10 {
		rate = -10
	}
	if t.SapiPitch != "" && (pitch == "" || pitch == "medium") {
		pitch = t.SapiPitch
	}
	return fmt.Sprintf("%s@rate=%d,pitch=%s", name, rate, pitch)
}

// parseVoiceSpecAny: like the Windows parseVoiceSpec, available on every platform (tests).
func parseVoiceSpecAny(spec string) (name string, rate int, pitch string) {
	pitch = "medium"
	name = spec
	if i := strings.Index(spec, "@"); i >= 0 {
		name = spec[:i]
		for _, kv := range strings.Split(spec[i+1:], ",") {
			f := strings.SplitN(kv, "=", 2)
			if len(f) != 2 {
				continue
			}
			switch strings.TrimSpace(f[0]) {
			case "rate":
				fmt.Sscan(f[1], &rate)
			case "pitch":
				pitch = strings.TrimSpace(f[1])
			}
		}
	}
	return strings.TrimSpace(name), rate, pitch
}

// ---------------------------------------------------------------- faces

// GTA V's facial clip names; GTA VI's aren't known yet, so these are a best guess and editable in config
// (face_talk, face_moods). The plugin only plays a clip whose dictionary loads, so a wrong name does nothing.
func defaultFaceMoods() map[string]string {
	return map[string]string{
		"neutral": "mood_normal_1@facials@gen_male@base", "angry": "mood_angry_1@facials@gen_male@base",
		"happy": "mood_happy_1@facials@gen_male@base", "sad": "mood_sulk_1@facials@gen_male@base",
		"scared": "mood_stressed_1@facials@gen_male@base", "flirty": "mood_smug_1@facials@gen_male@base",
		"drunk": "mood_drunk_1@facials@gen_male@base", "tired": "mood_sleeping_1@facials@gen_male@base",
	}
}

func faceCmd(id, spec string) { faceCmdQ(id, spec, false) }

// faceCmdQ: quiet = only when the game's own lip sync (the silent vanilla line) isn't moving the mouth.
func faceCmdQ(id, spec string, quiet bool) {
	i := strings.LastIndex(spec, "@")
	if id == "" || i <= 0 {
		return
	}
	anim, dict := spec[:i], spec[i+1:]
	// the dictionary is the part after the first "@" for names like mood_x@facials@gen_male@base
	if j := strings.Index(spec, "@"); j > 0 {
		anim, dict = spec[:j], spec[j+1:]
	}
	// GTA VI's anim natives take name hashes (openrage's native DB)
	q := "0"
	if quiet {
		q = "1"
	}
	sendCmd("FACE", id, fmt.Sprint(joaat(anim)), fmt.Sprint(joaat(dict)), q)
}

// faceWhileSpeaking: the mood clip for the line's tone, then the mouth: with word timing from the TTS engine
// (visemes), the talking clip starts with each burst of words and the mood face closes the mouth in pauses;
// without it, the talking clip every 2.5 s until done closes (a guess from the text).
func faceWhileSpeaking(id, tone string, words []WordTime, done <-chan struct{}) {
	c := C()
	if !c.FaceAnims || id == "" {
		return
	}
	mood := c.FaceMoods[toneOf(tone).Face]
	if mood != "" {
		faceCmd(id, mood)
	}
	if c.FaceTalk == "" {
		return
	}
	// (1.31) with the game's own lip sync on, the talking clip (PLAY_FACIAL_ANIM) is still sent, but ViceNet.asi
	// plays it only while that silent vanilla line isn't moving the mouth (it didn't start, or it ended early)
	quiet := c.LipsyncGame
	talk := func() { faceCmdQ(id, c.FaceTalk, quiet) }
	if len(words) > 0 {
		t0 := time.Now()
		lastTalk, prevEnd := -10.0, 0.0
		for _, w := range words {
			gap := w.Start - prevEnd
			if gap > 0.45 && mood != "" && prevEnd > 0 {
				// a pause: close the mouth
				if !sleepUntil(t0, prevEnd+0.05, done) {
					return
				}
				faceCmd(id, mood)
			}
			if gap > 0.3 || w.Start-lastTalk >= 2.2 {
				if !sleepUntil(t0, w.Start, done) {
					return
				}
				talk()
				lastTalk = w.Start
			}
			prevEnd = w.End
		}
		if sleepUntil(t0, prevEnd+0.05, done) && mood != "" {
			faceCmd(id, mood)
		}
		return
	}
	t := timeTicker(2500)
	defer t.Stop()
	talk()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			talk()
		}
	}
}

// sleepUntil waits until sec seconds after t0; false if done closed first.
func sleepUntil(t0 time.Time, sec float64, done <-chan struct{}) bool {
	d := time.Until(t0.Add(time.Duration(sec * float64(time.Second))))
	if d <= 0 {
		return true
	}
	select {
	case <-done:
		return false
	case <-time.After(d):
		return true
	}
}
