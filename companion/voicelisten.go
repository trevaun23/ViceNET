package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Listening to voices (2.0.21): before a voice from the account is catalogued, ViceNet has it say one test line
// and measures the audio itself (pitch, how much the pitch moves, how bright or rough it is): male or female from
// the pitch, a rough age band, and words for the sound. With a "Listening" model that takes audio (Gemini via
// OpenRouter by default), the clip is also played to it and it describes age, accent and character from the sound.
// The name and the provider's own description only come in where the sound can't decide.

const listenLine = "Hey, how you doing? I was just on my way down to the beach. Crazy day out here, I swear this city never sleeps."

type VoiceSound struct {
	F0         float64 `json:"f0"`        // median pitch, Hz
	F0Spread   float64 `json:"f0_spread"` // pitch movement, semitones (standard deviation)
	Voiced     float64 `json:"voiced"`    // share of the clip that's voiced
	Bright     float64 `json:"bright"`    // high-frequency share (zero crossings), 0..1
	Rough      float64 `json:"rough"`     // frame-to-frame pitch jitter, 0..1
	Sex        string  `json:"sex"`       // male | female | unsure
	AgeBand    string  `json:"age_band"`  // young | adult | older | unsure
	Words      string  `json:"words"`     // "deep, steady, rough"
	Heard      string  `json:"heard"`     // the Listening model's description ("" = none)
	HeardMale  *bool   `json:"heard_male,omitempty"`
	HeardAge   int     `json:"heard_age,omitempty"`
	HeardAccnt string  `json:"heard_accent,omitempty"`
	HeardStyle string  `json:"heard_style,omitempty"`
}

// speakAs: one test line in this provider's voice (whatever the current TTS engine is).
func speakAs(provider, voice, text string) (*PCM, error) {
	c := C()
	switch provider {
	case "inworld":
		return inworldSpeech(c, text, voice, nil)
	case "elevenlabs":
		return elevenLabsSpeech(c, text, voice, nil)
	case "gemini", "gemini_tts":
		return geminiSpeech(c, text, voice, nil)
	}
	return nil, fmt.Errorf("can't voice %s here", provider)
}

// analyseVoice: pitch by autocorrelation over 40 ms frames (10 ms hop), 60-420 Hz.
func analyseVoice(p *PCM) VoiceSound {
	var vs VoiceSound
	if p == nil || p.Rate <= 0 || len(p.Data) < p.Rate/2 {
		vs.Sex, vs.AgeBand = "unsure", "unsure"
		return vs
	}
	x := make([]float64, len(p.Data))
	for i, v := range p.Data {
		x[i] = float64(v) / 32768
	}
	sr := float64(p.Rate)
	win, hop := int(0.04*sr), int(0.01*sr)
	minLag, maxLag := int(sr/420), int(sr/60)
	// energy threshold: frames louder than 30% of the loud ones
	var energies []float64
	for i := 0; i+win < len(x); i += hop {
		e := 0.0
		for _, v := range x[i : i+win] {
			e += v * v
		}
		energies = append(energies, e/float64(win))
	}
	if len(energies) == 0 {
		vs.Sex, vs.AgeBand = "unsure", "unsure"
		return vs
	}
	sorted := append([]float64(nil), energies...)
	sort.Float64s(sorted)
	thr := sorted[len(sorted)*9/10] * 0.08
	var f0s []float64
	zc, zn := 0.0, 0.0
	for fi, i := 0, 0; i+win+maxLag < len(x); fi, i = fi+1, i+hop {
		if energies[fi] < thr {
			continue
		}
		fr := x[i : i+win]
		for k := 1; k < len(fr); k++ {
			if (fr[k] >= 0) != (fr[k-1] >= 0) {
				zc++
			}
		}
		zn += float64(len(fr))
		e0 := 0.0
		for _, v := range fr {
			e0 += v * v
		}
		best, bl := 0.0, 0
		for lag := minLag; lag <= maxLag; lag++ {
			s, e1 := 0.0, 0.0
			for k := 0; k < win; k++ {
				s += fr[k] * x[i+k+lag]
				e1 += x[i+k+lag] * x[i+k+lag]
			}
			if d := math.Sqrt(e0 * e1); d > 0 {
				if r := s / d; r > best {
					best, bl = r, lag
				}
			}
		}
		if best > 0.55 && bl > 0 {
			f0s = append(f0s, sr/float64(bl))
		}
	}
	vs.Voiced = float64(len(f0s)) / float64(len(energies))
	if zn > 0 {
		vs.Bright = math.Min(1, zc/zn*8)
	}
	if len(f0s) < 8 {
		vs.Sex, vs.AgeBand = "unsure", "unsure"
		return vs
	}
	s := append([]float64(nil), f0s...)
	sort.Float64s(s)
	vs.F0 = s[len(s)/2]
	var semis []float64
	jit, jn := 0.0, 0.0
	for i, f := range f0s {
		semis = append(semis, 12*math.Log2(f/vs.F0))
		if i > 0 {
			d := math.Abs(f-f0s[i-1]) / f0s[i-1]
			if d < 0.2 { // octave jumps aren't jitter
				jit += d
				jn++
			}
		}
	}
	m := 0.0
	for _, v := range semis {
		m += v
	}
	m /= float64(len(semis))
	sd := 0.0
	for _, v := range semis {
		sd += (v - m) * (v - m)
	}
	vs.F0Spread = math.Sqrt(sd / float64(len(semis)))
	if jn > 0 {
		vs.Rough = math.Min(1, jit/jn*12)
	}
	switch {
	case vs.F0 < 155:
		vs.Sex = "male"
	case vs.F0 > 175:
		vs.Sex = "female"
	default:
		vs.Sex = "unsure"
	}
	// a rough age band from pitch (only rough: pitch says more about sex than age)
	switch vs.Sex {
	case "male":
		switch {
		case vs.F0 >= 135:
			vs.AgeBand = "young"
		case vs.F0 < 100:
			vs.AgeBand = "older"
		default:
			vs.AgeBand = "adult"
		}
	case "female":
		switch {
		case vs.F0 >= 225:
			vs.AgeBand = "young"
		case vs.F0 < 180:
			vs.AgeBand = "older"
		default:
			vs.AgeBand = "adult"
		}
	default:
		vs.AgeBand = "unsure"
	}
	var w []string
	switch {
	case vs.Sex == "male" && vs.F0 < 105, vs.Sex == "female" && vs.F0 < 180:
		w = append(w, "deep")
	case vs.Sex == "male" && vs.F0 > 140, vs.Sex == "female" && vs.F0 > 235:
		w = append(w, "high")
	}
	switch {
	case vs.F0Spread < 1.6:
		w = append(w, "flat, steady delivery")
	case vs.F0Spread > 3.5:
		w = append(w, "lively, expressive")
	}
	if vs.Rough > 0.35 {
		w = append(w, "rough, gravelly")
	}
	if vs.Voiced < 0.45 {
		w = append(w, "breathy")
	}
	vs.Words = strings.Join(w, ", ")
	return vs
}

