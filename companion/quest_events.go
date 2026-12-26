package main

// (2.2.5) Quest events (on ViceNet's one event bus: triggers, mods and the API's event stream get them) and the
// quest decorators. Quest events aren't short-lived: they never go into NPCs' recent events by themselves, and
// quest_silently_declined never reaches anything an NPC is told.

import (
	"strings"
	"time"
)

func init() {
	m := time.Minute
	qf := []SchemaField{sf("questId", "string", "the quest"), sf("questType", "string", "its template or category"), sf("questTitle", "string", "its title"),
		sf("objectiveId", "string", "the step, where it's about one"), sf("previousState", "string", ""), sf("newState", "string", ""),
		sf("reason", "string", ""), sf("gameMinute", "number", "the game clock, in minutes"), sf("saveChain", "string", "the save chain")}
	for _, e := range [][2]string{
		{"quest_generated", "A quest was made (a draft, not offered yet)."},
		{"quest_offered", "Someone texted the player a job (waiting on Accept / Deny / Deny (Silent))."},
		{"quest_accepted", "The player accepted a job."},
		{"quest_declined", "The player said no to a job (explicit)."},
		{"quest_silently_declined", "The player declined without answering (internal: never told to NPCs)."},
		{"quest_withdrawn", "The giver withdrew an offer."},
		{"quest_started", "A quest began (its first step is live)."},
		{"quest_updated", "A quest changed."},
		{"quest_suspended", "A quest was put on hold."},
		{"quest_resumed", "A quest went on."},
		{"quest_completed", "The player finished a job."},
		{"quest_failed", "A job fell through."},
		{"quest_expired", "An offer ran out before the player answered."},
		{"quest_abandoned", "The player dropped a job."},
		{"quest_cancelled", "A quest was called off."},
		{"quest_objective_started", "A quest's step is live."},
		{"quest_objective_updated", "A quest's step changed."},
		{"quest_objective_completed", "A quest's step was done."},
		{"quest_objective_failed", "A quest's step failed."},
		{"quest_objective_skipped", "An optional step was skipped."},
		{"quest_reward_reserved", "A quest's reward was set aside."},
		{"quest_reward_pending", "A quest's reward is due."},
		{"quest_reward_paid", "A quest's reward was paid (BuckMe, ViceNet's ledger), once, by its transaction id."},
		{"quest_reward_failed", "A quest's reward couldn't be paid (still owed)."},
	} {
		schema(e[0], strings.ReplaceAll(strings.TrimPrefix(e[0], "quest_"), "_", " "), "(2.2.5) "+e[1], false, 10*m, "{{ text }}", qf...)
	}

	deco("Quests", "has_active_quest", "actor", "bool", "(2.2.5) The actor gave the player a job that's in progress.", "{% if has_active_quest(npc.UUID) %}", func(a []any) (any, error) {
		k := questActorKey(argStr(a, 0))
		for _, q := range allQuests() {
			if q.GiverKey == k && (q.Status == QInProgress || q.Status == QAccepted) {
				return true, nil
			}
		}
		return false, nil
	})
	deco("Quests", "has_pending_quest", "actor", "bool", "(2.2.5) The actor offered the player a job that hasn't been answered (as far as they know: a silent no still looks unanswered).", "", func(a []any) (any, error) {
		k := questActorKey(argStr(a, 0))
		for _, q := range allQuests() {
			if q.GiverKey == k && (q.Status == QPending || (q.Status == QDeclined && q.DecisionMode == "silent")) {
				return true, nil
			}
		}
		return false, nil
	})
	deco("Quests", "get_active_quests", "", "list", "(2.2.5) The player's jobs in progress: [{id, title, giver, objective}].", "", func(a []any) (any, error) {
		var out []any
		for _, q := range allQuests() {
			if q.Status == QInProgress {
				obj := ""
				if o := q.cur(); o != nil {
					obj = objWords(q, o)
				}
				out = append(out, map[string]any{"id": q.ID, "title": q.Title, "giver": q.GiverName, "objective": obj})
			}
		}
		return out, nil
	})
	deco("Quests", "get_quest_status", "questId", "string", "(2.2.5) A quest's status (a silent no reads \"pending\": nobody in the game knows).", "", func(a []any) (any, error) {
		q, ok := questCopy(argStr(a, 0))
		if !ok {
			return "", nil
		}
		if q.Status == QDeclined && q.DecisionMode == "silent" {
			return string(QPending), nil
		}
		return string(q.Status), nil
	})
}

