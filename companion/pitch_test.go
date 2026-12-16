package main

import (
	"math"
	"testing"
)

func tone(f float64) *PCM {
	p := &PCM{Rate: 24000, Data: make([]int16, 24000)}
	for i := range p.Data {
		t := float64(i) / 24000
		p.Data[i] = int16(8000*math.Sin(2*math.Pi*f*t) + 3000*math.Sin(2*math.Pi*2*f*t))
	}
	return p
}

func TestPitch(t *testing.T) {
	m, w := medianF0(tone(115)), medianF0(tone(220))
	t.Logf("male %.0f, female %.0f", m, w)
	if math.Abs(m-115) > 8 || math.Abs(w-220) > 12 {
		t.Fatal("pitch off")
	}
	if !pitchFits(m, true) || pitchFits(w, true) || !pitchFits(w, false) || pitchFits(m, false) {
		t.Fatal("fits wrong")
	}
	if a := asciiOnly("He’s — café\nok"); a != "He's - cafe\nok" {
		t.Fatalf("%q", a)
	}
}
