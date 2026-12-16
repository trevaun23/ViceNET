//go:build !windows

package main

import (
	"errors"
	"time"
)

// Development stand-ins (the real ones are Windows-only).

func playPositional(pcm *PCM, pedID string, volume float64) { time.Sleep(pcm.Duration()) }
func playTest(pcm *PCM, volume float64)                     { time.Sleep(pcm.Duration()) }
func micStart() error                                       { return errors.New("microphone needs Windows") }
func micStop() *PCM                                         { return nil }
func sapiSpeak(text, spec string) (*PCM, error) {
	return nil, errors.New("Windows voices need Windows")
}
func sapiVoicePool(male bool) []string {
	if male {
		return []string{"Microsoft David Desktop", "Microsoft David Desktop@pitch=low"}
	}
	return []string{"Microsoft Zira Desktop", "Microsoft Zira Desktop@pitch=high"}
}
func sapiInstalled() [][2]string {
	return [][2]string{{"Microsoft David Desktop", "Male"}, {"Microsoft Zira Desktop", "Female"}}
}
