package main

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

const (
	micRate     = 16000
	speechFrame = micRate / 50 // 20 ms of mono PCM
	preRoll     = 15           // keep 300 ms for quiet initial consonants
	endSilence  = 35           // 700 ms
	maxFrames   = 20 * 50
)

// A local level gate owned by the capture thread.
// The noise estimate moves on quiet frames only, never during an utterance.
type speechDetector struct {
	noise              float64
	buf                []int16
	voiced, quiet      int
	talking, waitQuiet bool
}

func (d *speechDetector) push(frame []int16) []int16 {
	var power float64
	for _, sample := range frame {
		power += float64(sample) * float64(sample)
	}
	level := math.Sqrt(power / speechFrame)
	threshold := max(320.0, 3*d.noise)
	if d.talking {
		threshold *= 0.65
	}
	loud := level >= threshold
	if loud {
		d.quiet = 0
	} else {
		d.quiet++
	}
	if d.waitQuiet {
		if d.quiet >= endSilence {
			d.waitQuiet = false
		}
		return nil
	}
	if !d.talking {
		if !loud {
			d.noise += (level - d.noise) * 0.04
			d.voiced = 0
		}
		if len(d.buf) == preRoll*speechFrame {
			copy(d.buf, d.buf[speechFrame:])
			d.buf = d.buf[:len(d.buf)-speechFrame]
		}
	}
	d.buf = append(d.buf, frame...)
	if loud {
		d.voiced++
		if d.voiced >= 3 {
			d.talking = true
		}
	}
	if !d.talking || (d.quiet < endSilence && len(d.buf) < maxFrames*speechFrame) {
		return nil
	}

	// Bound continuous noise to one clip, then require silence to re-arm.
	audio, voiced := d.buf, d.voiced
	trim := max(0, d.quiet-8) * speechFrame
	*d = speechDetector{noise: d.noise, waitQuiet: d.quiet < endSilence}
	if voiced < 10 { // ignore clicks and short bumps
		return nil
	}
	return audio[:len(audio)-trim]
}

var (
	inputMu       sync.Mutex // one owner across keyboard, API push-to-talk and hands-free
	manualMic     bool
	handsFree     *autoMic
	autoMuteUntil atomic.Int64
)

type autoMic struct {
	ctx      context.Context
	cancel   context.CancelFunc
	detector speechDetector
	busy     atomic.Bool
	talking  atomic.Bool
}

func autoSpeechReady() bool {
	cfgMu.RLock()
	on := cfg.AutoSpeech && cfg.AIOn && cfg.STTProvider != ""
	cfgMu.RUnlock()
	if !on || !gameActive() {
		return false
	}
	// gameActive alone intentionally allows a windowed game in the background.
	s := currentWorld()
	if s == nil || s.FG == nil || !*s.FG {
		return false
	}
	uiMu.Lock()
	open := menuOpen
	uiMu.Unlock()
	return !open
}

// frame runs on the waveIn reader. Never wait for a provider here or queue
// microphone audio behind another request.
func (m *autoMic) frame(samples []int16) {
	if m.ctx.Err() != nil || time.Now().UnixNano() < autoMuteUntil.Load() || !autoSpeechReady() {
		m.detector = speechDetector{}
		m.talking.Store(false)
		return
	}
	if m.busy.Load() {
		return
	}
	data := m.detector.push(samples)
	m.talking.Store(m.detector.talking)
	if data == nil {
		return
	}
	m.busy.Store(true)
	go func() {
		defer m.busy.Store(false)
		ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
		defer cancel()
		text, err := transcribeContext(ctx, &PCM{Rate: micRate, Data: data}, nameHints())
		if m.ctx.Err() != nil || !autoSpeechReady() {
			return
		}
		if err != nil {
			notify("ViceNet speech-to-text: " + truncate(err.Error(), 80))
			return
		}
		if text != "" && ctx.Err() == nil {
			playerSays(voicePicked(), text, "voice")
		}
	}()
}

// Caller holds inputMu. Discard partial speech and cancel pending transcription.
func stopAutoMic() {
	if handsFree != nil {
		handsFree.cancel()
		micStop()
		handsFree = nil
		uiTip("auto-mic", "", 0)
	}
}

func runAutoSpeech() {
	if !runtimeIsWindows {
		return
	}
	var retry time.Time
	var last string
	for now := range time.Tick(100 * time.Millisecond) {
		inputMu.Lock()
		if manualMic || !autoSpeechReady() {
			stopAutoMic()
			inputMu.Unlock()
			continue
		}
		if handsFree == nil && !now.Before(retry) {
			ctx, cancel := context.WithCancel(context.Background())
			m := &autoMic{ctx: ctx, cancel: cancel}
			if err := micStart(m); err != nil {
				cancel()
				retry = now.Add(30 * time.Second)
				notify("ViceNet auto mic: " + err.Error())
			} else {
				handsFree = m
				last = ""
			}
		}
		if m := handsFree; m != nil {
			label := "Auto mic on"
			if m.busy.Load() {
				label = "Transcribing…"
			} else if m.talking.Load() {
				label = "Listening…"
			}
			if label != last {
				uiTip("auto-mic", label, 3)
				last = label
			}
		}
		inputMu.Unlock()
	}
}
