package main

import "testing"

func TestJobFit(t *testing.T) {
	n := NPC{Occupation: "construction laborer", ModelName: "s_m_x_aa_constructionworker_00"}
	if k := jobKind(n); k != "construction" {
		t.Fatalf("kind %q", k)
	}
	if jobFits("construction", Place{Name: "Global Travel Agency", Category: "Businesses & Other"}) {
		t.Error("a construction worker fits a travel agency")
	}
	if !jobFits("construction", Place{Name: "Madewell Lumber", Category: "Industrial & Utilities"}) {
		t.Error("lumber yard should fit")
	}
	if jobKind(NPC{Occupation: "", ModelName: "s_m_x_aa_constructionworker_00"}) != "construction" {
		t.Error("model name should say construction")
	}
}