// pcmWAV: 16-bit mono WAV bytes.
func pcmWAV(p *PCM) []byte {
	var b bytes.Buffer
	n := len(p.Data) * 2
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+n))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(p.Rate), uint32(p.Rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(n))
	_ = binary.Write(&b, binary.LittleEndian, p.Data)
	return b.Bytes()
}

// listenWithModel: the clip played to the Listening role's model (one that accepts audio).
func listenWithModel(p *PCM, name string) (desc string, male *bool, age int, accent, style string, err error) {
	if !roleUsable("listening") {
		return "", nil, 0, "", "", fmt.Errorf("no Listening model")
	}
	clip := p
	if max := p.Rate * 8; len(p.Data) > max { // 8 s is plenty
		clip = &PCM{Rate: p.Rate, Data: p.Data[:max]}
	}
	prompt := "Listen to this voice (a text-to-speech voice saying one line). Judge ONLY from the sound, not the words. " +
		"Answer with JSON only: {\"male\": true/false, \"age\": number, \"accent\": \"short accent label\", \"style\": \"6-14 words: pace, pitch, texture, attitude, the kind of person\", \"description\": \"one sentence on how it sounds\"}"
	out, err := chat("listening", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: prompt},
		{Type: "input_audio", InputAudio: &InputAudio{Data: base64.StdEncoding.EncodeToString(pcmWAV(clip)), Format: "wav"}},
	}}}, "Voice listening")
	if err != nil {
		return "", nil, 0, "", "", err
	}
	out = stripThinking(out)
	i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
	if i < 0 || j <= i {
		return "", nil, 0, "", "", fmt.Errorf("not JSON: %s", truncate(out, 80))
	}
	var r struct {
		Male        *bool  `json:"male"`
		Age         int    `json:"age"`
		Accent      string `json:"accent"`
		Style       string `json:"style"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal([]byte(out[i:j+1]), &r); err != nil {
		return "", nil, 0, "", "", err
	}
	return strings.TrimSpace(r.Description), r.Male, r.Age, strings.TrimSpace(r.Accent), strings.TrimSpace(r.Style), nil
}

// listenToVoice: the whole listening step for one account voice.
func listenToVoice(provider string, v AccountVoice) (VoiceSound, error) {
	pcm, err := speakAs(provider, v.ID, listenLine)
	if err != nil {
		return VoiceSound{Sex: "unsure", AgeBand: "unsure"}, err
	}
	vs := analyseVoice(pcm)
	if d, m, a, acc, st, err := listenWithModel(pcm, v.Name); err == nil {
		vs.Heard, vs.HeardMale, vs.HeardAge, vs.HeardAccnt, vs.HeardStyle = d, m, a, acc, st
	} else if roleUsable("listening") {
		logf("voice listening (%s %s): %v", provider, v.Name, err)
	}
	return vs, nil
}

func ageFromBand(b string, fallback int) int {
	switch b {
	case "young":
		return 24
	case "adult":
		return 38
	case "older":
		return 60
	}
	return fallback
}

// jawEnvelope (2.0.21): the line's loudness every stepMs as 0-f, for the jaw on the face rig. The loud parts of
// this line open it most (scaled to its own 90th percentile), quiet gaps close it, and it never sits wide open.
func jawEnvelope(p *PCM, stepMs int) string {
	if p == nil || p.Rate <= 0 || len(p.Data) == 0 {
		return ""
	}
	n := p.Rate * stepMs / 1000
	if n <= 0 {
		return ""
	}
	var rms []float64
	for i := 0; i < len(p.Data) && len(rms) < 1600; i += n {
		e, k := 0.0, 0
		for j := i; j < i+n && j < len(p.Data); j++ {
			v := float64(p.Data[j]) / 32768
			e += v * v
			k++
		}
		rms = append(rms, math.Sqrt(e/float64(max(k, 1))))
	}
	s := append([]float64(nil), rms...)
	sort.Float64s(s)
	ref := s[len(s)*9/10]
	if ref < 1e-4 {
		return strings.Repeat("0", len(rms))
	}
	var b strings.Builder
	for _, r := range rms {
		x := r / ref
		if x < 0.12 {
			x = 0
		}
		x = math.Min(1, math.Sqrt(x)) * 0.9
		b.WriteByte("0123456789abcdef"[int(x*15+0.5)])
	}
	return b.String()
}
