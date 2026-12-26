package main

import "testing"

func TestFormButtons(t *testing.T) {
	if b := (&formDef{}).buttons(); len(b) != 3 || b[0] != "Accept" {
		t.Fatal(b)
	}
	if b := (&formDef{Buttons: []string{"Confirm changes", "Cancel"}}).buttons(); b[0] != "Confirm changes" || b[1] != "Cancel" {
		t.Fatal(b)
	}
}
