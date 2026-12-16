package main

import (
	"strings"
	"testing"
	"time"
)

// (2.0.28) the game's settings page rows and the phone app's screen stay in the format the Luau side reads.
func TestGameSettingsModel(t *testing.T) {
	m := gsModel()
	rows := strings.Split(m, "\x1D")
	if len(rows) != len(gsRows) {
		t.Fatalf("rows %d want %d", len(rows), len(gsRows))
	}
	for _, r := range rows {
		if f := strings.Split(r, "\x1F"); len(f) != 11 {
			t.Fatalf("row has %d fields: %q", len(f), r)
		}
		if strings.ContainsAny(r, "\t\n") {
			t.Fatalf("tab or newline in %q", r)
		}
	}
	for _, r := range gsRows {
		if r.Kind == "choice" && len(r.Options) != len(r.OptLabels) {
			t.Fatalf("%s: options and labels differ", r.Key)
		}
	}
}

func TestPhoneViewFormat(t *testing.T) {
	uiMu.Lock()
	stack = []page{pgAddNum}
	addNum = []rune("555\x1F01")
	v := phoneViewLocked(time.Now())
	uiMu.Unlock()
	items := strings.Split(v, "\x1D")
	if len(items) < 2 || !strings.HasPrefix(items[0], "Add contact\x1F") {
		t.Fatalf("view %q", v)
	}
	if f := strings.Split(items[1], "\x1F"); len(f) != 3 || f[0] != "f" || f[1] != "555 01" {
		t.Fatalf("field %q", items[1])
	}
}
