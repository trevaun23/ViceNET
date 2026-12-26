package main

import (
	"fmt"
	"strings"
	"time"
)

// chanceMeetNote (1.31): a persistent NPC who knows the player and is just out living their day (the Intel
// Director put them at one of their usual spots, or they were around anyway) didn't come to see the player.
// When the player walks up, it's a chance run-in ("Oh hey, didn't expect to see you here"), not a visit.
func chanceMeetNote(id string) string {
	n := npcSnapshot(id)
	if n.VNID == "" || n.Following || n.Guard {
		return ""
	}
	lv := relationLevel(getRelation(n.Key, "player"))
	if lv == "stranger" {
		return ""
	}
	// they did come for the player: a visit that arrived, a meeting, an errand for them
	if v := visitOf(n.Key); v != nil && v.Target == "player" && time.Since(v.Started) < 45*time.Minute && v.State != "failed" {
		return ""
	}
	if m := pendingMeeting(n.Key); m != nil {
		return ""
	}
	if inActive(id) != nil {
		return ""
	}
	// (2.2.52) someone in a job with the player (they gave it, or the player's step is with them) is expecting
	// them: Dariela, waiting for the filters she'd asked for, was told "nobody planned this... didn't expect them"
	// and said "Didn't expect to see you here" and "what brings you out here?"
	if inJobWithPlayer(n.VNID) {
		return ""
	}
	pname, greet := playerName(), "you"
	if f := strings.Fields(pname); len(f) > 0 {
		greet = f[0]
	}
	if !knowsPlayerName(id) {
		pname, greet = "them", "you"
	}
	// what they're here for: their usual day at this hour
	why := "your own reasons"
	if s := currentWorld(); s != nil {
		if it, ok := scheduleNow(n, float64(s.Clock.H)+float64(s.Clock.M)/60, s.Clock.Dow); ok && it.LocationName != "" {
			why = strings.ToLower(firstNonEmpty(it.Category, "your own business")) + " (" + it.LocationName + ")"
		}
	}
	// fresh: the player hasn't talked to them in the last 20 minutes before this line
	said := 0
	for _, l := range n.History {
		if time.Since(l.Time) < 20*time.Minute && l.Speaker != n.Name {
			said++
		}
	}
	if said > 1 {
		return fmt.Sprintf("You're here for %s; you didn't come here to see %s, you just ran into each other.", why, pname)
	}
	return fmt.Sprintf("Nobody planned this: you're here for %s, NOT to see %s, and you didn't expect them. This is a chance run-in: "+
		"react like one (surprised, e.g. \"Oh, hey %s! Didn't expect to see you here. What's up?\"), and if it comes up, say what brings you here. "+
		"Never act as if you came to visit them.", why, pname, greet)
}

func runInFor(speaker, target string) []string {
	if target != "player" {
		return nil
	}
	if s := chanceMeetNote(speaker); s != "" {
		return []string{s}
	}
	return nil
}

// inJobWithPlayer: a job they gave the player is offered, taken or under way, or ended in the last 3 hours, or a
// step under way is with them.
func inJobWithPlayer(vn string) bool {
	if vn == "" {
		return false
	}
	for _, q := range allQuests() {
		if q.GiverID != vn {
			continue
		}
		switch q.Status {
		case QPending, QAccepted, QInProgress:
			return true
		case QCompleted, QFailed, QAbandoned:
			if !q.EndedAt.IsZero() && time.Since(q.EndedAt) < 3*time.Hour {
				return true
			}
		}
	}
	if len(doneStepsFor(vn)) > 0 { // (2.2.54) their part is done, the job isn't over
		return true
	}
	for _, st := range liveSteps() {
		if stepActor(&st.q, &st.o) == vn || pStr(&st.o, "otherId") == vn || stepPerson(st.q, &st.o) == vn {
			return true
		}
	}
	return false
}
