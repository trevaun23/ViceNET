package main

import (
	"testing"
	"time"
)

func TestAreaLevelSettles(t *testing.T) {
	var a areaLevel
	t0 := time.Now()
	if _, ok := a.step("Downtown", t0); ok {
		t.Fatal("no event at start")
	}
	a.step("Downtown", t0.Add(16*time.Second))
	if a.settled != "Downtown" {
		t.Fatal("first value should settle silently", a.settled)
	}
	a.step("Little Cuba", t0.Add(20*time.Second))
	if _, ok := a.step("Downtown", t0.Add(25*time.Second)); ok || a.cand != "" {
		t.Fatal("going back resets the candidate")
	}
	a.step("Little Cuba", t0.Add(30*time.Second))
	if _, ok := a.step("Little Cuba", t0.Add(40*time.Second)); ok {
		t.Fatal("not 15 s yet")
	}
	from, ok := a.step("Little Cuba", t0.Add(46*time.Second))
	if !ok || from != "Downtown" || a.settled != "Little Cuba" {
		t.Fatal("should fire Downtown -> Little Cuba", from, ok)
	}
	a.step("", t0.Add(50*time.Second))
	if _, ok := a.step("", t0.Add(66*time.Second)); ok || a.settled != "" || a.last != "Little Cuba" {
		t.Fatal("none here clears it silently, the last place is kept", a.settled, a.last)
	}
	a.step("Little Cuba", t0.Add(70*time.Second))
	if _, ok := a.step("Little Cuba", t0.Add(86*time.Second)); ok {
		t.Fatal("back where we were: no event")
	}
	a.step("", t0.Add(90*time.Second))
	a.step("", t0.Add(106*time.Second))
	a.step("Overtown", t0.Add(110*time.Second))
	if from, ok := a.step("Overtown", t0.Add(126*time.Second)); !ok || from != "Little Cuba" {
		t.Fatal("left Little Cuba (before the gap) for Overtown", from, ok)
	}
}
