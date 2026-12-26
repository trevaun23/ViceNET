package main

import "testing"

func TestBizThreatBecomesConsequence(t *testing.T) {
	ev := &bizEvent{Place: "Test Gas Station Z", Kind: "insurance", Group: "two adjusters", IfNo: "they file a formal complaint with the VCPD and blacklist the station"}
	bizAfterEnding(ev, "no")
	found := false
	staffMu.Lock()
	for _, c := range staff.BizConseq {
		if c.Place == ev.Place && c.Kind == "police" && !c.Done {
			found = true
		}
	}
	staffMu.Unlock()
	if !found {
		t.Fatal("the threat to call the VCPD is kept as a consequence")
	}
	bizAfterEnding(ev, "no") // once per kind per place
	n := 0
	staffMu.Lock()
	for _, c := range staff.BizConseq {
		if c.Place == ev.Place && c.Kind == "police" && !c.Done {
			n++
		}
	}
	staffMu.Unlock()
	if n != 1 {
		t.Fatal("kept once", n)
	}
	if len(bizConsequenceLines(ev.Place)) == 0 {
		t.Fatal("the planner sees it")
	}
	bizConsequenceDone(ev.Place, "police", "test over")
}
