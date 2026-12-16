package main

import "math"

// Game voice FX: TTS comes out studio-clean, full-band and loud, so it sits on top of the game instead of in it.
// GTA's own dialogue is band-limited, compressed, sits at a steady level, and picks up the space it's in. Each
// AI line goes through the same treatment before it's played (positioned by speech.go):
//   band-pass (110 Hz - 7.5 kHz) -> compressor (3:1) -> level to the game's dialogue loudness -> a short room
//   (indoors: small room reverb; outdoors: faint early reflections off walls and cars).

type biquad struct{ b0, b1, b2, a1, a2, x1, x2, y1, y2 float64 }

func newBiquad(kind string, f, q float64, rate int) *biquad {
	w := 2 * math.Pi * f / float64(rate)
	cw, sw := math.Cos(w), math.Sin(w)
	al := sw / (2 * q)
	var b0, b1, b2 float64
	switch kind {
	case "hp":
		b0, b1, b2 = (1+cw)/2, -(1 + cw), (1+cw)/2
	default: // lp
		b0, b1, b2 = (1-cw)/2, 1-cw, (1-cw)/2
	}
	a0 := 1 + al
	return &biquad{b0: b0 / a0, b1: b1 / a0, b2: b2 / a0, a1: -2 * cw / a0, a2: (1 - al) / a0}
}

func (f *biquad) run(x float64) float64 {
	y := f.b0*x + f.b1*f.x1 + f.b2*f.x2 - f.a1*f.y1 - f.a2*f.y2
	f.x2, f.x1, f.y2, f.y1 = f.x1, x, f.y1, y
	return y
}

// gameVoiceFX returns a processed copy. indoors picks the room.
func gameVoiceFX(p *PCM, indoors bool) *PCM {
	room := "outdoor"
	if indoors {
		room = "indoor"
	}
	return gameVoiceFXOpt(p, fxOpt{room: room})
}

// fxOpt (1.17): the room ("outdoor", "indoor", "cabin" = inside a car), how hard the voice is pushed (a shout
// distorts a little), a thinner band for whispers, and a street slapback outdoors.
type fxOpt struct {
	room  string
	drive float64 // 0 = clean; >1 = soft saturation (shouting)
	hp    float64 // high-pass (Hz); 0 = 110
	slap  float64 // outdoor slapback level (0 = none)
	clear float64 // (1.28) 0 = the full room/band colouring (default), 1 = a clear voice (right next to you)
}

func gameVoiceFXOpt(p *PCM, o fxOpt) *PCM {
	if p == nil || len(p.Data) == 0 || p.Rate < 8000 {
		return p
	}
	indoors := o.room == "indoor"
	n := len(p.Data)
	x := make([]float64, n)
	for i, v := range p.Data {
		x[i] = float64(v) / 32768
	}
	amt := 1 - math.Max(0, math.Min(1, o.clear))
	dry := append([]float64(nil), x...)
	// band-pass
	hpf := o.hp
	if hpf <= 0 {
		hpf = 110
	}
	hp, lp := newBiquad("hp", hpf, 0.707, p.Rate), newBiquad("lp", math.Min(7500, float64(p.Rate)*0.45), 0.707, p.Rate)
	for i := range x {
		f := lp.run(hp.run(x[i]))
		x[i] = dry[i]*(1-amt) + f*amt // close up: the full, clear voice
	}
	if o.drive > 1 {
		// a shout: the voice is pushed, it clips a little in the throat
		var pk float64
		for _, v := range x {
			pk = math.Max(pk, math.Abs(v))
		}
		if pk > 1e-6 {
			for i, v := range x {
				x[i] = math.Tanh(v/pk*o.drive) / math.Tanh(o.drive) * pk
			}
		}
	}
	// compressor: 3:1 above -20 dBFS, 5 ms attack, 120 ms release
	thr := math.Pow(10, -20.0/20)
	att, rel := math.Exp(-1/(0.005*float64(p.Rate))), math.Exp(-1/(0.12*float64(p.Rate)))
	env := 0.0
	for i, v := range x {
		a := math.Abs(v)
		if a > env {
			env = att*env + (1-att)*a
		} else {
			env = rel*env + (1-rel)*a
		}
		g := 1.0
		if env > thr {
			g = math.Pow(env/thr, 1.0/3-1)
		}
		x[i] = v * g
	}
	// level: speech RMS to the game's own dialogue level, as measured from vanilla lines (about -26 dBFS before any are)
	var sum float64
	cnt := 0
	for _, v := range x {
		if math.Abs(v) > 0.003 {
			sum += v * v
			cnt++
		}
	}
	if cnt > 0 {
		rms := math.Sqrt(sum / float64(cnt))
		if rms > 1e-5 {
			g := math.Pow(10, dialogueTargetDB()/20) / rms
			for i := range x {
				x[i] *= g
			}
		}
	}
	// room
	tail := int(0.35 * float64(p.Rate))
	wet := 0.05
	combs := []float64{0.0113, 0.0137, 0.0171, 0.0197} // early reflections (s)
	fb := 0.25
	if indoors {
		tail = int(0.7 * float64(p.Rate))
		wet = 0.16
		combs = []float64{0.0297, 0.0371, 0.0411, 0.0437}
		fb = 0.62
	}
	if o.room == "cabin" {
		// a car: tiny, boxy, upholstered
		tail = int(0.12 * float64(p.Rate))
		wet = 0.12
		combs = []float64{0.0031, 0.0043, 0.0057, 0.0067}
		fb = 0.35
	}
	wet *= amt
	o.slap *= amt
	out := make([]float64, n+tail)
	copy(out, x)
	rev := make([]float64, n+tail)
	for _, d := range combs {
		D := int(d * float64(p.Rate))
		buf := make([]float64, D)
		lpState := 0.0
		for i := 0; i < n+tail; i++ {
			in := 0.0
			if i < n {
				in = x[i]
			}
			y := buf[i%D]
			lpState = 0.6*lpState + 0.4*y // damping: walls eat the highs
			buf[i%D] = in + lpState*fb
			rev[i] += y / float64(len(combs))
		}
	}
	// one all-pass to smear it
	{
		D := int(0.005 * float64(p.Rate))
		buf := make([]float64, D)
		g := 0.5
		for i := range rev {
			bo := buf[i%D]
			v := rev[i] + g*bo
			buf[i%D] = v
			rev[i] = bo - g*v
		}
	}
	if o.slap > 0 && o.room == "outdoor" {
		// a street: the voice comes back off the buildings across the road
		D := int(0.095 * float64(p.Rate))
		lpS := 0.0
		for i := D; i < n+tail; i++ {
			src := 0.0
			if i-D < n {
				src = x[i-D]
			}
			lpS = 0.5*lpS + 0.5*src
			rev[i] += lpS * o.slap / math.Max(wet*3, 0.01)
		}
	}
	res := &PCM{Rate: p.Rate, Data: make([]int16, n+tail), Words: p.Words} // same timing: the mouth still follows
	peak := 0.0
	for i := range out {
		out[i] = out[i]*(1-wet*0.5) + rev[i]*wet*3
		peak = math.Max(peak, math.Abs(out[i]))
	}
	lim := 1.0
	if peak > 0.97 {
		lim = 0.97 / peak
	}
	for i, v := range out {
		res.Data[i] = clip16(v * lim * 32767)
	}
	// trim the silent end of the tail
	end := len(res.Data)
	for end > n && math.Abs(float64(res.Data[end-1])) < 30 {
		end--
	}
	res.Data = res.Data[:end]
	return res
}
