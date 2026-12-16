package main

import (
	"strings"
	"testing"
)

func TestModelJobs(t *testing.T) {
	if j := modelJob("s_f_y_aa_dancernine1ninecuban_00"); !strings.Contains(j, "dancer") || !strings.Contains(j, "Nine 1 Nine") {
		t.Fatalf("dancer: %q", j)
	}
	n := NPC{ModelName: "s_f_y_aa_dancernine1ninecuban_00", Occupation: "construction worker", Quick: &QuickBio{Occupation: "construction worker"}}
	if !enforceModelJob(&n) || n.Occupation != modelJob(n.ModelName) || n.Quick.Occupation != n.Occupation {
		t.Fatalf("enforce: %+v", n.Occupation)
	}
	if venueKey("Nine 1 Nine club") != venueKey("NINE1NINE") {
		t.Fatal("venue key")
	}
	// every fixed job lands in a sensible kind of work
	want := map[string]string{"exotic dancer": "entertainment", "construction worker": "construction", "Coast Guard": "emergency", "police officer": "emergency", "bartender": "food", "security guard": "security", "bank teller": "office", "hotel front desk": "hotel"}
	for m := range pedJobsKeys() {
		j := modelJob(m)
		for w, k := range want {
			if strings.HasPrefix(j, w) {
				if got := jobKind(NPC{Occupation: j}); got != k {
					t.Errorf("%s: %q is %q, want %q", m, j, got, k)
				}
			}
		}
	}
}

func pedJobsKeys() map[string]bool {
	modelJob("")
	out := map[string]bool{}
	for k := range pedJobs {
		out[k] = true
	}
	return out
}
