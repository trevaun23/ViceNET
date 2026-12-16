package main

import (
	"math"
	"strings"
	"sync"
	"time"
)

// PCM is mono 16-bit audio.
type PCM struct {
	Rate  int
	Data  []int16
	Words []WordTime // when each word is spoken (from the TTS engine; nil = unknown)
}

// WordTime: one spoken word's timing in the audio (seconds), and its mouth shapes when the engine sends them.
type WordTime struct {
	Text       string `json:"text"`
	Start, End float64
	Visemes    []string `json:"visemes,omitempty"`
}

func (p *PCM) Duration() time.Duration {
	if p == nil || p.Rate == 0 {
		return 0
	}
	return time.Duration(float64(len(p.Data)) / float64(p.Rate) * float64(time.Second))
}

type utterance struct {
	id, name, text string
	voice          string
	tone           string // tone of voice (tone.go)
	gameCtx        string // say a recorded game line of this speech context instead of TTS (gamelines.go)
	vol            string // 1.17: "shout", "whisper", "self" (muttering) or "" (normal)
	narrator       bool
	npc            *NPC      // the speaker (voice cloning)
	groan          bool      // (2.1.9) an unconscious person's groan (local words, audio cached per voice)
	audio          chan *PCM // filled by the synth goroutine (nil = no audio)
	started        chan struct{}
	done           chan struct{}
}

var (
	speechQ     = make(chan *utterance, 64)
	synthSem    = make(chan struct{}, 2)
	speakingMu  sync.Mutex
	speakingNow int
)

func speechBusy() bool {
	speakingMu.Lock()
	defer speakingMu.Unlock()
	return speakingNow > 0 || len(speechQ) > 0
}

func enqueue(u *utterance) {
	u.audio = make(chan *PCM, 1)
	u.done = make(chan struct{})
	u.started = make(chan struct{})
	speakingMu.Lock()
	speakingNow++
	speakingMu.Unlock()
	// Start making the audio right away, so the next line is ready when the current one ends.
	go func() {
		synthSem <- struct{}{}
		defer func() { <-synthSem }()
		c := C()
		if c.TTSEngine == "off" || c.TTSEngine == "" || u.gameCtx != "" || spokenPart(u.text) == "" {
			u.audio <- nil // (a game line: the NPC says it in game)
			return
		}
		var pcm *PCM
		var err error
		if u.groan { // (2.1.9) the same few groans on rotation: each made once per voice, then reused
			if g := groanCached(u.voice, u.text); g != nil {
				u.audio <- g
				return
			}
		}
		if u.npc != nil {
			pcm, err = synthesizeNPC(spokenPart(u.text), *u.npc, u.voice, u.tone) // (1.30) *roleplay* isn't said
		} else {
			pcm, err = synthesize(spokenPart(u.text), u.voice)
		}
		if err != nil {
			logf("TTS: %v", err)
			publish("system", "", "Text-to-speech error: "+truncate(err.Error(), 200), nil)
			pcm = nil
		}
		if u.groan && pcm != nil {
			groanStore(u.voice, u.text, pcm)
		}
		u.audio <- pcm
	}()
	select {
	case speechQ <- u:
	default:
		speakingMu.Lock()
		speakingNow--
		speakingMu.Unlock()
		close(u.started)
		close(u.done)
	}
}

func say(id, name, text string, n NPC) *utterance { return sayTone(id, name, text, "", n) }

func sayTone(id, name, text, tone string, n NPC) *utterance {
	return sayToneV(id, name, text, tone, n, volumeOf(tone, false))
}

// volumeOf: how loud a line is said, from its tone (and muttering to oneself).
func volumeOf(tone string, self bool) string {
	switch {
	case self:
		return "self"
	case strings.EqualFold(tone, "shouting"):
		return "shout"
	case strings.EqualFold(tone, "whispering"):
		return "whisper"
	}
	return ""
}

func sayToneV(id, name, text, tone string, n NPC, vol string) *utterance {
	nn := n
	u := &utterance{id: id, name: name, text: text, voice: voiceFor(n), npc: &nn, tone: tone, vol: vol}
	if dead, out := speakerState(id); dead || out { // (2.1.9) the dead say nothing; the unconscious only groan
		docWrite("speech", npcName(id)+" can't speak (dead or unconscious): line dropped")
		return droppedUtterance(u)
	}
	if id != "" && !pedProtected(id) {
		u.gameCtx = gameLineFor(spokenPart(text), tone)
	}
	enqueue(u)
	return u
}

