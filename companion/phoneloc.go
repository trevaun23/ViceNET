package main

import (
	"fmt"
	"regexp"
	"strings"
)

// (2.0.64) "/l" in a text: your current location, compact ("📍 Y Hotel, Ocean Dr & 5th St, Ocean Beach").
// Typing "/l" and a space fills it in right there in the text bar; a "/l" still in the text when you send it
// is filled in then. The person you text gets the place in the message itself (and knows where you are).

var locTokenRe = regexp.MustCompile(`(^|\s)/l(\s|$)`)

func compactLocation() string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	li := locationAt(s.Player.X, s.Player.Y, s.Player.Interior, s.Player.Street, s.Player.Cross)
	var p []string
	if li.Building != "" {
		p = append(p, li.Building)
	} else if li.Landmark != "" && li.LandmarkM <= 120 {
		p = append(p, li.Landmark)
	}
	if li.Street != "" {
		st := li.Street
		if li.Crossing != "" {
			st += " & " + li.Crossing
		}
		p = append(p, st)
	}
	if li.District != "" {
		p = append(p, li.District)
	} else if li.Region != "" {
		p = append(p, li.Region)
	}
	if len(p) == 0 {
		return fmt.Sprintf("📍 (%.0f, %.0f)", s.Player.X, s.Player.Y)
	}
	return "📍 " + strings.Join(p, ", ")
}

// fillLocation: every "/l" in a text becomes the compact location.
func fillLocation(text string) string {
	if !locTokenRe.MatchString(text) {
		return text
	}
	loc := compactLocation()
	if loc == "" {
		return text
	}
	for locTokenRe.MatchString(text) {
		text = locTokenRe.ReplaceAllString(text, "${1}"+loc+"${2}")
	}
	return text
}

// fillLocationTyped: "/l " just typed at the end of the text bar becomes the location as you type.
func fillLocationTyped(typed []rune) []rune {
	s := string(typed)
	if strings.HasSuffix(s, "/l ") && (len(s) == 3 || s[len(s)-4] == ' ') {
		if loc := compactLocation(); loc != "" {
			return []rune(s[:len(s)-3] + loc + " ")
		}
	}
	return typed
}
