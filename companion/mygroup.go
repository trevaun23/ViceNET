package main

import (
	"fmt"
	"sort"
	"strings"
)

// "My Group" (2.0.33): with two or more companions around, the people strip under the text box has My Group
// next to Auto. A line said to it is said to all of them: every one of them hears it (their history), the one
// it fits best answers (named in the line, else the closest), and another may add their own take.

const groupTarget = "group"

// groupCompanions: the player's companions in earshot (closest first).
func groupCompanions(s *Snapshot) []Ped {
	if s == nil {
		return nil
	}
	var out []Ped
	for _, p := range s.Peds {
		if (p.Follower || p.Guard) && !p.Dead && s.distToPlayer(p) <= nearbyR()+10 {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return s.distToPlayer(out[i]) < s.distToPlayer(out[j]) })
	return out
}

// sayToGroup: false when no companion is here (the line goes the usual way).
func sayToGroup(text, source string) bool {
	s := currentWorld()
	comps := groupCompanions(s)
	if len(comps) == 0 {
		return false
	}
	showSubtitle(playerName(), text, 0)
	var names []string
	for _, c := range comps {
		names = append(names, npcName(c.ID))
	}
	// who answers: someone named in the line, else the closest
	first := comps[0]
	low := strings.ToLower(text)
	for _, c := range comps {
		if fn := strings.ToLower(strings.Fields(npcName(c.ID) + " x")[0]); len(fn) > 2 && strings.Contains(low, fn) {
			first = c
			break
		}
	}
	heard := strings.TrimSpace(text)
	for _, c := range comps {
		addHistory(c.ID, playerName(), heard+" (to all of you)")
		markPlayerTalk(c.ID)
		notePlayerSaid(c.ID, heard)
	}
	addDialogue("player", first.ID, heard, source, false, "group")
	publish("player", playerName()+" → my group ("+strings.Join(names, ", ")+")", heard, map[string]string{"why": "My Group"})
	trigger := fmt.Sprintf("%s says to all of you (the whole group: %s): \"%s\". Answer for yourself; the others hear it too.", playerName(), strings.Join(names, ", "), heard)
	a := first.ID
	requestSpeak(P0Player, "", heard, 0, func(t *SpeechTurn) {
		npcRespondT(a, "player", trigger, 0, t)
		ensureBio(a)
	})
	if len(comps) > 1 {
		second := comps[0]
		if second.ID == first.ID {
			second = comps[1]
		}
		b := second.ID
		trig2 := fmt.Sprintf("(%s just said to the whole group: \"%s\" and %s answered. Add your own short take, in your own way - agree, disagree, joke, or answer what was asked of you.)", playerName(), heard, npcName(a))
		requestSpeak(P1Directed, "my-group", trig2, 0, func(t *SpeechTurn) { npcRespondT(b, "player", trig2, 1, t) })
	}
	return true
}
