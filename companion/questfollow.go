package main

// (2.2.58) Quest continuity: what comes of a finished job. When a meaningful job is over its outcome is written on
// it, and now and then (Settings: quest_followup_chance, 25%) it becomes eligible for a related opportunity later:
// the same IntelEngine scheduler offers it at its next turn (no extra call to decide that, no second story engine).
// A failed job never leads to a positive follow-up. One follow-up per job, keyed by the job's ID and saved with the
// World Registry, so a reload never offers it twice. A viewing the player was interested in leads to the purchase
// (at the asking price it named); the purchase changes the building's owner only when the payment really went
// through (quest_txn), once.

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// WRFollowUp: an opportunity a finished job made eligible.
type WRFollowUp struct {
	ParentID  string         `json:"parentQuestId"`
	GiverKey  string         `json:"giverKey"`
	Template  string         `json:"templateId"`
	TargetID  string         `json:"targetActorId,omitempty"`
	Category  string         `json:"category,omitempty"`
	Agreement *QuestWorldCtx `json:"agreement,omitempty"`
	Status    string         `json:"status"` // eligible, offered, dropped, none
	QuestID   string         `json:"questId,omitempty"`
	Tries     int            `json:"tries,omitempty"`
	Why       string         `json:"why,omitempty"`
	At        string         `json:"at"`
}

// followUpTemplate: what a job of this template leads to (a world template), or "" (a follow-up with the person).
var followUpTemplate = map[string]string{
	"property_investor_intro": "property_portfolio_tour", "property_viewing": "commercial_property_viewing", "investor_meeting": "property_portfolio_tour",
	"business_associate_intro": "corporate_executive_intro", "corporate_executive_intro": "executive_transport",
	"crew_leader_intro": "organization_private_meeting", "organization_member_intro": "organization_private_meeting",
	"political_networking": "political_reception_invitation", "official_social_event": "political_reception_invitation",
}

// questMeaningful: a job that really happened (not a greeting, not one nobody took on).
func questMeaningful(q Quest) bool {
	if q.Status != QCompleted {
		return false
	}
	done := 0
	for _, o := range q.Objectives {
		if o.Status == ObjCompleted {
			done++
		}
	}
	if q.Hangout != nil {
		return done >= 1
	}
	return done >= 2
}

