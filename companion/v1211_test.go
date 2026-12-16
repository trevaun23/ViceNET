package main

import "testing"

// The dashboard's "TTS voice" is the voice the line is actually said in: their designed voice, else the closest
// library voice while theirs is pending, never the stock voice when either exists.
func TestEffectiveVoiceShowsDesigned(t *testing.T) {
	cfgMu.Lock()
	old := cfg
	cfg.TTSEngine, cfg.VoiceDesign, cfg.VoiceDesignFirst, cfg.VoiceCloning = "inworld", true, true, false
	cfgMu.Unlock()
	defer func() { cfgMu.Lock(); cfg = old; cfgMu.Unlock() }()
	dvMu.Lock()
	oldL, oldA, oldV := dvLoaded, dvAssign, dvVoices
	dvLoaded = true
	dvAssign = map[string]voiceAssign{"inworld|k1": {VoiceID: "design-voice-1", Score: 1}}
	dvVoices = []DesignedVoice{{Provider: "inworld", VoiceID: "design-voice-1", Male: true, Age: 30}}
	dvMu.Unlock()
	defer func() { dvMu.Lock(); dvLoaded, dvAssign, dvVoices = oldL, oldA, oldV; dvMu.Unlock() }()

	if v, src := effectiveVoice(NPC{Key: "k1", Male: true, Age: 30}); v != "design-voice-1" || src != "designed" {
		t.Fatalf("own designed voice: got %q (%s)", v, src)
	}
	if v, src := effectiveVoice(NPC{Key: "k2", Male: true, Age: 32}); v != "design-voice-1" || src == "stock" {
		t.Fatalf("pending: should borrow the closest voice, got %q (%s)", v, src)
	}
	if v, src := effectiveVoice(NPC{Key: "k3", Male: false, Age: 30}); src != "stock" || v == "design-voice-1" {
		t.Fatalf("no woman gets a man's voice: got %q (%s)", v, src)
	}
}