func sayAndWait(id, name, text string, n NPC) { sayToneAndWait(id, name, text, "", n) }

func sayToneAndWait(id, name, text, tone string, n NPC) {
	u := sayTone(id, name, text, tone, n)
	select {
	case <-u.done:
	case <-time.After(60 * time.Second):
	}
}

func sayNarrator(text string) {
	v := C().NarratorVoice
	if v == "" {
		pool := defaultVoicePool(true)
		if len(pool) > 0 {
			v = pool[0]
		}
	}
	enqueue(&utterance{name: "", text: text, voice: v, narrator: true})
}

func runSpeech() {
	for u := range speechQ {
		pcm := <-u.audio
		// Don't start a line while the game is paused or in the background (give up after 10 minutes).
		// ... nor over a story conversation (up to 20 s)
		for t0 := time.Now(); storyTalking() && time.Since(t0) < 20*time.Second && manualAI.Load() == 0; {
			time.Sleep(200 * time.Millisecond)
		}
		for t0 := time.Now(); !gameActive() && time.Since(t0) < 10*time.Minute && manualAI.Load() == 0; {
			time.Sleep(200 * time.Millisecond)
		}
		c := C()
		// the speaker walked (or drove) off while the line was made: it isn't played from down the street
		if u.id != "" && !u.narrator {
			if w := currentWorld(); w != nil {
				if p, ok := w.ped(u.id); !ok || w.distToPlayer(p) > nearbyR()+6 {
					speakingMu.Lock()
					speakingNow--
					speakingMu.Unlock()
					close(u.started)
					close(u.done)
					continue
				}
			}
		}
		// (2.1.9) died or was knocked out while the line was being made: not said (an unconscious person's groan is)
		if u.id != "" && !u.narrator {
			if dead, out := speakerState(u.id); dead || (out && !u.groan) {
				speakingMu.Lock()
				speakingNow--
				speakingMu.Unlock()
				close(u.started)
				close(u.done)
				continue
			}
		}
		if u.groan {
			groanPlaying.Store(u.id)
		} else {
			groanPlaying.Store("")
		}
		color := uint32(0)
		if u.narrator {
			color = 0x9FD8FFFF
		}
		dur := pcm.Duration()
		if dur == 0 {
			dur = time.Duration(math.Max(2.5, 0.065*float64(len([]rune(u.text))))*1000) * time.Millisecond
		}
		if u.gameCtx != "" {
			// a recorded game line in the NPC's own voice and lip sync; what it says is written down from the
			// game's audio and shown then
			expectGameLine(u.id)
			sendCmd("SAMPLE", u.id, u.gameCtx)
			close(u.started)
			lastAISpeech = time.Now().Add(-time.Hour) // the harvester must hear this line: it isn't ours
			time.Sleep(3 * time.Second)
			speakingMu.Lock()
			speakingNow--
			speakingMu.Unlock()
			close(u.done)
			continue
		}
		if c.Subtitles {
			showSubtitleV(u.id, u.name, u.text, color, u.vol)
			subtitleUntil(dur + 800*time.Millisecond)
		}
		faceDone := make(chan struct{})
		if u.id != "" {
			sendCmd("SPEAK", u.id, "1")
		}
		close(u.started)
		lastAISpeech = time.Now().Add(dur)
		if pcm != nil {
			if c.GameVoiceFX {
				pcm = gameVoiceFXFor(pcm, u.id, u.vol)
			}
			if u.id != "" {
				var words []WordTime
				if c.Visemes {
					words = pcm.Words
				}
				go faceWhileSpeaking(u.id, u.tone, words, faceDone)
			}
			if u.id != "" && c.BoneLipsync { // (2.0.21) the jaw on the face rig follows this line's loudness
				sendCmd("JAW", u.id, "40", jawEnvelope(pcm, 40))
			}
			vol := c.Volume * volGain(u.vol) * radioBoost(u.id, u.vol)
			if u.narrator && c.NarratorVolume > 0 {
				vol = c.NarratorVolume
			}
			// (2.0.86) from the speaker, through VISE 0.5's spatial audio when the game script can
			if !(u.id != "" && !u.narrator && u.vol != "phone" && viseVoiceOn() && playVISE(pcm, u.id, vol, u.vol)) {
				playPositional(pcm, u.id, vol)
			}
		} else {
			if u.id != "" {
				go faceWhileSpeaking(u.id, u.tone, nil, faceDone)
			}
			time.Sleep(dur)
		}
		lastAISpeech = time.Now()
		close(faceDone)
		if u.id != "" {
			sendCmd("SPEAK", u.id, "0")
			if c.BoneLipsync {
				sendCmd("JAW", u.id, "0", "")
			}
		}
		time.Sleep(250 * time.Millisecond)
		speakingMu.Lock()
		speakingNow--
		speakingMu.Unlock()
		close(u.done)
	}
}

