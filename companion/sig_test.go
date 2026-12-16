package main

import "testing"

func TestTameSignatures(t *testing.T) {
	in := "Drops final g's ('walkin', 'nothin'), uses 'sweetheart' as a default address. Signature phrases: 'check my levels', 'feel a bit thick', 'that's real sweet', 'headin' home', 'numbers to watch'. Calm."
	out := tameSignatures(in)
	t.Log(out)
	if contains(out, "levels") || contains(out, "numbers to watch") || contains(out, "thick") {
		t.Fatal(out)
	}
	if !contains(out, "real sweet") {
		t.Fatal(out)
	}
}

func contains(a, b string) bool {
	return len(a) >= len(b) && (func() bool {
		for i := 0; i+len(b) <= len(a); i++ {
			if a[i:i+len(b)] == b {
				return true
			}
		}
		return false
	})()
}