func questActorKey(id string) string {
	if n, ok := apiPerson(actorID(id)); ok {
		return n.Key
	}
	if n, ok := apiPerson(id); ok {
		return n.Key
	}
	return ""
}

func questEventData(q Quest, prev, reason string) map[string]any {
	gm, _ := gameMinuteNow()
	d := map[string]any{"questId": q.ID, "questType": firstNonEmpty(q.TemplateID, q.Category), "questTitle": q.Title,
		"previousState": prev, "newState": string(q.Status), "reason": reason, "gameMinute": gm, "saveChain": C().SaveChain,
		// (2.2.58) continuity for mods
		"templateId": q.TemplateID, "category": q.Category, "parentQuestId": q.FollowUpOf, "giverId": q.GiverID}
	var ps []string
	for _, p := range q.Participants {
		ps = append(ps, p.ActorID)
	}
	d["participantIds"] = orEmptyStrs(ps)
	if q.WorldCtx != nil {
		d["propertyIds"], d["organizationIds"] = orEmptyStrs(q.WorldCtx.PropertyIDs), orEmptyStrs(q.WorldCtx.OrganizationIDs)
		if q.WorldCtx.Outcome != "" {
			d["outcome"] = q.WorldCtx.Outcome
		}
	}
	if _, has := d["outcome"]; !has {
		switch q.Status {
		case QCompleted, QFailed, QAbandoned, QExpired:
			d["outcome"] = string(q.Status)
		}
	}
	return d
}

// questEvent: a lifecycle event, from the giver, about the player.
func questEvent(kind string, q Quest, prev, reason string) {
	go worldQuestEvent(kind, q) // (2.2.56) a World Registry event's start and end
	go questContinuity(kind, q) // (2.2.58) its outcome, and what may come of it later
	txt := questEventText(kind, q, reason)
	emitEvent(kind, questEventData(q, prev, reason), q.GiverKey, "player", EmitOpts{Text: txt, Importance: 3, Source: "quests"})
	publish("quest", q.GiverName, txt, map[string]any{"quest": q.ID, "kind": kind})
	if C().QuestDebug {
		docWrite("quests", txt)
	}
}

// questEventPrivate: quest_silently_declined: on the bus for mods and the debugger, never as anything an NPC sees
// (not short-lived, no text that names the giver's view).
func questEventPrivate(kind string, q Quest) {
	emitEvent(kind, questEventData(q, string(QPending), "silent"), "", "", EmitOpts{Text: "A job offer was declined without an answer (" + q.ID + ")", Importance: 1, Source: "quests"})
	if C().QuestDebug {
		docWrite("quests", q.ID+": declined silently ("+q.Title+")")
	}
}

func questObjEvent(kind string, q Quest, o *QuestObjective, reason string) {
	d := questEventData(q, "", reason)
	if o != nil {
		d["objectiveId"] = o.ID
		d["newState"] = string(o.Status)
	}
	txt := questEventText(kind, q, reason)
	if o != nil {
		txt += ": " + objWords(q, o)
	}
	emitEvent(kind, d, q.GiverKey, "player", EmitOpts{Text: txt, Importance: 2, Source: "quests"})
	if C().QuestDebug {
		docWrite("quests", txt)
	}
}

func questEventText(kind string, q Quest, reason string) string {
	p, g := playerName(), q.GiverName
	t := q.Title
	switch kind {
	case "quest_generated":
		return "A job was drafted for " + g + ": " + t
	case "quest_offered":
		return g + " offered " + p + " a job: " + t
	case "quest_accepted":
		return p + " took the job " + g + " offered: " + t
	case "quest_declined":
		return p + " turned down " + g + "'s job: " + t
	case "quest_started":
		return "Job started: " + t
	case "quest_completed":
		return p + " finished " + g + "'s job: " + t
	case "quest_failed":
		return g + "'s job fell through (" + reason + "): " + t
	case "quest_expired":
		return g + "'s job offer ran out: " + t
	case "quest_abandoned":
		return p + " dropped " + g + "'s job: " + t
	case "quest_cancelled":
		return "Job called off: " + t
	case "quest_reward_paid":
		return g + " paid " + p + " for the job: " + t
	case "quest_reward_failed":
		return g + " couldn't pay " + p + " for the job (" + reason + "): " + t
	}
	return strings.ReplaceAll(kind, "_", " ") + ": " + t
}
