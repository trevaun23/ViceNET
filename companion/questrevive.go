package main

// (2.2.47) An offer that ran out isn't forgotten by the one who made it: they know it lapsed, and when the player
// comes round to it after all ("sure, let's do it now, let's go"), in person or by text, it's back on
// (ReviveQuest): the same job, accepted, from its first step. Within a day of it lapsing; an offer the player
// turned down to their face stays turned down.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const reviveWithin = 24 * time.Hour

// revivableQuest: the giver's most recent offer that ran out (or went unanswered) in the last day, if any.
func revivableQuest(giverVN string) (Quest, bool) {
	var best Quest
	found := false
	for _, q := range allQuests() {
		if q.GiverID != giverVN || q.GiverID == "" || encounterQuest(q) {
			continue
		}
		lapsed := q.Status == QExpired || (q.Status == QDeclined && q.DecisionMode == "silent")
		if !lapsed || time.Since(q.EndedAt) > reviveWithin && !q.EndedAt.IsZero() {
			continue
		}
		if !found || q.EndedAt.After(best.EndedAt) {
			best, found = q, true
		}
	}
	return best, found
}

// reviveQuest: the lapsed offer is offered again and accepted, in one go.
func reviveQuest(id string) (Quest, error) {
	questMu.Lock()
	q, ok := questByID[id]
	if !ok {
		questMu.Unlock()
		return Quest{}, errors.New("no such quest")
	}
	if !(q.Status == QExpired || (q.Status == QDeclined && q.DecisionMode == "silent")) {
		st := q.Status
		questMu.Unlock()
		return Quest{}, fmt.Errorf("it's %s, not lapsed", st)
	}
	q.setStatus(QPending, "brought back: "+playerName()+" said yes after all")
	q.OfferExpiresGame, q.EndReason, q.EndedAt = 0, "", time.Time{}
	q.QuietDone, q.QuietCheckGame = false, 0
	q.Current = 0
	for _, o := range q.Objectives {
		if o != nil {
			o.Status, o.Progress = ObjInactive, ""
		}
	}
	saveQuestsLocked()
	questMu.Unlock()
	return decideQuest(id, "accept", "")
}

// lapsedQuestNote: what the giver knows about their offer that ran out.
func lapsedQuestNote(n NPC) []string {
	q, ok := revivableQuest(n.VNID)
	if !ok {
		return nil
	}
	return []string{fmt.Sprintf("[YOUR OFFER RAN OUT] You asked %s for %q (%s), and the offer ran out before they took it. You know that. If they say now they'll do it (\"sure, let's do it now\", \"let's go\"), it's back on: ReviveQuest, and tell them the first step. Don't bring it up again and again: once, if it fits.", playerName(), q.Title, stripVNIDs(q.Summary))}
}

var reviveYesRe = regexp.MustCompile(`(?i)\b(sure|yes|yeah|yep|ok(ay)?|alright|aight|bet|i'?m (in|down)|count me in|let'?s (do it|go|roll|get it done)|i'?ll do it|i can do it( now)?|still need (help|me|that done)|is (it|that|the job) still (on|open|available))\b`)

func init() {
	actionDefs = append(actionDefs, &ActionDef{Name: "ReviveQuest", Category: "Quests", DefaultOn: true,
		Params:      `{}`,
		Description: "Your offer to {{ player.name }} ran out before they answered, and now they say they'll do it after all (\"sure, let's do it now\", \"let's go\"): it's back on.",
		Effect:      "the lapsed job is offered again and accepted: it starts from its first step (2.2.47)", When: "your offer ran out in the last day",
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			_, ok := revivableQuest(n.VNID)
			return ok && !p.Combat
		},
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			q, ok := revivableQuest(n.VNID)
			if !ok {
				prm["_failed"] = "no offer of theirs ran out lately"
				return ""
			}
			c, err := reviveQuest(q.ID)
			if err != nil {
				prm["_failed"] = err.Error()
				return ""
			}
			docWrite("quests", fmt.Sprintf("%s: %q is back on: %s said yes after the offer ran out", n.Name, c.Title, playerName()))
			return fmt.Sprintf("%s's job %q is back on", n.Name, c.Title)
		}})
}

// reviveAsked: the player's words plainly take the job on after all (used to make sure it happens in person; a
// bare "yeah" in a chat isn't enough for that).
var reviveSureRe = regexp.MustCompile(`(?i)\b(let'?s (do it|do this|go|roll|get it done|get to it)|i'?ll do it|i can do it|i'?m (in|down)( for it)?|count me in|still need (help|me|that( done)?|it done)|is (it|that|the job|that job) still (on|open|available)|i'?ll help( you)?( out)?)\b`)

func reviveAsked(said string) bool {
	said = strings.TrimSpace(said)
	return said != "" && reviveSureRe.MatchString(said) && !hangoutSaysNo(said)
}