// gainsFor: stereo gains and a muffling amount for a ped, from where it is relative to the camera right now.
// Uses the live speaker positions (25/s) when fresh, else the 4/s snapshot. Close and centred = loud in both
// ears; to the right = louder right; further away = quieter and duller, like the game's own voices, and
// silent past the hearing radius.
func gainsFor(id string, volume float64) (float64, float64) {
	l, r, _ := spatialFor(id, volume)
	return l, r
}

// camHeading: where the camera faces (GTA heading, degrees). In third person the camera looks at the player, so
// the camera->player direction is used (right whatever units/order the rotation native uses in this build: the
// rotation alone left AI voices not panning as the camera turned). Close to the player (first person, aiming
// over the shoulder) the camera's own rotation is used.
func camHeading(cx, cy, rz float64, pl *struct{ X, Y, Z float64 }) float64 {
	if pl != nil {
		fx, fy := pl.X-cx, pl.Y-cy
		if math.Hypot(fx, fy) > 1.0 {
			return math.Atan2(-fx, fy) * 180 / math.Pi
		}
	}
	return rz
}

func spatialFor(id string, volume float64) (gl, gr, muffle float64) {
	if volume <= 0 {
		volume = 1
	}
	if id == "" {
		return volume, volume, 0
	}
	// (2.1.9) the speaker died, or was knocked out mid-line: the rest of the line is cut (a groan plays on)
	if dead, out := speakerState(id); dead || (out && groanPlaying.Load() != id) {
		return 0, 0, 1
	}
	var cx, cy, cz, crz, px, py, pz float64
	found := false
	sposMu.Lock()
	if p, ok := sposPeds[id]; ok && time.Since(p.At) < 400*time.Millisecond && time.Since(sposCam.At) < 400*time.Millisecond {
		cx, cy, cz, crz = sposCam.X, sposCam.Y, sposCam.Z, sposCam.RZ
		px, py, pz = p.X, p.Y, p.Z
		found = true
	}
	sposMu.Unlock()
	if !found {
		s := currentWorld()
		if s == nil {
			return volume, volume, 0
		}
		p, ok := s.ped(id)
		if !ok {
			return volume * 0.4, volume * 0.4, 0.5
		}
		cx, cy, cz = s.Cam.X, s.Cam.Y, s.Cam.Z
		crz = camHeading(cx, cy, s.Cam.RZ, &struct{ X, Y, Z float64 }{s.Player.X, s.Player.Y, s.Player.Z})
		px, py, pz = p.X, p.Y, p.Z+0.6
	}
	dx, dy, dz := px-cx, py-cy, pz-cz
	d := math.Sqrt(dx*dx + dy*dy + dz*dz)
	h := crz * math.Pi / 180
	rx, ry := math.Cos(h), math.Sin(h)  // camera right (heading 0 = north, counter-clockwise)
	fx, fy := -math.Sin(h), math.Cos(h) // camera forward
	pan, behind := 0.0, 0.0
	if l := math.Hypot(dx, dy); l > 0.01 {
		pan = (dx*rx + dy*ry) / l // -1 left .. 1 right
		if f := (dx*fx + dy*fy) / l; f < 0 {
			behind = -f // 0..1: behind the camera sounds a little duller
		}
	}
	// Distance rolloff like a game voice: full up to 3 m, inverse-distance after, then a fade to silence at
	// the hearing radius (default 30 m + 10).
	// Indoors the rolloff starts sooner (rooms are small: a few metres must already be audible), and the
	// panning is stronger, so a voice clearly comes from where the NPC stands in the room.
	floor := 0.3
	if speakerIndoors(id) {
		floor = 0.12
	}
	// Distance: the game's own curve for dialogue, measured from its lines (speechCurve): the AI line was
	// levelled to the game's level at 1 m, so here it only loses what a game line loses at this distance.
	_, slope, _ := speechCurve()
	att := math.Pow(10, slope*math.Log10(math.Max(d, 1))/20)
	maxD := nearbyR() + 6 // past "nearby" (plus a little): faded out
	if d > nearbyR() {
		att *= math.Max(0, 1-(d-nearbyR())/(maxD-nearbyR()))
	}
	angle := (pan + 1) * math.Pi / 4 // constant-power pan
	l, r := math.Cos(angle)*math.Sqrt2, math.Sin(angle)*math.Sqrt2
	l, r = floor+(1-floor)*l, floor+(1-floor)*r // real voices reach both ears
	muffle = math.Min(0.85, math.Max(0, (d-6)/40)+0.25*behind)
	// (1.17) walls, doors, car windows, out of sight: quieter and duller
	if gm, mu := occlusion(id); gm < 1 {
		att *= gm
		muffle = math.Min(0.93, muffle+mu)
	}
	return math.Min(2.2, l*att*volume), math.Min(2.2, r*att*volume), muffle
}

