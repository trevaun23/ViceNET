package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Voice sampling: cloning needs a few seconds of the NPC's real game voice. GTA VI's voice files are packed in
// encrypted archives that no tool can read yet, so ViceNet records the voice live instead: it asks the NPC to
// say a few of its own vanilla lines (a greeting, small talk) through ViceNet.asi ("SAMPLE"), unmuted for just
// that NPC, and records them from the PC's audio output (WASAPI loopback). Once it has cloneMinSeconds of a
// game voice, Inworld / ElevenLabs clone it, and every NPC with that game voice speaks with it.
//
// It happens when you look at someone close by or talk to them for the first time, so it sounds like the NPC
// greeting you in its own voice before the AI voice takes over.

const cloneMinSeconds = 5.0

// cloneMinFor: Inworld's instant clone works from 3 s of speech (more = closer); ElevenLabs wants more.
func cloneMinFor(provider string) float64 {
	if provider == "inworld" {
		return 3.0
	}
	return cloneMinSeconds
}

// runAutoClone (1.13): with Inworld or ElevenLabs as the voice engine and cloning on, every game voice that has
// enough recorded speech is cloned in the background as soon as it has it, not only when that NPC next speaks
// and not with a button. A failed clone is retried after 10 minutes (the error shows on the Voices page, with
// a Clone now button for that one).
func runAutoClone() {
	t := time.NewTicker(10 * time.Second)
	for range t.C {
		c := C()
		prov := c.TTSEngine
		if !c.VoiceCloning || (prov != "inworld" && prov != "elevenlabs") || ttsKey(prov) == "" {
			continue
		}
		entries, _ := os.ReadDir(filepath.Join(voicesDir(), "game"))
		done := 0
		for _, e := range entries {
			if !e.IsDir() || done >= 3 {
				continue
			}
			sk := "game:" + e.Name()
			cloneMu.Lock()
			have := clones[prov+"|"+sk] != ""
			_, busy := cloning[prov+"|"+sk]
			failed := cloneErr[prov+"|"+sk] != "" && time.Since(cloneErrAt[prov+"|"+sk]) < 10*time.Minute
			cloneMu.Unlock()
			if have || busy || failed {
				continue
			}
			files := sampleFiles(e.Name())
			if len(files) == 0 || filesSeconds(files) < cloneMinFor(prov) {
				continue
			}
			done++
			_, _ = cloneFor(prov, sk, files, "voice "+e.Name())
		}
	}
}

// The speech contexts asked for, in turn (GTA's ambient speech names; a ped without one just stays quiet).
var sampleContexts = []string{"GENERIC_HI", "GENERIC_HOWS_IT_GOING", "CHAT_STATE", "GENERIC_THANKS", "CHAT_RESP", "GENERIC_WHATEVER", "GENERIC_BYE", "GENERIC_HI"}

var (
	sampMu      sync.Mutex
	sampReq     = map[string]time.Time{} // ped id -> when ViceNet asked it to speak
	sampVoice   = map[string]time.Time{} // game voice -> last request
	sampTries   = map[string]int{}       // game voice -> lines asked for
	sampWaiters = map[string][]chan bool{}
	sampLast    time.Time
)

func samplingWanted() bool {
	c := C()
	// (2.1.19) and only while the harvester records: with it off, people were asked for lines nobody kept
	return runtimeIsWindows && c.VoiceSampling && harvestWanted() && ((c.VoiceCloning && (c.TTSEngine == "inworld" || c.TTSEngine == "elevenlabs")) || c.TTSEngine == "qwen3tts" || (c.TTSEngine == "pockettts" && pocketCloneOn()))
}

func sampleRequested(id string) bool {
	sampMu.Lock()
	defer sampMu.Unlock()
	t, ok := sampReq[id]
	return ok && time.Since(t) < 8*time.Second
}

func filesSeconds(files []string) float64 {
	total := 0.0
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.Size() > 44 {
			total += float64(st.Size()-44) / 48000 // 24 kHz 16-bit mono
		}
	}
	return total
}

// needsSample: this NPC's game voice has too little recorded audio to clone yet.
func needsSample(n NPC) bool {
	if !samplingWanted() || hasVoiceOverride(n) {
		return false
	}
	h := voiceHex(n)
	if h == "" {
		return false
	}
	sampMu.Lock()
	tries := sampTries[h]
	sampMu.Unlock()
	return tries < 16 && filesSeconds(sampleFiles(h)) < cloneMinSeconds
}