// questContinuity: a job ended: its outcome, and what (if anything) comes of it.
func questContinuity(kind string, q Quest) {
	switch kind {
	case "quest_completed", "quest_failed", "quest_abandoned", "quest_expired":
	default:
		return
	}
	outcome := map[string]string{"quest_completed": "completed", "quest_failed": "failed", "quest_abandoned": "abandoned", "quest_expired": "expired"}[kind]
	chosen := ""
	for _, o := range q.Objectives {
		if o.Type == "MakeDecision" {
			if c := pStr(o, "chosen"); c != "" {
				chosen = c
			}
		}
	}
	questMu.Lock()
	if x := questByID[q.ID]; x != nil {
		if x.WorldCtx == nil {
			x.WorldCtx = &QuestWorldCtx{Category: x.Category}
		}
		x.WorldCtx.Outcome = outcome
		if chosen != "" {
			x.WorldCtx.Outcome += " (decided: " + chosen + ")"
		}
		saveQuestsLocked()
		q = copyQuest(x)
	}
	questMu.Unlock()
	// the purchase: the building is the player's only after the verified payment
	if q.TemplateID == "commercial_property_purchase" && kind == "quest_completed" {
		completePurchase(q)
	}
	if strings.HasPrefix(q.Source, "business") { // business visits have their own follow-ups (bizfollow.go)
		return
	}
	worldEnsure()
	wrMu.Lock()
	_, had := wr.FollowUps[q.ID]
	wrMu.Unlock()
	if had {
		return
	}
	f := &WRFollowUp{ParentID: q.ID, GiverKey: q.GiverKey, Category: q.Category, At: wrNow(), Status: "none"}
	switch {
	case kind != "quest_completed":
		f.Why = "the job " + outcome + ": no positive follow-up"
	case q.TemplateID == "commercial_property_viewing" && strings.HasPrefix(strings.ToLower(chosen), "interested") && q.WorldCtx != nil && len(q.WorldCtx.PropertyIDs) > 0:
		// the player said yes at the asking price: the sale is the next meeting, always
		price := q.WorldCtx.AgreedPrice
		if price <= 0 {
			if p, ok := propertyByID(q.WorldCtx.PropertyIDs[0]); ok {
				price = askingPrice(p)
			}
		}
		f.Template, f.Status = "commercial_property_purchase", "eligible"
		f.Agreement = &QuestWorldCtx{Category: "property", PropertyIDs: q.WorldCtx.PropertyIDs[:1], ActorIDs: q.WorldCtx.ActorIDs, AgreedPrice: price,
			Agreement: fmt.Sprintf("buy %s for $%d", q.WorldCtx.PropertyIDs[0], price), AgreedUntil: time.Now().Add(agreementLife).Format(time.RFC3339)}
		f.Why = "the player was interested at the asking price"
	case !questMeaningful(q):
		f.Why = "not a meaningful job (nothing much happened in it)"
	case int(seeded(q.ID, "followup")%100) >= followUpChance():
		f.Why = "no follow-up this time (the roll)"
	default:
		f.Status = "eligible"
		f.Template = followUpTemplate[q.TemplateID]
		if f.Template == "" {
			f.Template = "previous_contact_followup"
		}
		if q.WorldCtx != nil && len(q.WorldCtx.ActorIDs) > 0 {
			f.TargetID = q.WorldCtx.ActorIDs[0]
		}
		if f.TargetID == "" {
			for p := range questActorSet(&q) {
				if strings.HasPrefix(p, "vn-") && p != q.GiverID && (f.TargetID == "" || p < f.TargetID) {
					f.TargetID = p
				}
			}
		}
		if f.TargetID == "" && f.Template == "previous_contact_followup" {
			f.Status, f.Why = "none", "nobody else was in it to follow up with"
		}
	}
	wrMu.Lock()
	if _, had := wr.FollowUps[q.ID]; !had {
		wr.FollowUps[q.ID] = f
		saveWorldLocked()
	}
	wrMu.Unlock()
	if f.Status == "eligible" {
		docWrite("quests", fmt.Sprintf("%s (%s): a follow-up is eligible later: %s (%s)", q.ID, q.Title, f.Template, f.Why))
	}
}

// agreementLife: how long an agreed sale stays open (real time); after that it can't be closed.
const agreementLife = 7 * 24 * time.Hour

// agreementExpired: an agreement past its date (none set: not expired).
func agreementExpired(a *QuestWorldCtx) bool {
	if a == nil || a.AgreedUntil == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, a.AgreedUntil)
	return err == nil && time.Now().After(t)
}

func followUpChance() int {
	c := C().QuestFollowUpChance
	if c < 0 {
		return 0
	}
	if c > 100 {
		return 100
	}
	return c
}

