package main

// (2.2.48) Business visits that go somewhere: the plan's outcomes carry a "follow_up" (meet their boss at the
// marina tonight, take the first envelope to a contact, hear it from the man himself at a bar). When the visit ends
// that way, the follow-up becomes a real mission from the visit's leader (made persistent for it), taken on at once
// since it was agreed face to face: places from the game's list, new people where it needs them, the usual quest
// steps, blips and notices. A refusal that turns into a beating has no follow-up; leaving without an answer has none.

import (
	"fmt"
	"strings"
)

// bizFollowFor: the follow-up written for that ending ("" = none).
func bizFollowFor(ev *bizEvent, outcome string) string {
	if ev == nil {
		return ""
	}
	for _, o := range ev.Outcomes {
		if o.ID == outcome {
			f := strings.TrimSpace(o.FollowUp)
			if f == "" || len(strings.Fields(f)) < 4 || strings.EqualFold(f, "none") {
				return ""
			}
			return f
		}
	}
	return ""
}

func bizFollowUp(ev *bizEvent, yes bool) {
	if ev == nil || ev.Target != "player" || !C().QuestsEnabled {
		return
	}
	outcome := map[bool]string{true: "accept", false: "refuse"}[yes]
	follow := bizFollowFor(ev, outcome)
	if follow == "" {
		return
	}
	go func() {
		if _, err := persistNPC(ev.Leader, "a business visit's follow-up job"); err != nil {
			docWrite("intel", "business visit follow-up: "+npcName(ev.Leader)+" can't give it ("+err.Error()+")")
			return
		}
		lead := npcSnapshot(ev.Leader)
		if lead.VNID == "" {
			return
		}
		ended := map[bool]string{true: "agreed: " + ev.IfYes, false: "refused: " + ev.IfNo}[yes]
		seed := fmt.Sprintf("%s (%s) came to %s at %s about this: %s. %s %s. What comes of it now: %s", capFirst(ev.Group), lead.Name, playerName(), ev.Place, ev.Purpose, playerName(), ended, follow)
		id, err := intelQuestShaped(lead.Key, &intelShape{FollowUp: true, Seed: seed})
		if err != nil {
			docWrite("intel", fmt.Sprintf("business visit at %s: the follow-up (%s) couldn't be made into a mission: %v", ev.Place, follow, err))
			return
		}
		if q, ok := questCopy(id); ok {
			addMemory(lead.Key, fmt.Sprintf("After the visit at %s, you set %s up for what comes next: %s.", ev.Place, playerName(), q.Title))
			docWrite("intel", fmt.Sprintf("business visit at %s: what comes of it is a mission: %q (%s)", ev.Place, q.Title, q.Status))
		}
	}()
}
