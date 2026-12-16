package main

import (
	"math"
	"strings"
	"time"
)

// Group meets and visits (2.0.32): once the player is within 100 m of anyone who came to meet them (at the
// meeting place, or a visitor on foot), everyone who came for the same meet-up becomes the player's companion,
// so the group sticks together instead of standing around.

// makeCompanion: the bodyguard package (the companion package) and following, once.
func makeCompanion(id, why string) bool {
	n := npcSnapshot(id)
	if id == "" || n.Following || n.Guard || n.Deceased {
		return false
	}
	sendCmd("ACT", companionCmd(), id, noID, "")
	setFollowing(id, true, true)
	publish("action", n.Name, n.Name+" is with you now (companion: "+why+")", nil)
	return true
}

// companionGroupOf: everyone else who set off for the same meet-up as this person (visits started within 3
// minutes of theirs, meetings made within 10 minutes at the same place) and is within 250 m.
func companionGroupOf(key string, started time.Time) {
	s := currentWorld()
	if s == nil {
		return
	}
	near := func(id string) bool {
		p, ok := s.ped(id)
		return ok && !p.Dead && s.distToPlayer(p) <= 250
	}
	visitMu.Lock()
	var ents []string
	for k, v := range visits {
		if k == key || v.Hostile || v.Target != "player" || v.State == "failed" {
			continue
		}
		if dt := v.Started.Sub(started); dt > -3*time.Minute && dt < 3*time.Minute && v.Ent != "" {
			ents = append(ents, v.Ent)
			v.companion = true
		}
	}
	visitMu.Unlock()
	for _, e := range ents {
		if near(e) {
			makeCompanion(e, "the group meet-up")
		}
	}
	companionMeetGroup(key, "")
}

// companionMeetGroup: the meetings made together with this person's (same place, within 10 minutes): all
// of them join you. place "" = the place of this person's latest meeting.
func companionMeetGroup(key, place string) {
	s := currentWorld()
	if s == nil {
		return
	}
	phoneMu.Lock()
	var mine *Meeting
	for _, m := range phoneData.Meetings {
		if m.Key == key && (place == "" || strings.EqualFold(m.Place, place)) && (mine == nil || m.Created.After(mine.Created)) {
			mine = m
		}
	}
	var keys []string
	if mine != nil {
		for _, m := range phoneData.Meetings {
			if strings.EqualFold(m.Place, mine.Place) && math.Abs(m.Created.Sub(mine.Created).Minutes()) < 10 &&
				(m.State == "pending" || m.State == "traveling" || m.State == "waiting" || m.State == "met") {
				keys = append(keys, m.Key)
				if m.State != "met" {
					m.State, m.Note = "met", "the group met up"
				}
			}
		}
	}
	savePhoneLocked()
	phoneMu.Unlock()
	for _, k := range keys {
		if n, ok := personaByKey(k); ok && n.ID != "" {
			if p, ok := s.ped(n.ID); ok && !p.Dead && s.distToPlayer(p) <= 250 {
				makeCompanion(n.ID, "the meet-up")
			}
		}
	}
}
