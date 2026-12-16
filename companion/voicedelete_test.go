package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBulkVoiceDeleteRefs(t *testing.T) {
	old := baseDir
	baseDir = t.TempDir()
	defer func() { baseDir = old }()
	g := filepath.Join(voicesDir(), "game", "1A2B3C4D")
	_ = os.MkdirAll(g, 0o755)
	_ = os.WriteFile(filepath.Join(g, "a.wav"), []byte("x"), 0o644)
	_ = os.MkdirAll(filepath.Join(voicesDir(), "npc"), 0o755)
	np := filepath.Join(voicesDir(), "npc", "pc_072B3FF4.wav")
	_ = os.WriteFile(np, []byte("x"), 0o644)
	cloneMu.Lock()
	oldC := clones
	clones = map[string]string{"inworld|npc:pc:072B3FF4": "v1", "inworld|game:1A2B3C4D": "v2"}
	cloneMu.Unlock()
	defer func() { cloneMu.Lock(); clones = oldC; cloneMu.Unlock() }()

	n, errs := bulkVoiceDelete(bulkVoiceIn{Area: "refs", Keys: []string{"game:1A2B3C4D", "npc:pc_072B3FF4"}, Recordings: true, Clones: []string{"inworld"}})
	if len(errs) > 0 || n["recordings"] != 2 || n["clones"] != 2 {
		t.Fatalf("got %v %v", n, errs)
	}
	if fileExists(g) || fileExists(np) {
		t.Fatal("recordings still there")
	}
	if len(clones) != 0 {
		t.Fatalf("clones left: %v", clones)
	}
	if _, errs := bulkVoiceDelete(bulkVoiceIn{Area: "refs", Keys: []string{"game:../../x"}, Recordings: true}); len(errs) == 0 {
		t.Fatal("a bad key was accepted")
	}
}

func TestBulkVoiceDeletePiper(t *testing.T) {
	old := baseDir
	baseDir = t.TempDir()
	defer func() { baseDir = old }()
	d := filepath.Join(piperDir(), "voices")
	_ = os.MkdirAll(d, 0o755)
	_ = os.WriteFile(filepath.Join(d, "en_US-x.onnx"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(d, "en_US-x.onnx.json"), []byte("{}"), 0o644)
	n, errs := bulkVoiceDelete(bulkVoiceIn{Area: "piper", Names: []string{"en_US-x", "../evil"}})
	if n["piper"] != 1 || len(errs) != 1 || fileExists(filepath.Join(d, "en_US-x.onnx")) {
		t.Fatalf("got %v %v", n, errs)
	}
}
