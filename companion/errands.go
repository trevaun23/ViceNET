package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// A follower's errand with an end time (1.23). LocalInteraction with endTime: the follower / bodyguard leaves
// the player's group to do it (they said out loud how long they'll be). At the end time (game clock):
//   - the player is within 250 m: they come back and follow (or guard) again;
//   - otherwise (or they despawned): they text the player and come over to where the player is (a visit).

var leadingNum = regexp.MustCompile(`^\s*\d`)

func localUntil(n NPC, endTime string) {
	now, ok := gameNowT()
	if !ok {
		return
	}
	et := strings.TrimSpace(endTime)
	if leadingNum.MatchString(et) && !strings.ContainsAny(strings.ToLower(et), "apm:") {
		et = "in " + et // "20 minutes" -> "in 20 minutes"
	}
	when, later := parseWhen(et, now)
	if !later {
		when = now.Add(30 * time.Minute)
	}
	guard := n.Guard
	act("stop_following", n, "", "")
	setFollowing(n.ID, false, false)
	addMemory(n.ID, fmt.Sprintf("You left %s for a while to do something; you said you'd be done %s.", playerName(), whenText(when)))
	uiNote("clock", n.Name, "Back "+whenText(when)+".")
	go func() {
		start := time.Now()
		for time.Since(start) < 3*time.Hour {
			time.Sleep(3 * time.Second)
			t, ok := gameNowT()
			if dismissedSince(n.ID, start) {
				return // (2.0.4) told to stop following meanwhile: they don't come back
			}
			if !ok || t.Before(when) {
				continue
			}
			s := currentWorld()
			cur := npcSnapshot(n.ID)
			if s != nil && cur.ID != "" {
				if p, ok := s.ped(cur.ID); ok && !p.Dead && s.distToPlayer(p) <= 250 {
					if guard {
						act("bodyguard", cur, "", "")
					} else {
						act("follow", cur, "", "")
					}
					setFollowing(cur.ID, true, guard)
					trig := fmt.Sprintf("(You're done with what you went to do and you're back with %s. Say so, short.)", playerName())
					requestSpeak(P1Directed, "errand-back", trig, 0, func(ts *SpeechTurn) { npcRespondT(cur.ID, "player", trig, 1, ts) })
					return
				}
			}
			// far away or gone: a text, then they come to the player
			key := firstNonEmpty(cur.Key, n.Key)
			if getRelation(key, "player").Contact || cur.VNID != "" {
				npcTexts(key, "done. where you at? coming to you", "VisitPlayer", "errand")
			}
			if pn, ok := personaByKey(key); ok {
				if _, err := startVisit(pn, "player", false, "done with the errand"); err != nil {
					publish("system", n.Name, "errand: "+err.Error(), nil)
				}
			}
			return
		}
	}()
}

// playerAskedRecently: the player said something to this NPC in the last d (for actions that need their word).
func playerAskedRecently(npcID string, d time.Duration) bool {
	for _, l := range lastDLines(80) {
		if l.SpeakerID == "player" && l.TargetID == npcID && time.Since(l.Time) < d {
			return true
		}
	}
	return false
}
