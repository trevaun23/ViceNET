package main

import "math"

// 1.17 voice effects: the room a line is said in, how loud it's said, and what's between the speaker and the
// player's ears.
//   room:      outdoor (faint early reflections + a slapback off the buildings), indoor (a room), cabin (both in a
//              car: tiny and boxy)
//   volume:    a shout is louder, pushed (a little throat distortion) and carries further; a whisper is quiet and
//              thin; muttering to yourself is a bit quieter
//   occlusion: a wall or door (another interior), a closed car (theirs or the player's), no line of sight: the
//              voice is quieter and duller, like the game's own voices are

func gameVoiceFXFor(p *PCM, id, vol string) *PCM {
	o := fxOpt{room: "outdoor", slap: 0.045}
	s := currentWorld()
	if speakerIndoors(id) {
		o.room, o.slap = "indoor", 0
	}
	if s != nil {
		if q, ok := s.ped(id); ok && q.Veh && (q.Inpv || (s.Player.Veh && math.Hypot(q.X-s.Player.X, q.Y-s.Player.Y) < 3)) {
			o.room, o.slap = "cabin", 0
		}
	}
	o.clear = 1 - fxAmount(s, id) // (1.28) the closer they are, the clearer the voice
	switch vol {
	case "shout":
		o.drive = 1.8
		if o.room == "outdoor" {
			o.slap = 0.09
		}
	case "whisper":
		o.hp = 320
		o.slap = 0
	}
	return gameVoiceFXOpt(p, o)
}

func volGain(vol string) float64 {
	switch vol {
	case "shout":
		return 1.35
	case "whisper":
		return 0.45
	case "self":
		return 0.75
	case "phone":
		return 0.9
	}
	return 1
}

// occlusion: a gain multiplier (<1) and extra muffling for what stands between the speaker and the player.
func occlusion(id string) (gain, muffle float64) {
	gain = 1
	if id == "" || !C().VoiceOcclusion {
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	p, ok := s.ped(id)
	if !ok {
		return
	}
	add := func(g, m float64) {
		gain *= g
		muffle += m
	}
	sameCar := p.Veh && (p.Inpv || (s.Player.Veh && math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) < 3))
	if !sameCar {
		if p.Veh && !(p.Open != nil && *p.Open) {
			add(0.55, 0.5) // they're shut in a car
		}
		if s.Player.Veh {
			add(0.7, 0.35) // the player is in a car
		}
	}
	if p.Int != nil && *p.Int >= 0 && *p.Int != s.Player.Interior && !sameCar {
		add(0.4, 0.6) // a wall or a door between them
	} else if p.Los != nil && !*p.Los && !sameCar && s.distToPlayer(p) > 2 {
		add(0.75, 0.3) // round a corner, behind something
	}
	muffle = math.Min(0.8, muffle)
	return
}

// fxAmount: how much room and street colouring a line gets from how far the speaker is: right next to the player
// (1.5 m or less) a clear voice, fading in to the full effect at 10 m.
func fxAmount(s *Snapshot, id string) float64 {
	if s == nil || id == "" {
		return 1
	}
	p, ok := s.ped(id)
	if !ok {
		return 1
	}
	d := s.distToPlayer(p)
	switch {
	case d <= 1.5:
		return 0
	case d >= 10:
		return 1
	}
	return (d - 1.5) / 8.5
}
