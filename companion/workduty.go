package main

// (2.2.10) On duty, the job is who they are: what they wear, how they talk to the player and to each other,
// what they do and the jobs they ask for all come from the role and the description the player gave it.
//
//   - Their work outfit: they know what it is (the pieces, by name) and that it's the uniform for the job, so they
//     never remark on it like it's something random everyone's wearing.
//   - Who around them is in a work outfit: the player's people within 30 m, by name, role and place, so a
//     coworker's uniform is never news either. Nobody's "dressed revealingly" for wearing the job's outfit at work.
//   - How the job shapes everything while on duty, said plainly in their prompt.

import (
	"fmt"
	"math/rand"
	"strings"
)

// workOutfitPieces: the names of the pieces of an employee's work outfit ("" when it has none set).
func workOutfitPieces(e Employee) []string {
	var pieces []string
	switch {
	case e.Outfit == "custom":
		pieces = e.Pieces
	case e.Outfit == "role":
		if r, ok := staffRoleOf(e.Role); ok { // (2.2.41) the uniform for their own sex: what they're really given
			n := npcSnapshot(e.Key)
			male := n.Male
			if w := currentWorld(); w != nil {
				if p, have := w.ped(n.ID); have {
					male = p.Male
				}
			}
			pieces = rolePiecesFor(r, male)
		}
	case strings.HasPrefix(e.Outfit, "like:"):
		return []string{"an outfit like " + npcName(strings.TrimPrefix(e.Outfit, "like:")) + "'s"}
	}
	var out []string
	for _, p := range pieces {
		id := strings.ToUpper(p)
		if len(id) == 16 {
			id = id[8:]
		}
		if nm := clothingName(id); nm != "" {
			out = append(out, nm)
		}
	}
	return out
}

// inWorkOutfit: an employee on duty with a work outfit set (they're in it at work).
func inWorkOutfit(e Employee, s *Snapshot) bool {
	if e.Status != "active" || e.Outfit == "" || e.Outfit == "none" {
		return false
	}
	// (2.2.11) on the clock, or still in the uniform ViceNet put on this body (off the clock with you, say: Dulce,
	// in the role's bikini, was "out dressed revealingly" to everyone around)
	staffMu.Lock()
	dressed := staffDressed[e.Key]
	staffMu.Unlock()
	return e.onDuty(s) || dressed
}

// onDutyNote: for an on-duty employee's own prompt.
func onDutyNote(n NPC) []string {
	e, ok := employeeByKey(n.Key)
	s := currentWorld()
	if !ok || e.Status != "active" || s == nil || !e.onDuty(s) {
		return nil
	}
	desc := ""
	if e.Desc != "" {
		desc = " The job, as " + playerName() + " put it: " + e.Desc + "."
	}
	out := []string{fmt.Sprintf("[ON DUTY] You're at work right now: %s at %s.%s That shapes everything while you're on the clock: what you do (you do the work, the way that job is done), how you talk to %s (he's your boss: talk to him the way someone in your role talks to the owner, about the work first), what you ask him for (things about the job and the place), and how you talk with your coworkers (the work, the place, the customers, the shift: like people working together, not strangers hanging out). Off-topic chat is fine in passing, but the job comes first.", firstNonEmpty(e.Role, "staff"), e.WorkName, desc, playerName())}
	staffMu.Lock()
	dressed := staffDressed[e.Key]
	staffMu.Unlock()
	if p := workOutfitPieces(e); len(p) > 0 && inWorkOutfit(e, s) && dressed { // (2.2.41) only once it's really on
		out = append(out, fmt.Sprintf("You're wearing your work outfit: %s. It's the uniform for your job here: you know you have it on and why, so you never remark on it like it's a surprise or something random.", strings.Join(p, ", ")))
	}
	if w := workOutfitsAround(n, s); w != "" {
		out = append(out, w)
	}
	return out
}

// workOutfitsAround: the player's people within 30 m in their work outfits (for anyone's prompt).
func workOutfitsAround(n NPC, s *Snapshot) string {
	if s == nil {
		return ""
	}
	me, ok := s.ped(n.ID)
	if !ok {
		return ""
	}
	var who []string
	for _, e := range activeEmployees() {
		if e.Key == n.Key || !inWorkOutfit(e, s) {
			continue
		}
		o := npcSnapshot(e.Key)
		if o.ID == "" {
			continue
		}
		if p, ok := s.ped(o.ID); ok && pedDist(me, p) <= 30 {
			who = append(who, fmt.Sprintf("%s (%s at %s)", e.Name, firstNonEmpty(e.Role, "staff"), e.WorkName))
		}
	}
	if len(who) == 0 {
		return ""
	}
	return "In their work outfits, on the job for " + playerName() + ": " + strings.Join(who, ", ") + ". That's their uniform for the job: nothing to remark on."
}

// workOutfitNoteFor: "; in their work outfit (role at place)" for an on-duty employee, else "".
func workOutfitNoteFor(id string) string {
	key := npcKeyFor(id)
	if key == "" {
		return ""
	}
	e, ok := employeeByKey(key)
	if !ok || !inWorkOutfit(e, currentWorld()) {
		return ""
	}
	return "; in their work outfit (" + firstNonEmpty(e.Role, "staff") + " at " + e.WorkName + ")"
}

// workTalkTopic (2.2.11): what two coworkers on shift talk about. Most of the time it's the work (the place, the
// customers, the shift, the boss, what needs doing); when one is the manager, they act like it: check on the
// other, hand out a task, fix a problem, keep standards. "" (the usual scene) the rest of the time.
func workTalkTopic(a, b NPC, s *Snapshot) string {
	ea, oka := employeeByKey(a.Key)
	eb, okb := employeeByKey(b.Key)
	if !oka || !okb || !strings.EqualFold(ea.WorkName, eb.WorkName) || !ea.onDuty(s) || !eb.onDuty(s) {
		return ""
	}
	if isCompanionNPC(a) || isCompanionNPC(b) || rand.Float64() > 0.75 {
		return ""
	}
	place := ea.WorkName
	if info := placeInfo(place); info != "" {
		place += " (" + truncate(info, 200) + ")"
	}
	m, hasM := placeManager(ea.WorkName)
	if hasM && (m.Key == a.Key || m.Key == b.Key) {
		boss, crew := ea, eb
		if m.Key == b.Key {
			boss, crew = eb, ea
		}
		jobs := []string{"checks how " + crew.Name + "'s shift is going and what they need",
			"gives " + crew.Name + " a task that needs doing right now, fitting their role (" + crew.Role + ")",
			"goes over something that went wrong or could go better, firmly but fairly",
			"keeps the standards up: how customers are treated, how the place looks, being on time",
			"talks through today's plan: who covers what, what's coming up"}
		t := fmt.Sprintf("Work, on shift at %s: %s, the manager, takes the role seriously and %s.", place, boss.Name, jobs[rand.Intn(len(jobs))])
		if boss.ManagerNotes != "" {
			t += " How they manage: " + truncate(boss.ManagerNotes, 200)
		}
		return t
	}
	topics := []string{"a customer from earlier", "how the shift is going and what still needs doing", "the boss and how the place is run",
		"something at work that annoys them", "how business has been lately", "who covers what today", "a tip, a regular or a problem at the place"}
	return fmt.Sprintf("Work, on shift at %s: %s (%s) and %s (%s) talk about %s, staying in their roles.", place, a.Name, ea.Role, b.Name, eb.Role, topics[rand.Intn(len(topics))])
}
