package main

import (
	"math"
	"testing"
)

func synthVoice(f0 float64, secs float64) *PCM {
	rate := 22050
	n := int(float64(rate) * secs)
	d := make([]int16, n)
	for i := range d {
		t := float64(i) / float64(rate)
		f := f0 * (1 + 0.05*math.Sin(2*math.Pi*0.7*t)) // a little intonation
		v := 0.0
		for h := 1; h <= 6; h++ {
			v += math.Sin(2*math.Pi*f*float64(h)*t) / float64(h)
		}
		d[i] = int16(v * 8000)
	}
	return &PCM{Rate: rate, Data: d}
}

func TestAnalyseVoicePitch(t *testing.T) {
	m := analyseVoice(synthVoice(110, 2))
	if m.Sex != "male" || math.Abs(m.F0-110) > 12 {
		t.Fatalf("110 Hz: %+v", m)
	}
	f := analyseVoice(synthVoice(215, 2))
	if f.Sex != "female" || math.Abs(f.F0-215) > 20 {
		t.Fatalf("215 Hz: %+v", f)
	}
	if w := pcmWAV(synthVoice(110, 0.5)); len(w) < 44 || string(w[:4]) != "RIFF" {
		t.Fatal("wav")
	}
	if vk, md := parseKeyChord("Ctrl+O"); vk != 'O' || md != 1 {
		t.Fatal("chord", vk, md)
	}
	if vk, _ := parseKeyChord("F7"); vk != 0x76 {
		t.Fatal("F7", vk)
	}
}
