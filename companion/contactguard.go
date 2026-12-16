package main

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

// (2.0.61) Phone numbers reach the player only through the actions GiveContactToPlayer and ShareNumber, and
// only when they make sense:
//   - GiveContactToPlayer: a real conversation (3+ lines each way in 30 min) where numbers or plans came up;
//     never someone fighting you, against you, or who attacked you in the last 2 hours;
//   - ShareNumber: the player asked for a number in the last 5 minutes; same "not against you" rule.
// Both are checked when the action is offered and again when it runs (the AI can name an action that wasn't
// offered). A phone number said out loud by someone who isn't giving it through an action is cut from the line.

var (
	attackMu   sync.Mutex
	attackedAt = map[string]time.Time{} // NPC key -> when they last attacked the player
)

func noteAttackedPlayer(idOrKey string) {
	k := relKey(idOrKey)
	if k == "" || k == "player" {
		return
	}
	attackMu.Lock()
	attackedAt[k] = time.Now()
	attackMu.Unlock()
}

func attackedPlayerRecently(idOrKey string) bool {
	k := relKey(idOrKey)
	attackMu.Lock()
	defer attackMu.Unlock()
	t, ok := attackedAt[k]
	return ok && time.Since(t) < 2*time.Hour
}

// contactBlockedNow: fighting, against the player right now, or attacked them recently.
func contactBlockedNow(s *Snapshot, n NPC) bool {
	if attackedPlayerRecently(n.Key) {
		return true
	}
	if s != nil {
		if p, ok := s.ped(n.ID); ok && (p.Combat || againstPlayerNow(p, n)) {
			return true
		}
	}
	return false
}

// playerAskedForNumber: one of the player's last lines to them (5 min) asks for a number.
func playerAskedForNumber(n NPC) bool {
	pn := playerName()
	for i := len(n.History) - 1; i >= 0 && i >= len(n.History)-8; i-- {
		l := n.History[i]
		if time.Since(l.Time) > 5*time.Minute {
			break
		}
		if (l.Speaker == pn || l.Speaker == "player") && numberTalkRe.MatchString(l.Text) {
			return true
		}
	}
	return false
}

var spokenPhoneRe = regexp.MustCompile(`\(?\b\d{3}\)?[-. ]?\d{3}[-. ]?\d{4}\b`)

// stripSpokenNumber: a phone number in a line from someone who isn't giving one through an action is cut
// (the player only gets numbers through the actions; a number said aloud never reached the phone anyway).
func stripSpokenNumber(n NPC, speech, action string) string {
	if action == "GiveContactToPlayer" || action == "ShareNumber" || !spokenPhoneRe.MatchString(speech) {
		return speech
	}
	out := strings.TrimSpace(spokenPhoneRe.ReplaceAllString(speech, ""))
	out = strings.Join(strings.Fields(out), " ")
	docWrite("guardrail", n.Name+": phone number cut from a line (numbers only come with GiveContactToPlayer / ShareNumber)")
	return out
}
