package main

import "testing"

func TestModOfSource(t *testing.T) {
	for src, want := range map[string]string{"api:PandaMartViceNet": "PandaMartViceNet", "plugin:syndicate": "", "builtin": "", "file": "", "MyMod": "MyMod", "": ""} {
		if got := modOfSource(src); got != want {
			t.Errorf("%q: %q, want %q", src, got, want)
		}
	}
}
