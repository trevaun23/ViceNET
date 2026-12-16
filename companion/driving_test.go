package main

import (
	"testing"
	"time"
)

// (2.0.9) 100 ft is there; 200 ft once crawling; 300 ft only in bad traffic while crawling.
func TestCloseEnough(t *testing.T) {
	cases := []struct {
		d       float64
		slow    time.Duration
		traffic int
		want    bool
	}{
		{25, 0, 0, true},
		{50, 0, 0, false},
		{50, 5 * time.Second, 0, true},
		{80, 5 * time.Second, 2, false},
		{80, 5 * time.Second, 8, true},
		{80, 0, 8, false},
		{120, 10 * time.Second, 12, false},
	}
	for _, c := range cases {
		if got := closeEnough(c.d, c.slow, c.traffic); got != c.want {
			t.Errorf("closeEnough(%.0f m, %v, %d cars) = %v, want %v", c.d, c.slow, c.traffic, got, c.want)
		}
	}
}
