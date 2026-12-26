package main

import "testing"

// (2.2.55) staff stationed outside, inside or both, per place; and a spot on another floor isn't at work
func TestWorkStation255(t *testing.T) {
	if stationOf("Nowhere Bar") != stationBoth {
		t.Fatal("both by default")
	}
	if err := setStation("Nowhere Bar", stationInterior); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = setStation("Nowhere Bar", stationBoth) })
	if stationOf("nowhere bar") != stationInterior {
		t.Fatal("set, any case")
	}
	if setStation("Nowhere Bar", "roof") == nil {
		t.Fatal("a bad value is refused")
	}
	// inside only with no inside spot found: the plugin gets "both" (nobody sent looking for a door)
	if c, _, in := stationArgs("Nowhere Bar"); c != "0" || in != "-" {
		t.Fatalf("no inside yet: %s %s", c, in)
	}
	yes, no := true, false
	in := &scenPoint{Z: 10, Inside: &yes}
	out := &scenPoint{Z: 10, Inside: &no}
	unk := &scenPoint{Z: 10}
	up := &scenPoint{Z: 30, Inside: &yes}
	if !spotFits(in, 10, stationInterior) || spotFits(out, 10, stationInterior) || spotFits(unk, 10, stationInterior) {
		t.Fatal("inside only")
	}
	if !spotFits(out, 10, stationExterior) || spotFits(in, 10, stationExterior) {
		t.Fatal("outside only")
	}
	if !spotFits(unk, 10, stationBoth) || spotFits(up, 10, stationBoth) {
		t.Fatal("both, on the work spot's floors only")
	}
	st := stationStatus("Nowhere Bar")
	if st["station"] != stationInterior {
		t.Fatalf("status: %v", st)
	}
}
