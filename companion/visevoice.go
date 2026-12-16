package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// (2.0.86) NPC voices through VISE 0.5's spatial audio (vise.audio.play_at): the line is written as a WAV under
// scripts\vicenet_voice\ and the game-start script plays it at the speaker's mouth, moving with them, with the
// camera as the ears: panned, quieter and duller with distance and behind you, by the game's own audio engine
// rather than ViceNet.exe's speakers mix. ViceNet still adds the room, the shout or whisper and walls in between.
// Without VISE 0.5 (or with the setting off) ViceNet.exe plays the voices itself, as before.

var visAudio atomic.Bool // the script reports it can play sounds in the world

var (
	vvMu sync.Mutex
	vvN  int
)

func viseVoiceOn() bool { return visAudio.Load() && C().VISESpatialVoices && gameConnected() }

// playVISE: the line from the speaker, through the game's script; waits for it to end (or the game to go).
func playVISE(pcm *PCM, id string, vol float64, kind string) bool {
	dir := filepath.Join(uiScriptsDir(), "vicenet_voice")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	vvMu.Lock()
	vvN++
	n := vvN
	name := fmt.Sprintf("v%d.wav", n%16)
	vvMu.Unlock()
	if g, _ := occlusion(id); g > 0 && g < 1 {
		vol *= g // a wall or door in between (VISE does distance, direction and behind-you)
	}
	if vol > 4 {
		vol = 4
	}
	if err := os.WriteFile(filepath.Join(dir, name), makeWAV(pcm), 0o644); err != nil {
		return false
	}
	near, far := 2.0, 40.0
	switch kind {
	case "shout":
		near, far = 4, 70
	case "whisper":
		near, far = 0.8, 8
	case "self":
		near, far = 1.2, 18
	}
	slot := n % 4
	sendCmd("VPLAY", fmt.Sprint(slot), id, "vicenet_voice/"+name, fmt.Sprintf("%.1f", near), fmt.Sprintf("%.1f", far), fmt.Sprintf("%.2f", vol))
	end := time.Now().Add(pcm.Duration())
	for time.Now().Before(end) {
		if !gameConnected() {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}
