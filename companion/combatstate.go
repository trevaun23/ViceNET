package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Combat state (2.0.66). The moment someone gets hit or starts fighting (punching, shooting, the game's combat
// task), ViceNet stops treating them as someone in a conversation: they get a fight state of their own, tracked
// from that trigger until they've stopped fighting for a few seconds.
//
//   - While it lasts, the dialogue model isn't used for them: conversation lines, NPC-to-NPC replies and
//     scenes they were in are dropped. What the player says to them gets a short reaction from the combat
//     model instead, about the fight.
//   - They react right away when it starts, and again when it changes (hit again, a new opponent, badly hurt,
//     a gun comes out), at most once every few seconds.
//   - When it ends, it's over for them with a note of what happened (who started it, how often they were hit),
//     kept for their next lines for a few minutes.
//
// (2.1.5) The player's companions are tracked too. In a fight they don't chat (no small talk, no NPC-to-NPC
// replies, no comments on what they see): one of them may shout one quick line when it kicks off, and when the
// player speaks to them they answer at once with one short line (the combat model, like everyone in a fight).
//
// (2.1.5) No reaction spam: everyone reacts when their fight starts; after that, at most two more reactions per
// fight, at least 20 s apart, and only for a real change (hit again, badly hurt, a gun out, a new opponent).

type combatState struct {
	Active  bool
	Since   time.Time // when it started
	Last    time.Time // the last sign of fighting (a hit, an attack, the combat task, running from it)
	Ended   time.Time
	Started string // what set it off ("the player hit you", "you started a fight with Rico")
	Target  string // who they fight: "player", a ped id, "" unknown
	Hits    int
	HP0     int // their health when it started
	Hurt    bool
	Gun     bool
	reactAt time.Time
	reacts  int // (2.1.5) reactions after the first one, this fight
}

const (
	combatQuiet    = 8 * time.Second  // this long without fighting = it's over for them
	combatReactGap = 20 * time.Second // (2.1.5, was 6 s) the shortest time between two reactions of one person
	combatMaxMore  = 2                // (2.1.5) reactions after the first one, per fight
	combatMemory   = 5 * time.Minute  // how long the aftermath stays in their prompt
)

var (
	combatMu     sync.Mutex
	combats      = map[string]*combatState{}
	combatReactT time.Time // the last fight reaction started (anyone): one every 1.5 s at most
	compReactT   time.Time // (2.1.5) the last companion's fight shout: one every 30 s at most
)

func combatWho(id string) string {
	switch id {
	case "player":
		return playerName()
	case "":
		return "someone"
	}
	return npcName(id)
}

// trackCombat runs on every world update (detectEvents): the triggers, the changes, the end.
func trackCombat(cur *Snapshot, old map[string]Ped) {
	now := time.Now()
	type react struct {
		p     Ped
		text  string
		first bool
	}
	var reacts []react
	seen := map[string]bool{}
	combatMu.Lock()
	for _, p := range cur.Peds {
		seen[p.ID] = true
		o, ok := old[p.ID]
		if !ok || !p.Human {
			continue
		}
		st := combats[p.ID]
		if p.Dead {
			if st != nil && st.Active {
				st.Active, st.Ended = false, now
				docWrite("combat", npcName(p.ID)+": fight over (dead)")
			}
			continue
		}
		hitBy, hit := "", false
		switch {
		case p.Wrp || o.Wrp:
			// (2.0.89) just teleported (into your car, aboard, to you): a knock or "hit by a car" from that isn't a
			// fight, a memory or an event
		case p.Dmg && !o.Dmg:
			hit, hitBy = true, "player"
		case o.HP > 0 && p.HP > 0 && p.HP < o.HP-4:
			hit, hitBy = true, p.Tgt
		case p.Hitv && !o.Hitv:
			hit, hitBy = true, "car"
		case p.Stun && !o.Stun:
			hit, hitBy = true, p.Tgt
		}
		attack := (p.Combat && !o.Combat) || (p.Shoot && !o.Shoot) || (p.Mel && !o.Mel)
		fighting := p.Combat || p.Shoot || p.Mel || p.Flee
		if st == nil || !st.Active {
			if !hit && !attack {
				continue
			}
			st = &combatState{Active: true, Since: now, Last: now, Target: p.Tgt, HP0: o.HP, Gun: p.Shoot || p.Aimg}
			if hitBy == "car" {
				st.Target = ""
			} else if hitBy != "" {
				st.Target = hitBy
			}
			switch {
			case hitBy == "car":
				st.Started, st.Hits = "a car hit you", 1
			case hit:
				st.Started, st.Hits = combatWho(hitBy)+" hit you", 1
			case p.Shoot:
				st.Started = "you opened fire on " + combatWho(p.Tgt)
			default:
				st.Started = "you got into a fight with " + combatWho(p.Tgt)
			}
			combats[p.ID] = st
			docWrite("combat", npcName(p.ID)+": fight started ("+st.Started+")")
			reacts = append(reacts, react{p, "It just kicked off: " + st.Started + ".", true})
			st.reactAt = now
			continue
		}
		// a fight going on: what changed
		what := ""
		if hit {
			st.Hits++
			if hitBy != "" && hitBy != "car" && hitBy != st.Target {
				st.Target = hitBy
			}
			what = combatWho(hitBy) + " hit you again"
			if hitBy == "car" {
				what = "a car hit you"
			}
		}
		if p.Tgt != "" && p.Tgt != st.Target && p.Combat {
			st.Target = p.Tgt
			if what == "" {
				what = "you're fighting " + combatWho(p.Tgt) + " now"
			}
		}
		if !st.Hurt && st.HP0 > 0 && p.HP > 0 && p.HP*100 < st.HP0*40 {
			st.Hurt = true
			what = "you're badly hurt now"
		}
		if !st.Gun && (p.Shoot || p.Aimg) {
			st.Gun = true
			if what == "" {
				what = "you've got a gun out now"
			}
		}
		if hit || attack || fighting {
			st.Last = now
		}
		if what != "" {
			docWrite("combat", npcName(p.ID)+": "+what)
			if now.Sub(st.reactAt) >= combatReactGap && st.reacts < combatMaxMore {
				st.reactAt = now
				st.reacts++
				reacts = append(reacts, react{p, "The fight goes on (" + st.Started + "): " + what + ".", false})
			}
		}
		if now.Sub(st.Last) > combatQuiet {
			st.Active, st.Ended = false, now
			docWrite("combat", fmt.Sprintf("%s: fight over (%s; hit %d time%s, %.0f s)", npcName(p.ID), st.Started, st.Hits, plural(st.Hits), st.Ended.Sub(st.Since).Seconds()))
		}
	}
	for id, st := range combats {
		if !seen[id] && (st.Active && now.Sub(st.Last) > time.Minute || !st.Active && now.Sub(st.Ended) > combatMemory) {
			delete(combats, id)
		}
	}
	combatMu.Unlock()
	for _, r := range reacts {
		combatReactAs(cur, r.p, r.text, "", r.first)
	}
}

// combatActive: they're fighting right now (by the state, not a single frame of the game's flag).
func combatActive(id string) bool {
	combatMu.Lock()
	defer combatMu.Unlock()
	st := combats[id]
	return st != nil && st.Active
}

// combatNote: for their prompt (selfNow): the fight they're in, or the one that just ended.
func combatNote(id string) string {
	combatMu.Lock()
	defer combatMu.Unlock()
	st := combats[id]
	if st == nil {
		return ""
	}
	hits := ""
	if st.Hits > 0 {
		hits = fmt.Sprintf(", hit %d time%s", st.Hits, plural(st.Hits))
	}
	if st.Active {
		against := ""
		if st.Target != "" {
			against = " with " + combatWho(st.Target)
		}
		side := ""
		if n := npcSnapshot(id); (n.Following || n.Guard) && C().CompanionsFight {
			// (2.0.74) a companion who got scared mid-fight cowered and quit following; "Companions join your fights"
			side = ". You're with " + playerName() + ": you fight on their side and stick with them; you don't cower, run off or walk out on them in the middle of it"
		}
		return fmt.Sprintf("IN A FIGHT%s right now (%s%s): not a chat, you react to what's happening to you%s", against, st.Started, hits, side)
	}
	if ago := time.Since(st.Ended); ago < combatMemory {
		return fmt.Sprintf("just out of a fight (%s%s, over %s): still shaken or fired up", st.Started, hits, agoText(ago))
	}
	return ""
}

// combatSkipsDialogue: no dialogue line for them now: a fighter, or (2.1.5) a companion while they or the
// player are fighting (what the player says to them gets a quick fight line instead).
func combatSkipsDialogue(id string) bool {
	if !C().CombatState {
		return false
	}
	if companionInFight(id) {
		return true
	}
	return combatActive(id) && !isCompanionID(id)
}

func isCompanionID(id string) bool {
	n := npcSnapshot(id)
	if n.Following || n.Guard {
		return true
	}
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(id); ok && (p.Follower || p.Guard) {
			return true
		}
	}
	return false
}

