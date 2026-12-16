package main

import (
	"strings"
	"testing"
)

func TestPocketLibraryFor(t *testing.T) {
	old := baseDir
	baseDir = "../package"
	defer func() { baseDir = old }()
	lib := pocketLibrary()
	if len(lib) < 10 {
		t.Fatalf("bundled voices: %d", len(lib))
	}
	for _, v := range lib {
		if strings.Contains(v.ID, "32aaf56b") { // the Polish one
			t.Fatal("a non-local accent is in")
		}
	}
	m := pocketLibraryFor(NPC{Key: "vn:x1", Male: true, Age: 30})
	f := pocketLibraryFor(NPC{Key: "vn:x1", Male: false, Age: 30})
	if m == "" || f == "" || m == f {
		t.Fatalf("m %q f %q", m, f)
	}
	for _, v := range lib {
		if v.ID == m && !v.Male || v.ID == f && v.Male {
			t.Fatal("wrong sex")
		}
	}
	if pocketVoiceRank("pref:m:lib:"+m) != 1 || pocketVoiceRank("pref:m:game:ABC") != 2 || pocketVoiceRank("pvoice:alba") != 0 {
		t.Fatal("rank")
	}
}
