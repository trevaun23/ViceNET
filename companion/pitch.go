package main

import (
	"math"
	"os"
	"sort"
	"sync"
)

// Voice pitch (1.16.2). Game voice samples are cut from the game's whole audio output, so a woman talking next
// to the man being sampled can end up in his sample, and a clone of that sounds female. Every sample's speaking
// pitch is measured; a man's sample whose median pitch is clearly a woman's (or the other way round) is thrown
// away, and a clone made from such samples is forgotten so it's made again from good ones.

// medianF0: the median fundamental frequency (Hz) of the voiced parts of a clip, 0 = no voiced speech found.
func medianF0(p *PCM) float64 {
	if p == nil || p.Rate <= 0 || len(p.Data) < p.Rate/5 {
		return 0
	}
	rate := float64(p.Rate)
	frame := int(rate * 0.04)
	hop := frame / 2
	minLag, maxLag := int(rate/400), int(rate/65)
	var f0s []float64
	x := make([]float64, frame)
	for start := 0; start+frame+maxLag < len(p.Data); start += hop {
		e := 0.0
		for i := 0; i < frame; i++ {
			x[i] = float64(p.Data[start+i])
			e += x[i] * x[i]
		}
		if e/float64(frame) < 300*300 { // too quiet: not speech
			continue
		}
		best, bestLag := 0.0, 0
		for lag := minLag; lag <= maxLag; lag++ {
			num, d1, d2 := 0.0, 0.0, 0.0
			for i := 0; i < frame; i++ {
				y := float64(p.Data[start+i+lag])
				num += x[i] * y
				d1 += x[i] * x[i]
				d2 += y * y
			}
			if d1 > 0 && d2 > 0 {
				if c := num / math.Sqrt(d1*d2); c > best {
					best, bestLag = c, lag
				}
			}
		}
		if best > 0.6 && bestLag > 0 {
			f0s = append(f0s, rate/float64(bestLag))
		}
	}
	if len(f0s) < 5 {
		return 0
	}
	sort.Float64s(f0s)
	return f0s[len(f0s)/2]
}

// pitchFits: false only when the pitch clearly belongs to the other sex (an unclear one passes).
func pitchFits(f0 float64, male bool) bool {
	if f0 <= 0 {
		return true
	}
	if male {
		return f0 < 175
	}
	return f0 > 145
}

var (
	pitchMu    sync.Mutex
	pitchCache = map[string]float64{} // file -> median F0
)

func fileF0(path string) float64 {
	pitchMu.Lock()
	if v, ok := pitchCache[path]; ok {
		pitchMu.Unlock()
		return v
	}
	pitchMu.Unlock()
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	p, err := parseWAV(b)
	if err != nil {
		return 0
	}
	f := medianF0(p)
	pitchMu.Lock()
	pitchCache[path] = f
	pitchMu.Unlock()
	return f
}

// filterSamplesBySex: drops (deletes) sample files whose pitch is the other sex's; returns what's left.
func filterSamplesBySex(files []string, male bool, who string) []string {
	var keep []string
	for _, f := range files {
		if pitchFits(fileF0(f), male) {
			keep = append(keep, f)
			continue
		}
		_ = os.Remove(f)
		logf("voice sample %s for %s dropped: pitch %.0f Hz doesn't fit a %s", f, who, fileF0(f), map[bool]string{true: "man", false: "woman"}[male])
	}
	return keep
}
