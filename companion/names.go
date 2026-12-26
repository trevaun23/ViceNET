package main

import (
	"math/rand"
	"strings"
)

// Names (1.18): someone starts with a first name only ("TALK - ROSA"). The Meta role's quick-bio call (which gets
// everything the game says about them) picks a fitting first name (while they haven't spoken yet), the last name
// and sometimes a middle name. Once they've said two lines, their full name shows: dashboard, TALK prompt,
// subtitles. Story characters keep the game's name; persistent NPCs always show their full name.

// fullName: first, middle and last name joined.
func (n *NPC) fullName() string {
	return strings.Join(strings.Fields(strings.Join([]string{n.First, n.Middle, n.Last}, " ")), " ")
}

// applyName sets Name from the parts: first name only until they've said two lines (and aren't persistent).
func applyName(n *NPC) {
	if n.PCHash != "" && knownCharacter(parsePC(n.PCHash)) != "" {
		return // a story character keeps the game's name
	}
	if n.GameName != "" && !n.KeepFirst {
		n.Name = n.GameName // (2.0.13) named by the game: their full name from the start
		return
	}
	if n.First == "" {
		splitNameParts(n)
	}
	if n.First == "" {
		return
	}
	if n.Spoken >= 2 || n.VNID != "" || n.Persistent && n.Last != "" {
		n.Name = n.fullName()
	} else {
		n.Name = n.First
	}
}

func parsePC(h string) uint32 {
	var v uint32
	for _, c := range strings.ToUpper(h) {
		switch {
		case c >= '0' && c <= '9':
			v = v<<4 | uint32(c-'0')
		case c >= 'A' && c <= 'F':
			v = v<<4 | uint32(c-'A'+10)
		}
	}
	return v
}

// splitNameParts: an older record's "First Last" into its parts.
func splitNameParts(n *NPC) {
	f := strings.Fields(n.Name)
	if len(f) == 0 || n.Name == "someone" {
		return
	}
	n.First = f[0]
	switch len(f) {
	case 1:
	case 2:
		n.Last = f[1]
	default:
		n.Middle, n.Last = strings.Join(f[1:len(f)-1], " "), f[len(f)-1]
	}
	if n.Spoken == 0 {
		for _, l := range n.History {
			if l.Speaker == n.Name {
				n.Spoken++
			}
		}
	}
}

// noteSpoke: they said a line; at the second their full name shows.
func noteSpoke(id string) {
	if id == "" || id == "player" || id == "self" || id == "phone" {
		return
	}
	var before, after string
	withNPC(id, func(n *NPC) {
		before = n.Name
		n.Spoken++
		applyName(n)
		after = n.Name
	})
	go metaEnsure(id) // (2.0.13) someone talking gets the plugin fields they lack
	if after != "" && before != after {
		publish("name", after, before+" is "+after, nil)
		refreshPromptLabel()
	}
}

// middleNameRule: whether this person gets a middle name. Decided here, not by the model, so it really is
// random: about 3 in 10 people use one; Hispanic people much more often (a later roll lets the model give one
// only when they are).
func middleNameRule() string {
	r := rand.Float64()
	switch {
	case r < 0.28:
		return "Give them a middle name (one the family would really have used)."
	case r < 0.65:
		return "Give them a middle name ONLY if they're Hispanic/Latino (or from a background where everyone uses one); otherwise leave it empty."
	}
	return "No middle name: leave it empty."
}

// setNameParts from the Meta role's reply (quick bio or persona name).
func setNameParts(id, first, middle, last string) {
	first, middle, last = cleanNamePart(first), cleanNamePart(middle), cleanNamePart(last)
	if last == "" {
		return
	}
	var before, after string
	withNPC(id, func(n *NPC) {
		if n.PCHash != "" && knownCharacter(parsePC(n.PCHash)) != "" || n.GameName != "" {
			return
		}
		before = n.Name
		if first != "" && !nameFitsSex(first, n.Male) { // (2.2.51) a name of the other sex never goes on them
			first = ""
		}
		if first != "" && n.Spoken == 0 && n.VNID == "" && !n.KnowsName {
			n.First = first // nobody has heard them yet: the first name can still change to one that fits
		} else if n.First == "" {
			n.First = first
		}
		if n.Last == "" { // (2.0.53) a last name, once someone has one, is theirs: never re-assigned
			n.Middle, n.Last = middle, last
		}
		applyName(n)
		after = n.Name
	})
	if before != after {
		refreshPromptLabel()
	}
}

func cleanNamePart(s string) string {
	s = strings.TrimSpace(strings.Trim(s, "\"'.,"))
	if l := strings.ToLower(s); l == "none" || l == "n/a" || l == "null" || l == "-" {
		return ""
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// refreshPromptLabel: the TALK prompt shows the new name at the next sync.
func refreshPromptLabel() { go syncNativeUI() }

// repairFromBio (2.0.53): a persistent person's full bio is who they are. A quick sketch written over it later
// (a respawn race: Marisol Whitaker, electrician, came back as "Marisol Ruiz, pharmacy technician") is dropped,
// and the bio's full name and job come back.
func repairFromBio(n *NPC) {
	if !n.Persistent || n.Bio == nil || n.GameName != "" {
		return
	}
	late := n.Quick != nil && !n.Bio.Generated.IsZero() && n.Quick.Made.After(n.Bio.Generated)
	if late {
		n.Quick = nil
		if o := strings.TrimSpace(strings.SplitN(n.Bio.Occupation, ";", 2)[0]); o != "" {
			n.Occupation = o
		}
	}
	f := strings.Fields(n.Bio.FullName)
	if len(f) < 2 || (n.First != "" && !strings.EqualFold(f[0], n.First)) {
		return
	}
	last, middle := f[len(f)-1], strings.Join(f[1:len(f)-1], " ")
	if late || n.Last == "" {
		if !strings.EqualFold(n.Last, last) {
			logf("%s: name restored from their bio: %s", n.Name, n.Bio.FullName)
		}
		n.First, n.Middle, n.Last = f[0], middle, last
		applyName(n)
	}
}