// requestSample asks the NPC to say one vanilla line (rate-limited per voice and overall).
func requestSample(n NPC, id string) bool {
	if pedProtected(id) || !needsSample(n) || !gameActive() || time.Now().Before(lastAISpeech.Add(500*time.Millisecond)) {
		return false
	}
	h := voiceHex(n)
	sampMu.Lock()
	defer sampMu.Unlock()
	if time.Since(sampLast) < 2500*time.Millisecond || time.Since(sampVoice[h]) < 3*time.Second {
		return false
	}
	if t, ok := sampReq[id]; ok && time.Since(t) < 6*time.Second {
		return false // one line at a time
	}
	ctx := sampleContexts[sampTries[h]%len(sampleContexts)]
	sampTries[h]++
	sampLast, sampVoice[h], sampReq[id] = time.Now(), time.Now(), time.Now()
	sendCmd("SAMPLE", id, ctx)
	logf("voice sampling: %s (voice %s) says %s", n.Name, h, ctx)
	return true
}

// sampleDone: the harvester saved (or dropped) the line.
func sampleDone(id string, saved bool) {
	sampMu.Lock()
	ws := sampWaiters[id]
	delete(sampWaiters, id)
	delete(sampReq, id)
	sampMu.Unlock()
	for _, w := range ws {
		select {
		case w <- saved:
		default:
		}
	}
}

// sampleBeforeSpeaking: the first time ViceNet voices an NPC whose voice isn't sampled yet, it lets the NPC
// say up to three of its own lines first (each recorded), then clones. Gives up after maxWait.
func sampleBeforeSpeaking(n NPC, id string, maxWait time.Duration) {
	deadline := time.Now().Add(maxWait)
	for needsSample(n) && time.Now().Before(deadline) {
		ch := make(chan bool, 1)
		if !requestSample(n, id) {
			if sampleRequested(id) {
				sampMu.Lock()
				sampWaiters[id] = append(sampWaiters[id], ch)
				sampMu.Unlock()
			} else {
				time.Sleep(300 * time.Millisecond)
				continue
			}
		} else {
			sampMu.Lock()
			sampWaiters[id] = append(sampWaiters[id], ch)
			sampMu.Unlock()
		}
		select {
		case <-ch:
		case <-time.After(time.Until(deadline)):
			return
		}
	}
}

// Game voices nearby with no recording yet: ViceNet.asi leaves those NPCs unmuted (even with vanilla speech
// muted), so the lines they say anyway (greetings, reactions, chatter) are recorded and the voice gets cloned.
// Once a voice has enough, it's muted like the rest.
var lastNeed string

func sendNeededVoices() {
	list := "-"
	if s := currentWorld(); s != nil && samplingWanted() {
		var parts []string
		for _, p := range s.Peds {
			if !p.Human || p.Dead || p.Prot || s.distToPlayer(p) > nearbyR()*2 {
				continue
			}
			if n := npcSnapshot(p.ID); n.Key != "" && needsSample(n) {
				parts = append(parts, p.ID)
			}
			if len(parts) >= 32 {
				break
			}
		}
		if len(parts) > 0 {
			list = strings.Join(parts, ",")
		}
	}
	if list != lastNeed {
		lastNeed = list
		sendCmd("NEEDPEDS", list) // 1.14: by person (the game's voice value isn't stable)
	}
}

// voiceNeedsSample: harvest this ped's vanilla line (its game voice has no recording yet).
func voiceNeedsSample(id string) bool {
	if !samplingWanted() {
		return false
	}
	n := npcSnapshot(id)
	return n.Key != "" && !pedProtected(id) && needsSample(n)
}

// runVoiceSampler: while you look at someone within 8 m whose voice isn't sampled, they greet you in their own
// voice now and then, so the clone is usually ready before you talk.
func runVoiceSampler() {
	tick := 0
	for {
		time.Sleep(time.Second)
		if tick++; tick%3 == 0 {
			sendNeededVoices()
			sendMuteIDs()
			flushVanillaPending()
		}
		if !samplingWanted() || !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		id := lookingAt(s)
		if id == "" {
			continue
		}
		p, ok := s.ped(id)
		if !ok || p.Dead || p.Combat || s.distToPlayer(p) > 8 {
			continue
		}
		n := npcSnapshot(id)
		requestSample(n, id)
	}
}

// normalizePCM brings a clip's peak to the given fraction of full scale (loopback levels vary with the
// game's and Windows' volume).
func normalizePCM(p *PCM, peak float64) *PCM {
	m := 0.0
	for _, v := range p.Data {
		m = math.Max(m, math.Abs(float64(v)))
	}
	if m < 1 {
		return p
	}
	g := peak * 32767 / m
	out := &PCM{Rate: p.Rate, Data: make([]int16, len(p.Data))}
	for i, v := range p.Data {
		out.Data[i] = clip16(float64(v) * g)
	}
	return out
}

// npcPedID: the NPC's entity in the world right now ("" when it isn't around).
func npcPedID(n NPC) string {
	s := currentWorld()
	if s == nil || n.ID == "" {
		return ""
	}
	if _, ok := s.ped(n.ID); ok {
		return n.ID
	}
	return ""
}