// runDueFollowUp: the scheduler's turn goes to an eligible follow-up first (one whose giver has nothing going
// with the player). Returns the new quest, if one was offered.
func runDueFollowUp() (string, bool) {
	worldEnsure()
	busy := giversWithOpenJob()
	wrMu.Lock()
	var pick *WRFollowUp
	for _, id := range sortedFollowUpIDsLocked() {
		f := wr.FollowUps[id]
		if f.Status == "eligible" && agreementExpired(f.Agreement) {
			f.Status, f.Why = "dropped", "the agreement expired"
			saveWorldLocked()
			continue
		}
		if f.Status != "eligible" || busy[f.GiverKey] {
			continue
		}
		pick = f
		break
	}
	var c WRFollowUp
	if pick != nil {
		pick.Tries++
		c = *pick
		saveWorldLocked()
	}
	wrMu.Unlock()
	if pick == nil {
		return "", false
	}
	o := worldEventOpts{Template: c.Template, GiverKey: c.GiverKey, TargetID: c.TargetID, ParentQuestID: c.ParentID, Agreement: c.Agreement}
	if c.Template == "commercial_property_purchase" {
		o.TargetID = ""
		if c.Agreement != nil && len(c.Agreement.ActorIDs) > 0 {
			o.GiverKey = "" // the seller is the one met; the giver is whoever introduced them (they may be the seller)
			if n, ok := personaByKey(c.GiverKey); ok && isIntelGiver(n) {
				o.GiverKey = c.GiverKey
			}
		}
	}
	id, err := runWorldEventOpts(o)
	wrMu.Lock()
	if f := wr.FollowUps[c.ParentID]; f != nil {
		if err == nil {
			f.Status, f.QuestID = "offered", id
		} else {
			f.Why = err.Error()
			if f.Tries >= 3 {
				f.Status = "dropped"
			}
		}
		saveWorldLocked()
	}
	wrMu.Unlock()
	if err != nil {
		docWrite("quests", "follow-up of "+c.ParentID+": not now ("+err.Error()+")")
		return "", false
	}
	questMu.Lock()
	if p := questByID[c.ParentID]; p != nil {
		p.FollowUpID = id
		saveQuestsLocked()
	}
	questMu.Unlock()
	return id, true
}

func sortedFollowUpIDsLocked() []string {
	ids := make([]string, 0, len(wr.FollowUps))
	for id := range wr.FollowUps {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// completePurchase: the building changes hands only if the agreed amount was really paid to the seller in this
// job (its TransferMoney transaction completed), the seller still owns it, and it isn't the player's already.
// Idempotent: a second call does nothing.
func completePurchase(q Quest) {
	if q.WorldCtx == nil || len(q.WorldCtx.PropertyIDs) == 0 {
		return
	}
	if agreementExpired(q.WorldCtx) {
		docWrite("world", "purchase "+q.ID+": the agreement expired: nothing changes hands")
		return
	}
	pid := q.WorldCtx.PropertyIDs[0]
	p, ok := propertyByID(pid)
	if !ok {
		return
	}
	if p.OwnerID == "player" {
		return
	}
	// the owner now (after any mod or dashboard change) must still be the seller it was agreed with
	worldEnsure()
	wrMu.Lock()
	speaker := p.OwnerID
	if o := wr.Orgs[speaker]; o != nil {
		var eo WROrg
		effectiveLocked("organization", speaker, &eo)
		speaker = eo.LeaderID
	}
	wrMu.Unlock()
	stillSeller := false
	for _, a := range q.WorldCtx.ActorIDs {
		if sameActor(a, speaker) {
			stillSeller = true
		}
	}
	if !stillSeller {
		docWrite("world", "purchase "+q.ID+": "+p.Name+"'s owner changed since the sale was agreed: it doesn't change hands")
		return
	}
	paid := false
	for _, o := range q.Objectives {
		if o.Type != "TransferMoney" {
			continue
		}
		t, ok := questTxnOn(&q, o.ID)
		if ok && t.Kind == "money" && txnDone(t.Status) && (q.WorldCtx.AgreedPrice <= 0 || t.Amount >= q.WorldCtx.AgreedPrice) {
			for _, a := range q.WorldCtx.ActorIDs {
				if sameActor(a, t.RecipientID) {
					paid = true
				}
			}
		}
	}
	if !paid {
		docWrite("world", "purchase "+q.ID+": no verified payment of the agreed price to the seller: "+p.Name+" doesn't change hands")
		return
	}
	if err := confirmPlayerOwnership(pid, "purchase:"+q.ID); err != nil {
		docWrite("world", "purchase "+q.ID+": "+err.Error())
		return
	}
	docWrite("world", fmt.Sprintf("purchase %s: %s is now %s's (paid $%d)", q.ID, p.Name, playerName(), q.WorldCtx.AgreedPrice))
	if v, ok := actorView(speaker); ok && v.VN != "" { // one memory, for the seller (the money has its own records)
		if n, ok := personaByID(v.VN); ok {
			addMemory(n.Key, fmt.Sprintf("You sold %s to %s for $%d.", p.Name, playerName(), q.WorldCtx.AgreedPrice))
		}
	}
}
