package main

import (
	"strings"
	"testing"
	"time"
)

func TestCompanionsNextTo(t *testing.T) {
	man := Ped{ID: strings.Repeat("a", 32), X: 10, Y: 10, Human: true, Male: true, Mv: "still", HP: 200}
	wife := Ped{ID: strings.Repeat("b", 32), X: 11, Y: 10, Human: true, Male: false, Mv: "still", HP: 200}
	far := Ped{ID: strings.Repeat("c", 32), X: 30, Y: 10, Human: true, Male: true, HP: 200, Mv: "walk", Foot: "sidewalk", Wpn: 0}
	s := &Snapshot{Peds: []Ped{man, wife, far}}
	s.Player.X, s.Player.Y = 12, 12
	// right next to him even before they count as together
	if txt := companionsText(s, man.ID); !strings.Contains(txt, "Right next to you") || !strings.Contains(txt, "woman") {
		t.Fatalf("next to: %q", txt)
	}
	// side by side for 8 seconds -> together
	for i := 0; i < 8; i++ {
		togMu.Lock()
		togLastAt = time.Time{}
		togMu.Unlock()
		trackTogether(s)
	}
	if !isTogether(man.ID, wife.ID) {
		t.Fatal("not together after 8 s side by side")
	}
	nb := nearbyText(s, man.ID, 6)
	t.Log(nb)
	if !strings.Contains(nb, "With you:") || strings.Contains(nb, "nobody") {
		t.Fatalf("nearby: %q", nb)
	}
	if !strings.Contains(nb, "m from you") {
		t.Fatalf("distances should be from the speaker: %q", nb)
	}
	// the game's buddy group alone is enough
	s2 := &Snapshot{Peds: []Ped{far, {ID: strings.Repeat("d", 32), X: 31, Y: 10, Human: true, HP: 200}}, Buddies: [][2]string{{far.ID, strings.Repeat("d", 32)}}}
	trackTogether(s2)
	if !isTogether(far.ID, strings.Repeat("d", 32)) {
		t.Fatal("buddy group not together")
	}
}

func TestSensesText(t *testing.T) {
	p := Ped{Human: true, HP: 200, Mv: "run", Foot: "sidewalk", Armed: true}
	if st := pedState(p); !strings.Contains(st, "running") || !strings.Contains(st, "on the sidewalk") || !strings.Contains(st, "weapon") {
		t.Fatalf("state %q", st)
	}
	eng := false
	hp := 0.3
	v := VehInfo{Siren: true, Park: false, Eng: &eng, Pax: 2, HP: &hp}
	if vs := vehStateText(v); !strings.Contains(vs, "siren") || !strings.Contains(vs, "2 people") || !strings.Contains(vs, "badly damaged") {
		t.Fatalf("vehicle %q", vs)
	}
}