// spatialMixer turns mono into stereo chunk by chunk, ramping gains and muffling across each chunk so a
// moving speaker never clicks. Muffling is a one-pole low-pass: 0 = clear, 0.85 = far away / behind.
type spatialMixer struct {
	pl, pr, pm float64
	lp         float64
	started    bool
}

func (m *spatialMixer) mix(in []int16, out []int16, l, r, muffle float64) {
	if !m.started {
		m.pl, m.pr, m.pm, m.started = l, r, muffle, true
	}
	n := len(in)
	for k := 0; k < n; k++ {
		t := float64(k) / float64(n)
		gl, gr, mu := m.pl+(l-m.pl)*t, m.pr+(r-m.pr)*t, m.pm+(muffle-m.pm)*t
		s := float64(in[k])
		a := 1 - 0.9*mu // filter coefficient: 1 = no filtering
		m.lp += a * (s - m.lp)
		out[2*k] = clip16(m.lp * gl)
		out[2*k+1] = clip16(m.lp * gr)
	}
	m.pl, m.pr, m.pm = l, r, muffle
}

func clip16(v float64) int16 {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(v)
}

// interruptSpeech drops queued lines (a trigger with interrupt: true); the line playing now finishes.
func interruptSpeech() {
	for {
		select {
		case u := <-speechQ:
			<-u.audio
			speakingMu.Lock()
			speakingNow--
			speakingMu.Unlock()
			close(u.started)
			close(u.done)
		default:
			return
		}
	}
}

// speakerIndoors: the speaker (or the player, for the narrator) is inside a building.
func speakerIndoors(id string) bool {
	s := currentWorld()
	if s == nil {
		return false
	}
	if p, ok := s.ped(id); ok && p.Int != nil && *p.Int > 0 {
		return true
	}
	return s.Player.Interior != 0
}

func timeTicker(ms int) *time.Ticker { return time.NewTicker(time.Duration(ms) * time.Millisecond) }

// radioBoost (1.25): someone riding in your car talks a bit louder when the car radio is on.
func radioBoost(id, vol string) float64 {
	c := C()
	if id == "" || vol == "whisper" || vol == "phone" || c.RadioVoiceBoost <= 1 {
		return 1
	}
	s := currentWorld()
	if s == nil || !s.Player.Veh || !radioOn(s.Player.Radio) {
		return 1
	}
	if p, ok := s.ped(id); ok && p.Veh && p.Inpv {
		return c.RadioVoiceBoost
	}
	return 1
}

// radioOn: a station is playing (the game reports a hash; "OFF" is a station name too).
func radioOn(h int64) bool {
	if h == 0 {
		return false
	}
	n := strings.ToUpper(strings.TrimSpace(radioName(h)))
	return n != "OFF" && n != "RADIO OFF" && !strings.Contains(n, "RADIO_OFF")
}
