package main

import (
	"sync"
	"time"
)

// Phase 4 (1.16): a short real game line covers the wait while the AI reply is made. Only when the reply will
// be in a voice that matches the game's (a clone of their game voice), or when AI voices are off; a designed or
// stock voice right after the game's own would sound like two people.

var (
	bridgeMu   sync.Mutex
	bridgeLast = map[string]time.Time{}
)

func bridgeLine(n NPC, p Ped, s *Snapshot) {
	c := C()
	if !c.BridgeLines || p.PC != 0 || p.Prot || p.Veh {
		return
	}
	matches := c.TTSEngine == "off"
	if !matches && (c.TTSEngine == "inworld" || c.TTSEngine == "elevenlabs") && c.VoiceCloning {
		matches = clonedVoiceReady(c.TTSEngine, n) != ""
	}
	if !matches && (c.TTSEngine == "qwen3tts" || (c.TTSEngine == "pockettts" && pocketCloneOn())) { // (2.0.71) their clone sounds like the game voice
		sk, _ := referenceFor(n)
		matches = sk != ""
	}
	if !matches {
		return
	}
	bridgeMu.Lock()
	last := bridgeLast[n.Key]
	bridgeLast[n.Key] = time.Now()
	bridgeMu.Unlock()
	ctx := ""
	switch {
	case p.Rel >= 4 || p.Combat:
		ctx = "GENERIC_CURSE_MED"
	case p.Flee:
		ctx = "GENERIC_FRIGHTENED_MED"
	case s.Player.Armed || s.Player.Shooting:
		ctx = "GENERIC_SHOCKED_MED"
	case time.Since(last) > 3*time.Minute:
		ctx = "GENERIC_HI" // the first word in a while
	}
	if ctx == "" {
		return
	}
	sendCmd("BARK", p.ID, ctx)
	docWrite("turn", n.Name+": bridge line "+ctx)
}
