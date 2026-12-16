package main

import (
	"fmt"
	"strings"
)

// Story state (2.0.19): the game's own Criminal Profile for Jason and Lucia (Psycho / Violent / Hardened /
// Professional) and how their relationship stands (Running on Empty / Not So Hot / Crazy in Love / Hot
// Together, or broken). Read by ViceNet.asi every 5 s with read-only script commands (VIper's notes).
// NPCs use it: strangers read the player's demeanour from the criminal profile (how they carry themselves);
// people who know the player also know where they stand with their partner.

var temperLabel = map[int]string{2: "Psycho", 4: "Violent", 5: "Hardened", 7: "Professional"}
var temperVibe = map[int]string{
	2: "comes across as unhinged and dangerous: unpredictable, could snap at any second; people get nervous, careful or impressed",
	4: "comes across as violent: quick to throw hands, a hothead people don't want to cross",
	5: "comes across as hardened: calm, seasoned, a quiet menace; someone who's seen and done a lot",
	7: "comes across as a professional: cool, careful, controlled; people read money and competence, not a thug",
}
var relLabel = []string{"Running on Empty", "Not So Hot", "Crazy in Love", "Hot Together"}

// playerTemper: the current player's criminal-profile tier (0 = unknown).
func playerTemper(s *Snapshot) int {
	switch uint32(s.Player.PC) {
	case 0xD058819F:
		return s.Player.STL
	}
	if s.Player.STJ != 0 {
		return s.Player.STJ
	}
	return s.Player.STL
}

func partnerName() string {
	if playerName() == "Lucia" {
		return "Jason"
	}
	if playerName() == "Jason" {
		return "Lucia"
	}
	return ""
}

func storyNote(n NPC) []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	var out []string
	if t := playerTemper(s); temperVibe[t] != "" {
		out = append(out, fmt.Sprintf("%s %s (react to that the way you would).", playerName(), temperVibe[t]))
	}
	if p := partnerName(); p != "" && s.Player.SRel != nil && *s.Player.SRel >= 0 && *s.Player.SRel < len(relLabel) && familiarity(n.Key, "player") >= 1 {
		st := strings.ToLower(relLabel[*s.Player.SRel])
		if s.Player.SBroken {
			st = "broken up right now"
		}
		out = append(out, fmt.Sprintf("You know %s is with %s; how they're doing lately: %s.", playerName(), p, st))
	}
	return out
}

// storyStatus: for the dashboard.
func storyStatus() map[string]any {
	s := currentWorld()
	if s == nil {
		return nil
	}
	m := map[string]any{"jason": temperLabel[s.Player.STJ], "lucia": temperLabel[s.Player.STL], "broken": s.Player.SBroken}
	if s.Player.SRel != nil && *s.Player.SRel >= 0 && *s.Player.SRel < len(relLabel) {
		m["relationship"] = relLabel[*s.Player.SRel]
	}
	return m
}
