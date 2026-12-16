package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// companionPhoneNote (2.0.63): a companion texting (one-on-one or in a group) knows they're the player's
// companion right now - where they are compared with the player and what they're doing, the player's other
// companions, and what's happened lately - so the texts fit what's going on instead of reading like a stranger's.
func companionPhoneNote(n NPC) string {
	if !(n.Following || n.Guard) || n.Captive {
		return ""
	}
	var b strings.Builder
	role := "following them"
	if n.Guard {
		role = "their bodyguard"
	}
	fmt.Fprintf(&b, "\n\nYou are %s's companion right now (%s).", playerName(), role)
	s := currentWorld()
	// where they are, from the game (works however far away they are)
	if e, ok := entityInfo(n.ID); ok && e.Exists && s != nil {
		d := math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y)
		dist := fmt.Sprintf("%.0f m (%.0f ft)", math.Round(d), math.Round(d*3.281/5)*5)
		switch {
		case e.Veh && s.Player.Veh && d < 6:
			fmt.Fprintf(&b, " You're riding in the same car as %s, right beside them: texting each other from the same car (a joke, something private, or something you wouldn't say out loud).", playerName())
		case d < 15:
			fmt.Fprintf(&b, " You're right there with %s (%s away): texting someone who's standing next to you (something private, a joke, or something you wouldn't say out loud).", playerName(), dist)
		case carFollowing(n.Key):
			fmt.Fprintf(&b, " You're driving after %s in your own car, %s behind.", playerName(), dist)
		case n.Waiting:
			fmt.Fprintf(&b, " %s told you to wait; you're waiting, %s from them.", playerName(), dist)
		default:
			fmt.Fprintf(&b, " You're %s from %s right now.", dist, playerName())
		}
	} else if n.Waiting {
		fmt.Fprintf(&b, " %s told you to wait; you're waiting where they left you.", playerName())
	}
	// the player's other companions
	var others []string
	for _, o := range allNPCs() {
		if o.Key == n.Key || !(o.Following || o.Guard) || o.Captive || o.Deceased {
			continue
		}
		w := o.Name
		if e, ok := entityInfo(o.ID); ok && e.Exists && s != nil {
			w += fmt.Sprintf(" (%.0f m from %s)", math.Hypot(e.X-s.Player.X, e.Y-s.Player.Y), playerName())
		}
		others = append(others, w)
	}
	if len(others) > 0 {
		fmt.Fprintf(&b, " %s's other companions right now: %s.", playerName(), strings.Join(others, ", "))
	} else {
		fmt.Fprintf(&b, " You're %s's only companion right now.", playerName())
	}
	// what's happened lately (the last 20 minutes, the notable things)
	var evs []Event
	for _, e := range recentEvents("", 12) {
		if e.Importance >= 2 && time.Since(e.Time) < 20*time.Minute {
			evs = append(evs, e)
		}
		if len(evs) >= 5 {
			break
		}
	}
	if len(evs) > 0 {
		b.WriteString("\nWhat's happened lately around " + playerName() + " (newest first):\n" + eventLines(evs))
	}
	b.WriteString("\nYour texts fit all this: what you're doing together, what just happened. Don't text as if you hadn't seen them in ages.")
	return b.String()
}
