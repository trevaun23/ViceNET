package main

import (
	"strings"
)

// Traits that fit the ped type (2.0.14). Whatever the model writes, a gang member stays a short-fused hothead and a
// vagrant stays an erratic, usually-using street person: their traits are kept inside bounds that fit what the
// game made them, so walking up to them feels right. Traits set by hand on the dashboard are left alone.

type traitBound struct{ min, max int }

type archetype struct {
	ID     string
	Truth  string // for bios, the quick bio and the trait writer
	Bounds map[string]traitBound
}

const tbNone = 999

func lo(v int) traitBound { return traitBound{v, tbNone} }
func hi(v int) traitBound { return traitBound{-tbNone, v} }

var archetypes = map[string]archetype{
	"gang": {"gang", "They're in a gang: quick to anger with an extremely short fuse, a little crazy, territorial, distrustful, proud, vengeful; respect is everything and disrespect gets answered. Polite strangers get suspicion, not warmth.",
		map[string]traitBound{"hot_tempered": lo(55), "aggressive": lo(50), "confrontational": lo(50), "crime_loving": lo(60), "vengeful": lo(40),
			"dominant": lo(30), "thrill_seeker": lo(30), "reckless_driver": lo(25), "mischievous": lo(15), "rebellious": lo(40),
			"friendly": hi(-10), "trusting": hi(-40), "respectful": hi(-20), "patient": hi(-45), "empathetic": hi(-20), "proper": hi(-50), "sensitive": hi(0)}},
	"tweaker": {"tweaker", "They're an addict (meth, crack or worse): twitchy, paranoid, erratic, fast-talking or scattered, quick to anger and quick to beg or hustle; moods swing hard.",
		map[string]traitBound{"hot_tempered": lo(40), "aggressive": lo(20), "spontaneous": lo(30), "energetic": lo(20), "opportunistic": lo(30), "dishonest": lo(20),
			"patient": hi(-40), "trusting": hi(-30), "friendly": hi(15), "clean": hi(-50), "proper": hi(-60), "methodical": hi(-30), "respectful": hi(0)}},
	"vagrant": {"vagrant", "They live on the street. Most people like them are using (crack, meth, booze): rough, erratic, suspicious, quick to anger, often hustling for change; a few are just down on their luck.",
		map[string]traitBound{"hot_tempered": lo(25), "aggressive": lo(0), "alcohol_loving": lo(20), "opportunistic": lo(20),
			"trusting": hi(-20), "friendly": hi(20), "clean": hi(-40), "proper": hi(-50), "patient": hi(0), "fashion_conscious": hi(-50), "status_seeking": hi(-20)}},
}

// archetypeOf: which bounds fit this person ("" = none).
func archetypeOf(n NPC) string {
	g := strings.ToUpper(n.Group)
	m := strings.ToLower(n.ModelName)
	style := strings.ToLower(parseModelName(n.ModelName).Style + " " + n.PedType)
	occ := strings.ToLower(n.Occupation)
	has := func(s string, w ...string) bool {
		for _, x := range w {
			if strings.Contains(s, x) {
				return true
			}
		}
		return false
	}
	switch {
	case strings.HasPrefix(m, "g_") || strings.HasPrefix(g, "REL_GANG") || g == "REL_PILL_GANG" || g == "REL_BILL_MAFIA" || g == "CRIMINAL" || g == "DEALER" || has(style, "gang", "cartel", "thug"):
		if n.Police {
			return ""
		}
		return "gang"
	case g == "TWEAKERS" || g == "JUNKIES" || has(style, "tweaker", "junkie", "crackhead", "methhead", "addict"):
		return "tweaker"
	case g == "SHABBY_HOMELESS" || has(style, "vagrant", "homeless", "tramp", "hobo", "unstable", "beggar") || occ == "homeless":
		return "vagrant"
	}
	return ""
}

// alignTraits: values kept inside their archetype's bounds (a little spread so they don't all match).
func alignTraits(n NPC, vals map[string]int) map[string]int {
	a, ok := archetypes[archetypeOf(n)]
	if !ok || vals == nil {
		return vals
	}
	out := make(map[string]int, len(vals))
	for k, v := range vals {
		out[k] = v
	}
	for k, b := range a.Bounds {
		v, has := out[k]
		if !has {
			continue
		}
		j := int(seeded(n.Key, "align"+k) % 21) // 0..20
		if b.min != -tbNone && v < b.min {
			out[k] = clampTrait(b.min + j)
		}
		if b.max != tbNone && v > b.max {
			out[k] = clampTrait(b.max - j)
		}
	}
	return out
}

// archetypeTruth: the line for generators ("" = none).
func archetypeTruth(n NPC) string {
	if a, ok := archetypes[archetypeOf(n)]; ok {
		return a.Truth
	}
	return ""
}
