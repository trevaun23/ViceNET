package main

// (2.2.24) Mission people who come with you.
//
// quest_000030: "Protect Esther at Ajeja's Cafe" left Esther an ordinary bystander. Your companions took her for
// part of the fight and shot at her, she fought back (and swung at you), and she wandered about. Then "Bring Esther
// to Sterling Lawson at Rico's" sent her off on her own instead of with you. Now, for the length of the steps that
// need it, she's a companion: on your side (the game's companion rules: never hostile to you or your people), with
// you on foot and in your car.
//   - ProtectNPC: from the moment you're within 25 m of them (or the people coming for them are out).
//   - The next step needs them somewhere else and you've got them with you ("Bring Esther to Sterling at Rico's":
//     IntroduceNPCs, DeliverItem / ... to someone else, SpeakToNPC / MeetNPC at another place): they stay with you.
//   - EscortNPC already does this itself.
// When the mission no longer needs them with you (a step that doesn't, the mission over), they go back to their
// own life, unless they were already your companion before.

import (
	"fmt"
	"math"
	"sync"
	"time"
)

var (
	tagMu sync.Mutex
	tagQ  = map[string]string{} // ped id -> the quest they're with you for
)

func runQuestTagAlong() {
	for {
		time.Sleep(2 * time.Second)
		if !isConnected() || !gameActive() {
			continue
		}
		questTagTick()
	}
}

// tagNeeds: this step needs person vn with the player (and where: the step's place, if any).
func tagNeeds(q Quest, o QuestObjective, s *Snapshot, vn string) bool {
	switch o.Type {
	case "ProtectNPC":
		return pStr(&o, "actorId") == vn
	case "IntroduceNPCs":
		// "Bring Esther to Sterling": the one being brought comes with you; the other one is met where they are
		return pStr(&o, "actorId") == vn
	case "EscortNPC":
		return false // its own companion handling
	}
	return false
}

func questTagTick() {
	s := currentWorld()
	if s == nil || s.Player.PDead {
		return
	}
	live := liveSteps()
	// who's needed with the player now
	want := map[string]string{} // ped id -> quest id
	for _, st := range live {
		for _, k := range []string{"actorId", "otherId"} {
			vn := pStr(&st.o, k)
			if vn == "" || !tagNeeds(st.q, st.o, s, vn) {
				continue
			}
			n, p, ok := livePed(s, vn)
			if !ok || n.Deceased || p.Dead {
				continue
			}
			tagMu.Lock()
			already := tagQ[p.ID] == st.q.ID
			tagMu.Unlock()
			if already {
				want[p.ID] = st.q.ID
				continue
			}
			d := s.distToPlayer(p)
			switch st.o.Type {
			case "ProtectNPC":
				// close to them, or the people coming for them are already out
				if d > 25 && !st4Read(&st.q, &st.o).Spawned {
					continue
				}
			case "IntroduceNPCs":
				// only when you have them with you (just protected them, or right next to you) and the meeting is
				// somewhere else: otherwise the step's own presence brings them
				l := st.q.Locations[pStr(&st.o, "locationKey")]
				if d > 15 || (l != nil && math.Hypot(p.X-l.X, p.Y-l.Y) <= placeR(&st.o, 30)) {
					continue
				}
			}
			want[p.ID] = st.q.ID
			if n.Following || n.Guard {
				continue // your companion already: nothing to do, and nothing to undo later
			}
			if makeCompanion(p.ID, "mission: "+st.q.Title) {
				tagMu.Lock()
				tagQ[p.ID] = st.q.ID
				tagMu.Unlock()
				docWrite("quests", fmt.Sprintf("%s: %s is with you for this part (%s)", st.q.Title, n.Name, firstNonEmpty(st.o.Description, st.o.Type)))
			}
		}
	}
	// (2.2.41) the people collected for an outing are with you until they're dropped off or it ends
	for id, qid := range hangoutTagWants(s) {
		tagMu.Lock()
		already := tagQ[id] == qid
		tagMu.Unlock()
		want[id] = qid
		if already {
			continue
		}
		n := npcSnapshot(id)
		if n.Following || n.Guard {
			continue
		}
		if makeCompanion(id, "outing") {
			tagMu.Lock()
			tagQ[id] = qid
			tagMu.Unlock()
			docWrite("quests", n.Name+" is with you for the outing")
		}
	}
	// whoever the missions don't need with you any more goes back to their own life
	tagMu.Lock()
	var drop []string
	for id, qid := range tagQ {
		if want[id] != qid {
			drop = append(drop, id)
			delete(tagQ, id)
		}
	}
	tagMu.Unlock()
	for _, id := range drop {
		n := npcSnapshot(id)
		if !(n.Following || n.Guard) {
			continue
		}
		act("stop_following", n, "", "")
		setFollowing(id, false, false)
		markDismissed(id)
		dropTalk(id)
		docWrite("quests", n.Name+": the mission doesn't need them with you any more; back to their own life")
	}
}

// questTagged: they're with you because a mission needs them (not your own companion).
func questTagged(id string) bool {
	tagMu.Lock()
	defer tagMu.Unlock()
	_, ok := tagQ[id]
	return ok
}