// companionInFight (2.1.5): a companion of the player's, and they or the player are fighting right now.
func companionInFight(id string) bool {
	if !isCompanionID(id) {
		return false
	}
	if combatActive(id) || combatActive("player") {
		return true
	}
	s := currentWorld()
	return s != nil && (s.Player.Combat || s.Player.Shooting)
}

// combatReact: a fighter's own reaction (the combat model, short), queued ahead of chatter. said: what the player
// just said to them, if that's what it answers.
func combatReact(s *Snapshot, p Ped, text, said string) { combatReactAs(s, p, text, said, false) }

// combatReactAs: first = the reaction to their fight starting (a follow-up needs a 4 s gap after anyone's
// reaction, a start 1.5 s; the player's words always get one).
func combatReactAs(s *Snapshot, p Ped, text, said string, first bool) {
	if s == nil || !C().CombatState || unconscious(p) || p.Prot || p.Conv || s.distToPlayer(p) > nearbyR() {
		return
	}
	comp := isCompanionID(p.ID)
	combatMu.Lock()
	if said == "" {
		gap := 4 * time.Second
		if first {
			gap = 1500 * time.Millisecond
		}
		if time.Since(combatReactT) < gap || (comp && (!first || time.Since(compReactT) < 30*time.Second)) {
			combatMu.Unlock()
			return // a big fight: not everyone at once; a companion shouts once when it starts, not on every change
		}
		if comp {
			compReactT = time.Now()
		}
	}
	combatReactT = time.Now()
	combatMu.Unlock()
	ev := "YOU are in a fight right now. " + text + " React to what's happening to YOU, in the moment (pain, rage, fear, a threat, a plea, whatever fits you): this is not a conversation. One short line, a few words."
	if comp {
		ev = "YOU are in a fight right now, at " + playerName() + "'s side. " + text + " One quick line in the moment (a warning, a shout, a curse), a few words: this is not a conversation."
	}
	if said != "" {
		ev = "YOU are in a fight right now (" + text + "). In the middle of it " + playerName() + " says to you: \"" + strings.TrimSpace(said) + "\". Answer at once, still in the fight: one short line, a few words, not a conversation."
	}
	id := p.ID
	go requestSpeak(P2Urgent, "combat-"+id, ev, 0, func(t *SpeechTurn) {
		if !claim(id) {
			return
		}
		defer release(id)
		w := currentWorld()
		if w == nil {
			return
		}
		q, ok := w.ped(id)
		if !ok || q.Dead || unconscious(q) {
			return
		}
		reactAs(w, q, ev, true)
	})
}

