package main

// (2.2.58) A job written for World Registry records must use them: the bound person is in a step (not someone
// made up for the part), and its category, template, records and parent are kept on the quest.

import (
	"fmt"
	"strings"
)

// boundVN: the ViceNet ID a bound actor is now (a registry actor resolved to a character), or the ID itself.
func boundVN(id string) []string {
	out := []string{id}
	worldEnsure()
	wrMu.Lock()
	defer wrMu.Unlock()
	if a := wr.Actors[id]; a != nil && a.ResolvedVN != "" {
		out = append(out, a.ResolvedVN)
	}
	return out
}

// questActorSet: every person a job names (steps, participants, locations), as written.
func questActorSet(q *Quest) map[string]bool {
	m := map[string]bool{}
	questActorRefs(q, func(get func() any, _ func(any)) {
		switch t := get().(type) {
		case string:
			if t != "" {
				m[t] = true
			}
		case []any:
			for _, x := range t {
				if s, ok := x.(string); ok && s != "" {
					m[s] = true
				}
			}
		case []string:
			for _, s := range t {
				m[s] = true
			}
		}
	})
	return m
}

// checkBound: the job uses its bound people. Properties and organizations are context (a property is a place
// in PLACES only when the game knows it), so only people are required. Branch steps count.
func (sh *intelShape) checkBound(q *Quest) error {
	if sh == nil || q == nil {
		return nil
	}
	if sh.AgreedPrice > 0 { // the agreed sale: paid to the bound seller, exactly the agreed amount
		found := false
		for _, o := range q.Objectives {
			if o.Type == "TransferMoney" {
				found = true
				if int(pNum(o, "amount", 0)) != sh.AgreedPrice {
					return fmt.Errorf("the TransferMoney amount must be exactly the agreed price, %d", sh.AgreedPrice)
				}
				if len(sh.BoundActorIDs) > 0 {
					ok := false
					for _, x := range boundVN(sh.BoundActorIDs[0]) {
						if a := pStr(o, "actorId"); a == x || a == "rec:"+x {
							ok = true
						}
					}
					if !ok {
						return fmt.Errorf("the money goes to the seller (actorId of the person it's about)")
					}
				}
			}
		}
		if !found {
			return fmt.Errorf("the sale needs its TransferMoney step")
		}
	}
	if len(sh.BoundActorIDs) == 0 {
		return nil
	}
	have := questActorSet(q)
	have[q.GiverID] = true
	for _, id := range sh.BoundActorIDs {
		ok := false
		for _, x := range boundVN(id) {
			if have[x] || have["rec:"+x] {
				ok = true
			}
		}
		if !ok {
			name := id
			if v, ok2 := actorView(id); ok2 {
				name = v.Name
			}
			ref := "rec:" + id
			if v, ok2 := actorView(id); ok2 && v.VN != "" {
				ref = v.VN
			}
			return fmt.Errorf("the job is about %s: put exactly them in a step (actorId %s), never someone else for that part", name, ref)
		}
	}
	return nil
}

// stamp: the template, records and parent go on the quest before it's created (so they're saved before it can
// start, and its events carry them).
func (sh *intelShape) stamp(q *Quest) {
	if sh == nil || q == nil {
		return
	}
	if sh.TemplateID != "" {
		q.TemplateID = sh.TemplateID
	}
	if sh.ParentQuestID != "" && q.FollowUpOf == "" {
		q.FollowUpOf = sh.ParentQuestID
	}
	cat := ""
	if sh.WorldContext != nil {
		cat = sh.WorldContext.Category
	}
	if cat == "" && len(sh.BoundActorIDs)+len(sh.BoundPropertyIDs)+len(sh.BoundOrganizationIDs) == 0 {
		return
	}
	w := &QuestWorldCtx{Category: cat, PropertyIDs: uniqStrings(sh.BoundPropertyIDs), OrganizationIDs: uniqStrings(sh.BoundOrganizationIDs)}
	for _, id := range sh.BoundActorIDs {
		l := boundVN(id)
		w.ActorIDs = append(w.ActorIDs, l[len(l)-1])
	}
	w.ActorIDs = uniqStrings(w.ActorIDs)
	if q.Category == "" && cat != "" {
		q.Category = cat
	}
	q.WorldCtx = w
}

// bindRecords (2.2.58): the Mission Maker's optional records: checked (a living person on record, a property and
// organization that exist), then given to IntelEngine and required of the job.
func bindRecords(sh *intelShape, actor, prop, org string) error {
	wc := sh.WorldContext
	if wc == nil {
		wc = &worldCtx{TemplateID: sh.TemplateID}
	}
	var hint []string
	if actor != "" {
		v, ok := actorView(actor)
		if !ok || v.Dead {
			return fmt.Errorf("%s isn't a living person on record", actor)
		}
		ref := "rec:" + actor
		if v.VN != "" {
			ref = v.VN
		}
		sh.BoundActorIDs = append(sh.BoundActorIDs, actor)
		wc.TargetActorID = actor
		hint = append(hint, "The person it's about: "+v.Name+" ("+ref+"): use exactly them.")
	}
	if prop != "" {
		p, ok := propertyByID(prop)
		if !ok {
			return fmt.Errorf("no property %s", prop)
		}
		sh.BoundPropertyIDs = append(sh.BoundPropertyIDs, prop)
		wc.PropertyID, wc.Category = prop, firstNonEmpty(wc.Category, "property")
		s := "The property: " + p.Name + " (" + p.ID + ")"
		if p.Place != "" {
			s += ", at the place \"" + p.Place + "\""
		}
		hint = append(hint, s+".")
	}
	if org != "" {
		worldEnsure()
		wrMu.Lock()
		var o WROrg
		ok := effectiveLocked("organization", org, &o)
		wrMu.Unlock()
		if !ok {
			return fmt.Errorf("no organization %s", org)
		}
		sh.BoundOrganizationIDs = append(sh.BoundOrganizationIDs, org)
		wc.OrganizationID, wc.Category = org, firstNonEmpty(wc.Category, "organization")
		hint = append(hint, "The organization: "+o.Name+" ("+o.ID+").")
	}
	sh.WorldContext = wc
	sh.Hint = strings.TrimSpace(sh.Hint + " " + strings.Join(hint, " "))
	return nil
}
