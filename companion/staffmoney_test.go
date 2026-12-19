package main

import "testing"

func TestMakesADay(t *testing.T) {
	cases := []struct {
		e    Employee
		want int
	}{
		{Employee{Terms: "sworn", Pay: 100}, 0},
		{Employee{Pay: 50}, 60},                            // 1.2 times the pay
		{Employee{Pay: 200}, 240},                          // 1.2 times the pay
		{Employee{Terms: "partner"}, 400},                  // partner default
		{Employee{Pay: 500, Level: 3}, 900},                // +25% a level
		{Employee{Pay: 500, Output: 9999, Level: 5}, 1200}, // a hand-set figure is ignored
	}
	for _, c := range cases {
		if got := c.e.makesADay(); got != c.want {
			t.Errorf("%+v: got %d, want %d", c.e, got, c.want)
		}
	}
	if termsKey("Partnership") != "partner" || termsKey("Sworn") != "sworn" || termsKey("Employed") != "employed" {
		t.Error("termsKey")
	}
}

func TestJobOffer(t *testing.T) {
	for _, s := range []string{"Danielle, come work for me", "I want to hire you as a bartender", "I've got a job for you at the club", "you should join my crew", "want a job?", "I'm offering you a position"} {
		if !isJobOffer(s) {
			t.Error("missed:", s)
		}
	}
	for _, s := range []string{"how's work going", "you're fired", "what do you do for work", "nice job back there"} {
		if isJobOffer(s) {
			t.Error("false:", s)
		}
	}
}