// combatStateText: what set their fight off (for a reaction to the player's words mid-fight).
func combatStateText(id string) string {
	combatMu.Lock()
	defer combatMu.Unlock()
	if st := combats[id]; st != nil {
		return st.Started
	}
	return "a fight"
}

// stripTriggerQuote: the player's words out of a trigger (`X says to you: "..."`), else the trigger as it is.
func stripTriggerQuote(trigger string) string {
	if i := strings.Index(trigger, "\""); i >= 0 {
		if j := strings.LastIndex(trigger, "\""); j > i {
			return trigger[i+1 : j]
		}
	}
	return trigger
}

// injuredNow (2.0.81): too hurt to be on their phone: downed or dying, more than half their health gone (the
// game's peds die at 100 of 200), or badly hurt in a fight that ended less than the combat memory ago. Someone
// not in the world right now (out of range) isn't judged hurt.
func injuredNow(n NPC) bool {
	if n.Deceased {
		return true
	}
	s := currentWorld()
	if s == nil || n.ID == "" {
		return false
	}
	p, ok := s.ped(n.ID)
	if !ok {
		return false
	}
	if p.Dead || p.Down || p.DS >= 4 || (p.HP > 0 && p.HP < 150) {
		return true
	}
	combatMu.Lock()
	defer combatMu.Unlock()
	if st := combats[n.ID]; st != nil && st.Hurt && (st.Active || time.Since(st.Ended) < combatMemory) {
		return true
	}
	return false
}
