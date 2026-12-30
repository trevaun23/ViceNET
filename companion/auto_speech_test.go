package main

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func micFrame(amplitude float64) []int16 {
	frame := make([]int16, speechFrame)
	for i := range frame {
		frame[i] = int16(amplitude * math.Sin(2*math.Pi*200*float64(i)/micRate))
	}
	return frame
}

func TestAutoSpeechBoundaries(t *testing.T) {
	var d speechDetector
	quiet, loud := micFrame(100), micFrame(3000)
	var clips [][]int16
	feed := func(frame []int16, n int) {
		for range n {
			if clip := d.push(frame); clip != nil {
				clips = append(clips, clip)
			}
		}
	}
	feed(quiet, 250)
	if len(d.buf) > speechFrame*preRoll {
		t.Fatal("unbounded idle audio")
	}
	feed(loud, 1)
	feed(quiet, 50)
	feed(loud, 6)
	feed(quiet, 50)
	if len(clips) != 0 {
		t.Fatal("click or bump sent")
	}
	feed(loud, 15)
	feed(quiet, 15)
	feed(loud, 15)
	feed(quiet, endSilence-1)
	if !d.talking || len(clips) != 0 {
		t.Fatal("split a line early")
	}
	feed(quiet, 1)
	if len(clips) != 1 || d.talking || clips[0][1] != quiet[1] || len(clips[0]) <= 45*speechFrame {
		t.Fatal("missing pre-roll or wrong end of line")
	}
	feed(loud, maxFrames*2)
	if len(clips) != 2 || len(clips[1]) != maxFrames*speechFrame {
		t.Fatal("continuous input not bounded")
	}
	feed(quiet, endSilence)
	feed(loud, 20)
	feed(quiet, endSilence+10)
	if len(clips) != 3 {
		t.Fatal("did not re-arm after silence")
	}
}

// Exercise the capture-to-STT boundary without a microphone, a game or an AI key.
func TestAutoSpeechCapture(t *testing.T) {
	old := C()
	worldMu.Lock()
	prev, wasConnected, stamp, move := world, connected, lastSnapAt, lastGTMove
	worldMu.Unlock()
	uiMu.Lock()
	wasOpen := menuOpen
	menuOpen = false
	uiMu.Unlock()
	mute := autoMuteUntil.Swap(0)
	t.Cleanup(func() {
		autoMuteUntil.Store(mute)
		cfgMu.Lock()
		*cfg = old
		cfgMu.Unlock()
		worldMu.Lock()
		world, connected, lastSnapAt, lastGTMove = prev, wasConnected, stamp, move
		worldMu.Unlock()
		uiMu.Lock()
		menuOpen = wasOpen
		uiMu.Unlock()
	})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		header := make([]byte, 4)
		if _, err := io.ReadFull(file, header); err != nil || string(header) != "RIFF" || r.URL.Path != "/audio/transcriptions" {
			t.Error("expected a WAV at the STT endpoint")
		}
		io.WriteString(w, `{"text":""}`)
	}))
	defer server.Close()
	setWorldState := func(focus bool, age time.Duration) {
		worldMu.Lock()
		world, connected, lastSnapAt, lastGTMove = &Snapshot{FG: &focus}, true, time.Now(), time.Now().Add(-age)
		worldMu.Unlock()
	}
	setWorldState(true, 0)
	cfgMu.Lock()
	cfg.AutoSpeech, cfg.AIOn = false, true
	cfg.STTProvider = "auto-test"
	cfg.Providers = []Provider{{ID: "auto-test", STT: true, BaseURL: server.URL}}
	cfgMu.Unlock()
	if autoSpeechReady() {
		t.Fatal("capturing without opt-in")
	}
	cfgMu.Lock()
	cfg.AutoSpeech = true
	cfgMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := autoMic{ctx: ctx}
	talk := func() {
		loud := micFrame(4000)
		for range 25 {
			m.frame(loud)
		}
	}
	quiet := func() {
		zero := micFrame(0)
		for range endSilence {
			m.frame(zero)
		}
	}
	talk()
	if !m.talking.Load() {
		t.Fatal("foreground input ignored")
	}
	setWorldState(false, 0)
	quiet()
	if m.talking.Load() || m.busy.Load() {
		t.Fatal("sent partial line after focus loss")
	}
	setWorldState(true, 3*time.Second)
	if autoSpeechReady() {
		t.Fatal("listening during pause")
	}
	setWorldState(true, 0)
	uiMu.Lock()
	menuOpen = true
	uiMu.Unlock()
	if autoSpeechReady() {
		t.Fatal("listening inside the ViceNet menu")
	}
	uiMu.Lock()
	menuOpen = false
	uiMu.Unlock()
	autoMuteUntil.Store(time.Now().Add(time.Second).UnixNano())
	talk()
	if m.talking.Load() {
		t.Fatal("recorded ViceNet playback")
	}
	autoMuteUntil.Store(0)
	talk()
	quiet()
	for deadline := time.Now().Add(3 * time.Second); m.busy.Load() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if m.busy.Load() || requests.Load() != 1 {
		t.Fatalf("expected one request, got %d", requests.Load())
	}
	cancel()
	talk()
	quiet()
	if m.busy.Load() || m.talking.Load() || requests.Load() != 1 {
		t.Fatal("cancelled capture submitted a line")
	}
	cfgMu.Lock()
	cfg.AIOn = false
	cfgMu.Unlock()
	if autoSpeechReady() {
		t.Fatal("AI off must disable automatic capture")
	}
}
