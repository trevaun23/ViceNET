package main

import (
	"testing"
	"time"
)

// (2.0.6) parseWhen now understands a day name ("Saturday at 9pm"), not just a relative/clock time, for
// group meets, individual meets and NPC visits alike (they all go through this one function).
func TestParseWhenWeekday(t *testing.T) {
	// a Wednesday
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	if now.Weekday() != time.Wednesday {
		t.Fatalf("test fixture isn't a Wednesday: %v", now.Weekday())
	}
	t.Run("later this week", func(t *testing.T) {
		got, ok := parseWhen("Saturday at 9pm", now)
		if !ok {
			t.Fatal("expected a time")
		}
		if got.Weekday() != time.Saturday || got.Hour() != 21 {
			t.Fatalf("got %v", got)
		}
		if got.Sub(now) <= 0 || got.Sub(now) > 7*24*time.Hour {
			t.Fatalf("expected within the coming week, got %v away", got.Sub(now))
		}
	})
	t.Run("named day already passed this week rolls to next week", func(t *testing.T) {
		// it's Wednesday noon; "Monday at 9am" must mean next Monday, not yesterday
		got, ok := parseWhen("Monday at 9am", now)
		if !ok {
			t.Fatal("expected a time")
		}
		if !got.After(now) {
			t.Fatalf("expected a future time, got %v (now=%v)", got, now)
		}
		if got.Weekday() != time.Monday {
			t.Fatalf("got %v", got.Weekday())
		}
	})
	t.Run("today named and still ahead", func(t *testing.T) {
		got, ok := parseWhen("Wednesday at 6pm", now)
		if !ok {
			t.Fatal("expected a time")
		}
		if got.YearDay() != now.YearDay() {
			t.Fatalf("expected later today, got %v", got)
		}
	})
}

func TestSoundsLikeDecline(t *testing.T) {
	cases := map[string]bool{
		"nah, can't make it tonight":       true,
		"sorry, I'm busy this weekend":     true,
		"maybe another time":               true,
		"sure, I'll be there at 9":         false,
		"sounds good, see you at the pier": false,
		"I'll pass on that one":            true,
	}
	for s, want := range cases {
		if got := soundsLikeDecline(s); got != want {
			t.Errorf("soundsLikeDecline(%q) = %v, want %v", s, got, want)
		}
	}
}
