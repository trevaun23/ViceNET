package main

// (2.2.41) Hangouts: recreational and social outings as quests (category "hangout"), on the existing quest
// framework: the same objectives, validation, tracking, phone offers (Accept / Deny / Deny (Silent)), presence (the
// people in a step are brought where the step says) and tag-along (people with you for the outing, then back to
// their own lives).
//
//   - Planning: PlanHangout is the companion's (or friend's) proposal, said in their own words in the same reply
//     (no extra AI call to classify the ask). It's kept as a plan. "Sounds good, let's do it" (or CreateHangoutQuest)
//     turns the latest plan into a quest; an ask that already says go ("plan something fun and let's go") starts it
//     at once. One IntelEngine call writes the quest (places, people, steps, durations, optional developments,
//     reward tier), in the background: the reply to you never waits for it.
//   - Steps: up to five (fewer when that's all the outing needs). Hangout steps: CollectParticipants (several
//     people, one step), MeetGroup, SpendTimeTogether (time that counts only while you, and enough of them, are
//     there; a short absence pauses it, nothing resets), PurchaseRefreshments (a real purchase there, from the
//     game), DropOffParticipants (everyone taken home, one step); and the usual GoToLocation, VisitLocation,
//     MeetNPC, SpeakToNPC, IntroduceNPCs, RemainInArea, TransportNPC.
//   - No money: a hangout never pays out. The rewards are relationship (the ledger, once per quest and person,
//     only for people who were really there; the outing's tier: short, outing, extended, celebration), needs
//     (a meal lowers hunger, drinks thirst, a bar the need for company...) and one shared experience at the end.
//     While someone is on a hangout, the activity system doesn't reward or remember the same drinks again.
//   - Optional developments come in the same plan, each with when it can happen (after a step, rain, during a
//     step) and what it adds or replaces; they're offered by the organiser when that comes up (never more than
//     five steps in all), and can be turned down. No robberies, ambushes or paid jobs.
//   - Friends text invitations now and then (more often the closer they are; never strangers; partners ask for
//     dates), through the phone's mission controls.
//   - Cancelling is natural: no hostility for saying no; a partial outing gives a little for the time really
//     spent; walking out on invitations you accepted, again and again, costs some trust.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// HangoutInfo: what makes a quest a hangout (saved with it).
type HangoutInfo struct {
	PlanID       string            `json:"planId,omitempty"`
	Organizer    string            `json:"organizer"` // key
	Initiator    string            `json:"initiator"` // player | npc
	Participants []string          `json:"participants"`
	Tier         string            `json:"tier"` // short | outing | extended | celebration
	Activity     string            `json:"activity,omitempty"`
	Surprises    []HangoutSurprise `json:"surprises,omitempty"`
	Present      map[string]int    `json:"present,omitempty"`  // key -> game minutes really spent with the player
	With         []string          `json:"with,omitempty"`     // keys collected and with the player now
	Rewarded     map[string]string `json:"rewarded,omitempty"` // key -> what they got (shown after)
	Ended        string            `json:"ended,omitempty"`
	Names        map[string]string `json:"names,omitempty"`  // key -> name (the dashboard)
	Joined       []string          `json:"joined,omitempty"` // (2.2.46) keys who became your companions for it (let go when it ends)
}

// HangoutSurprise: an optional development, planned up front, used only when its moment comes.
type HangoutSurprise struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // friend_joins | refreshments | weather_change | continue_elsewhere | introduce | scenic_detour | celebrate
	When      string          `json:"when"` // after:<objective id> | during:<objective id> | rain
	Line      string          `json:"line"` // what the organiser says to suggest it
	Objective *QuestObjective `json:"objective,omitempty"`
	Replaces  string          `json:"replaces,omitempty"`
	Offered   bool            `json:"offered,omitempty"`
	Taken     bool            `json:"taken,omitempty"`
	Declined  bool            `json:"declined,omitempty"`
}

type hangoutPlan struct {
	ID           string
	Organizer    string // key
	Name         string
	Text         string // what they proposed, in their words
	Activity     string
	Participants []string
	Prefs        string
	Created      time.Time
	Status       string // proposed | planning | active | cancelled | failed
	QuestID      string
	Why          string
	Phone        bool   // (2.2.41) planned by text (or from the dashboard): they aren't together
	When         string // the time they named, if any
	Template     string // (2.2.41) a hangout template's id
	PreAgreed    bool   // the player said yes before it was written
	PropertyID   string // (2.2.58) the registered property agreed as the venue
	HostKey      string // (2.2.58) whose place / gathering it is
}

var (
	hgMu    sync.Mutex
	hgPlans = map[string]*hangoutPlan{}
	hgSeq   int
	hgLast  = map[string]time.Time{} // organiser key -> their last invitation
	hgNext  time.Time
)

var (
	// the player asking for an outing (makes the planning action count as asked for)
	hangoutAskRe = regexp.MustCompile(`(?i)\b(plan something|something (fun|relaxing) to do|what (do|should) (you|we) (want to )?do( today| tonight)?|let'?s go (somewhere|out)|let'?s do something|i'?m bored|night out|get the crew together|go (drinking|for (a )?drinks?)|spend the day|hang ?out|any friends we can|surprise me|let'?s (grab|get) (food|lunch|dinner|a drink|coffee))\b`)
	// the ask already says go
	hangoutGoRe = regexp.MustCompile(`(?i)\b(and )?(let'?s go|let'?s do it|we'?re going|go now|right now)\b`)
	// agreeing to a plan
	hangoutYesRe = regexp.MustCompile(`(?i)\b(sounds (good|great|fun|like a plan)|let'?s do (it|that|this)|i'?m in|count me in|let'?s go|deal|sure,? (let'?s|why not)|ok(ay)?,? let'?s|perfect|i'?m down|why not|(let'?s )?make it (a|an) (hangout|outing|plan|thing)|it'?s a (plan|date)|go for it|works for me|let'?s make it happen)\b`)
	hangoutNoRe  = regexp.MustCompile(`(?i)\b(not (today|now|tonight)|maybe (later|another time)|i'?ll pass|rain check|can'?t (today|tonight)|let'?s not|never ?mind|forget (it|that))\b`)
)

// ---------------------------------------------------------------- plans

func newHangoutPlan(org NPC, text, activity, prefs string, people []string) *hangoutPlan {
	hgMu.Lock()
	defer hgMu.Unlock()
	hgSeq++
	p := &hangoutPlan{ID: fmt.Sprintf("hg-%d-%d", time.Now().Unix()%100000, hgSeq), Organizer: org.Key, Name: org.Name, Text: text,
		Activity: activity, Prefs: prefs, Participants: people, Created: time.Now(), Status: "proposed"}
	// one proposal at a time per organiser: a new one replaces the last one still only proposed
	for _, x := range hgPlans {
		if x.Organizer == org.Key && x.Status == "proposed" {
			x.Status = "cancelled"
			x.Why = "replaced by a new idea"
		}
	}
	hgPlans[p.ID] = p
	return p
}

// latestPlan: the organiser's newest plan still proposed (30 minutes).
func latestPlan(orgKey string) *hangoutPlan {
	hgMu.Lock()
	defer hgMu.Unlock()
	var best *hangoutPlan
	for _, x := range hgPlans {
		if x.Organizer == orgKey && x.Status == "proposed" && time.Since(x.Created) < 30*time.Minute && (best == nil || x.Created.After(best.Created)) {
			best = x
		}
	}
	return best
}

// activeHangoutOf: the in-progress hangout quest this person is in (organiser or participant).
func activeHangoutOf(key string) (Quest, bool) {
	if key == "" {
		return Quest{}, false
	}
	questMu.Lock()
	defer questMu.Unlock()
	for _, q := range questsSortedLocked() {
		if q.Hangout == nil || (q.Status != QInProgress && q.Status != QAccepted) {
			continue
		}
		if q.Hangout.Organizer == key || indexOf(q.Hangout.Participants, key) >= 0 {
			return copyQuest(q), true
		}
	}
	return Quest{}, false
}

// hangoutBrings (2.2.44): a hangout step whose people are brought to its place (meeting up, time together,
// buying food there). Not picking them up (they're where they are) or taking them home.
func hangoutBrings(q Quest, o *QuestObjective) bool {
	if q.Hangout == nil {
		return false
	}
	switch o.Type {
	case "MeetGroup", "SpendTimeTogether", "PurchaseRefreshments":
		return true
	}
	return false
}

// hangoutCovers: an activity with them is part of a hangout (its rewards and memory come from the hangout, once).
func hangoutCovers(id string) bool {
	_, ok := activeHangoutOf(relKey(id))
	return ok
}

// ---------------------------------------------------------------- quest creation (one IntelEngine call)

func hangoutTierFor(objectives int, places int, celebrate bool) string {
	switch {
	case celebrate:
		return "celebration"
	case objectives >= 4 || places >= 3:
		return "extended"
	case objectives >= 2:
		return "outing"
	}
	return "short"
}

const hangoutObjTypes = "CollectParticipants, MeetGroup, GoToLocation, VisitLocation, SpendTimeTogether, PurchaseRefreshments, IntroduceNPCs, MeetNPC, SpeakToNPC, RemainInArea, TransportNPC, DropOffParticipants"

// hangoutExtra (2.2.41): planned apart (by text or from the dashboard), and a template's shape.
func hangoutExtra(g NPC, p *hangoutPlan) string {
	var b strings.Builder
	b.WriteString(hangoutPlacesText(g, p)) // (2.2.42) the places that fit what they said, where they said
	if p.Phone {
		fmt.Fprintf(&b, "- %s and %s are NOT together now (it was planned by text). The FIRST step brings them together: either MeetGroup at the meeting place with %s's own id (%s) in participantIds (plus anyone coming), or CollectParticipants where %s is (their id in participantIds) when %s is picking them up. Every later step that needs them lists them too.\n", g.Name, playerName(), g.Name, g.VNID, g.Name, playerName())
		if p.When != "" {
			fmt.Fprintf(&b, "- They said when: %q. Put that time in the first step's description (\"Meet them there around that time\").\n", p.When)
		}
	}
	if t, ok := hangoutTemplateByID(p.Template); ok {
		fmt.Fprintf(&b, "- SHAPE (a template, %q): exactly these steps, in this order: %s. What it's about: %s\n", t.Name, strings.Join(t.Steps, ", "), t.Seed)
	}
	b.WriteString(hangoutWorldText(g, p)) // (2.2.58) their real people and venues
	return b.String()
}

// hangoutPrompt: the giver's circle, places and the hangout rules (on top of the job prompt's people and places).
func hangoutPrompt(g NPC, p *hangoutPlan) string {
	var b strings.Builder
	b.WriteString(intelQuestPrompt(g))
	s := currentWorld()
	tod, wx := "", ""
	if s != nil {
		tod = fmt.Sprintf("%02d:%02d", s.Clock.H, s.Clock.M)
		w, rain := weatherNow(s)
		wx = w
		if rain {
			wx += " (raining)"
		}
	}
	ndText := ""
	ndMu.Lock()
	if nd := ndByKey[g.Key]; nd != nil {
		ndText = fmt.Sprintf("hunger %.0f, thirst %.0f, tired %.0f, bored %.0f, stressed %.0f, wants company %.0f, wants fun %.0f (0-100)", nd.Hunger, nd.Thirst, nd.Fatigue, nd.Boredom, nd.Stress, nd.Social, nd.Fun)
	}
	ndMu.Unlock()
	var recent []string
	questMu.Lock()
	for _, q := range questsSortedLocked() {
		if q.Hangout != nil && q.Status == QCompleted && time.Since(q.EndedAt) < 7*24*time.Hour {
			recent = append(recent, q.Title)
		}
	}
	questMu.Unlock()
	rv := relView(g.Key)
	fmt.Fprintf(&b, `

THIS IS NOT A JOB: IT'S A HANGOUT (these rules override the ones above where they differ).
%s and %s are spending time together for fun: a recreational or social outing, not work.
What %s proposed, in their own words: %q.
Activity idea: %s. Preferences: %s. People they mentioned: %s.
Now: %s, weather: %s. How %s feels: %s. How they stand with %s: %s (affinity %.0f, trust %.0f, romantic %.0f).
Recent hangouts (pick something different): %s.
- 1 to 5 steps, only as many as the outing really needs (a quick coffee is 2). Never padded.
- Steps from: %s. The hangout steps:
  - CollectParticipants: pick up one or more people (params: participantIds [list of vn-... ids], locationKey where they are, radius). Several people are ONE step.
  - MeetGroup: meet several people at a place (participantIds, locationKey).
  - SpendTimeTogether: time together at a place (locationKey, participantIds, durationGameMinutes 30-480, minimumParticipants, radius, activity: dining|drinks|nightlife|beach|shopping|scenic|relax|coffee|time).
  - PurchaseRefreshments: buy food or drinks there (locationKey): the purchase itself is checked by the game.
  - DropOffParticipants: take everyone home (participantIds).
- Only real places from PLACES (bars, restaurants, cafés, beaches, viewpoints, shops, clubs) that a person can walk into or stand at; never an inaccessible interior or a made-up place.
- People: only the giver's friends, coworkers, family or partner from the list above (people they really know), or a new friend in "new_people" (with a real reason to know the giver; the giver knows their name, the player doesn't yet).
- reward is 0: hangouts never pay. No robberies, shootouts, ambushes, paid jobs or crimes.
- "hangout": {"tier": "short | outing | extended | celebration", "activity": "the main activity", "participants": ["vn-..."], "surprises": [{"id":"s1","kind":"friend_joins | refreshments | weather_change | continue_elsewhere | introduce | scenic_detour | celebrate","when":"after:<objective id> | during:<objective id> | rain","line":"what the giver says to suggest it","objective":{one step, same format, or null},"replaces":"an objective id or ''"}]} : 0 to 2 optional developments that would make it feel natural; each must still fit within 5 steps in all.
- Give every objective an "id" (o1, o2 ...).
%s%sAnswer only the JSON, with "hangout" added.`,
		g.Name, playerName(), g.Name, p.Text, firstNonEmpty(p.Activity, "their choice"), firstNonEmpty(p.Prefs, "none"), firstNonEmpty(strings.Join(p.Participants, ", "), "none"),
		tod, wx, g.Name, firstNonEmpty(ndText, "fine"), playerName(), rv.Level, rv.Affinity, rv.Trust, rv.Romantic,
		firstNonEmpty(strings.Join(recent, "; "), "none"), hangoutObjTypes, hangoutExtra(g, p), hangoutWithNow(s, g))
	return b.String()
}

type hangoutJSON struct {
	Hangout struct {
		Tier         string            `json:"tier"`
		Activity     string            `json:"activity"`
		Participants []string          `json:"participants"`
		Surprises    []HangoutSurprise `json:"surprises"`
	} `json:"hangout"`
}

var hangoutAllowed = map[string]bool{}

func init() {
	for _, t := range strings.Split(hangoutObjTypes, ", ") {
		hangoutAllowed[t] = true
	}
}

// buildHangoutQuest: the quest from the plan (one IntelEngine call, retried once with the reason). Runs in the
// background; the plan's state says how it went.
func buildHangoutQuest(planID string, startNow bool) (string, error) {
	hgMu.Lock()
	p := hgPlans[planID]
	if p == nil || p.Status != "proposed" { // once: a yes heard and the action both lead here
		hgMu.Unlock()
		return "", errors.New("no such plan")
	}
	p.Status = "planning"
	pc := *p
	hgMu.Unlock()
	// (2.2.42) the player knows to expect it when the writing takes a moment (one notice, only if it isn't ready in 4 s)
	go func() {
		time.Sleep(4 * time.Second)
		hgMu.Lock()
		st := p.Status
		hgMu.Unlock()
		if st == "planning" {
			noticeInfo("", "Hangout", pc.Name+" is putting the plan together: the map marker and route will show in a few seconds.")
		}
	}()
	fail := func(err error) (string, error) {
		hgMu.Lock()
		p.Status, p.Why = "failed", err.Error()
		hgMu.Unlock()
		docWrite("quests", fmt.Sprintf("hangout %s (%s): couldn't be planned: %v", pc.ID, pc.Name, err))
		publish("quest", pc.Name, "Hangout couldn't be planned: "+err.Error(), nil)
		noticeInfo("", "Hangout", pc.Name+": the outing couldn't be put together ("+truncate(err.Error(), 90)+"). Ask again, or plan it from the dashboard.")
		return "", err
	}
	g, ok := personaByKey(pc.Organizer)
	if !ok || g.VNID == "" {
		if n := npcSnapshot(entOf(pc.Organizer)); n.Key != "" {
			g = n
		} else {
			return fail(errors.New("the organiser isn't a known person"))
		}
	}
	waitPlayerFirst(10 * time.Second) // never alongside a reply to you
	msgs := []Msg{{Role: "user", Content: hangoutPrompt(g, &pc)}}
	var lastErr error
	for try := 0; try < 2; try++ {
		out, err := chat(intelRole(), withLang(msgs), "IntelEngine")
		if err != nil {
			return fail(err)
		}
		q, err := parseHangoutQuest(out, g, &pc)
		if err == nil {
			c, cerr := createQuest(q, "hangout")
			if cerr == nil {
				hgMu.Lock()
				p.Status, p.QuestID = "active", c.ID
				hgMu.Unlock()
				startHangoutQuest(c.ID)
				docWrite("quests", fmt.Sprintf("hangout %s: %q with %s (%d steps)", c.ID, c.Title, g.Name, len(c.Objectives)))
				return c.ID, nil
			}
			err = cerr
			dropMissionPeople(q.NewPeople)
		}
		lastErr = err
		msgs = append(msgs, Msg{Role: "assistant", Content: out}, Msg{Role: "user", Content: "That can't be used: " + err.Error() + ". Fix exactly that and answer the whole JSON again."})
	}
	return fail(lastErr)
}

// parseHangoutQuest: the job parser (real places, real people, the steps the game can check), plus the hangout's
// own rules: up to five steps of the hangout kinds, no money, the surprises checked like steps.
func parseHangoutQuest(out string, g NPC, p *hangoutPlan) (*Quest, error) {
	q, _, err := parseIntelQuestX(out, g, true)
	if err != nil {
		return nil, err
	}
	if len(q.Objectives) > 5 {
		return nil, fmt.Errorf("%d steps: a hangout has 1 to 5", len(q.Objectives))
	}
	if err := hangoutPlaceCheck(g, p, q); err != nil { // (2.2.42) where they said
		return nil, err
	}
	if err := hangoutVenueCheck(p, q); err != nil { // (2.2.58) the agreed venue, and the properties on the quest
		return nil, err
	}
	if t, ok := hangoutTemplateByID(p.Template); ok {
		var got []string
		for _, o := range q.Objectives {
			got = append(got, o.Type)
		}
		if strings.Join(got, ",") != strings.Join(t.Steps, ",") {
			return nil, fmt.Errorf("the steps must be exactly %s, in that order (got %s)", strings.Join(t.Steps, ", "), strings.Join(got, ", "))
		}
	}
	for i, o := range q.Objectives {
		if !hangoutAllowed[o.Type] {
			return nil, fmt.Errorf("step %d (%s) isn't a hangout step: use %s", i+1, o.Type, hangoutObjTypes)
		}
		if o.ID == "" {
			o.ID = fmt.Sprintf("o%d", i+1)
		}
	}
	var hj hangoutJSON
	if a, b := strings.Index(out, "{"), strings.LastIndex(out, "}"); a >= 0 && b > a {
		_ = json.Unmarshal([]byte(looseJSON(out[a:b+1])), &hj)
	}
	info := &HangoutInfo{PlanID: p.ID, Organizer: g.Key, Initiator: "player", Tier: hj.Hangout.Tier, Activity: firstNonEmpty(hj.Hangout.Activity, p.Activity),
		Present: map[string]int{}, Rewarded: map[string]string{}, Names: map[string]string{}}
	if strings.HasPrefix(p.Why, "npc:") {
		info.Initiator = "npc"
	}
	for _, vn := range append(hj.Hangout.Participants, stepParticipantIDs(q)...) {
		if n, ok := apiPerson(vn); ok && n.Key != "" && n.Key != g.Key && indexOf(info.Participants, n.Key) < 0 {
			info.Participants = append(info.Participants, n.Key)
			info.Names[n.Key] = n.Name
		}
	}
	info.Names[g.Key] = g.Name
	// the surprises: kinds that fit a hangout, a step that validates, and never more than 5 steps in all
	for _, sp := range hj.Hangout.Surprises {
		switch sp.Kind {
		case "friend_joins", "refreshments", "weather_change", "continue_elsewhere", "introduce", "scenic_detour", "celebrate":
		default:
			continue
		}
		if strings.TrimSpace(sp.Line) == "" {
			continue
		}
		if sp.Objective != nil {
			if !hangoutAllowed[sp.Objective.Type] {
				continue
			}
			if sp.Replaces == "" && len(q.Objectives) >= 5 {
				sp.Objective = nil // it fits into a step instead (said, nothing added)
			} else if h := objHandlers[sp.Objective.Type]; h == nil || (h.Validate != nil && h.Validate(q, sp.Objective) != nil) {
				continue
			}
		}
		if sp.ID == "" {
			sp.ID = fmt.Sprintf("s%d", len(info.Surprises)+1)
		}
		info.Surprises = append(info.Surprises, sp)
		if len(info.Surprises) >= 2 {
			break
		}
	}
	places := map[string]bool{}
	for _, o := range q.Objectives {
		if k := pStr(o, "locationKey"); k != "" {
			places[k] = true
		}
	}
	switch info.Tier {
	case "short", "outing", "extended", "celebration":
	default:
		info.Tier = hangoutTierFor(len(q.Objectives), len(places), false)
	}
	q.Category, q.Hangout, q.Casual = "hangout", info, true
	q.Rewards = QuestReward{} // hangouts never pay
	q.GiverID = firstNonEmpty(g.VNID, g.Key)
	return q, nil
}

// stepParticipantIDs: everyone the steps name (participantIds, actorId, otherId).
func stepParticipantIDs(q *Quest) []string {
	var out []string
	for _, o := range q.Objectives {
		out = append(out, pStrs(o, "participantIds")...)
		for _, k := range []string{"actorId", "otherId"} {
			if v := pStr(o, k); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

func pStrs(o *QuestObjective, k string) []string {
	if o == nil || o.Params == nil {
		return nil
	}
	switch v := o.Params[k].(type) {
	case []any:
		var out []string
		for _, x := range v {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return v
	case string:
		var out []string
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	return nil
}

// startHangoutQuest: agreed in conversation: straight to in progress, with the normal notice.
func startHangoutQuest(id string) {
	questMu.Lock()
	q := questByID[id]
	if q == nil || q.Status != QDraft {
		questMu.Unlock()
		return
	}
	q.setStatus(QInProgress, "a hangout: agreed in person")
	q.StartedAt, q.DecidedAt = time.Now(), time.Now()
	startObjectiveLocked(q, 0)
	// (2.2.42) tracked: the waypoint and route go to the first step right away (2.2.41 left it untracked: no route
	// until someone set the GPS by hand), and its map icon comes with the next blip pass (2 s)
	for _, x := range questByID {
		x.Tracked = false
	}
	q.Tracked = true
	saveQuestsLocked()
	cq := copyQuest(q)
	questMu.Unlock()
	questEvent("quest_started", cq, string(QDraft), "hangout")
	questWaypoint(cq)
	where := ""
	if o := cq.cur(); o != nil {
		if l, err := questLoc(&cq, o); err == nil && l.Label != "" {
			where = " First: " + firstNonEmpty(o.Description, l.Label) + " (marked on your map)."
		}
	}
	questNotice(cq, "Hangout", cq.Title+"."+where)
	go hangoutSayPlan(cq)
	uiDirty()
}

// hangoutSayPlan (2.2.42): the organiser, if they're with you, says the plan as it really is (the places the outing
// uses), so what they said and the mission match. By text, the plan note carries it into their next text.
func hangoutSayPlan(q Quest) {
	if q.Hangout == nil {
		return
	}
	org := npcSnapshot(entOf(q.Hangout.Organizer))
	s := currentWorld()
	if org.ID == "" || s == nil {
		return
	}
	p, ok := s.ped(org.ID)
	if !ok || p.Dead || s.distToPlayer(p) > 15 {
		return
	}
	var steps []string
	for _, o := range q.Objectives {
		d := firstNonEmpty(o.Description, o.Type)
		if l, err := questLoc(&q, o); err == nil && l.Label != "" && !strings.Contains(strings.ToLower(d), strings.ToLower(l.Label)) {
			d += " (" + l.Label + ")"
		}
		steps = append(steps, d)
	}
	trig := fmt.Sprintf("(The plan for your outing with %s is set: %s. Say it to them in a few words, as your plan, naming the place: if it isn't the exact spot you mentioned, say so naturally, e.g. that you'll go there instead.)", playerName(), strings.Join(steps, ", then "))
	time.Sleep(1500 * time.Millisecond)
	id := org.ID
	requestSpeak(P1Directed, "hangout-plan", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 0, t) })
}

// ---------------------------------------------------------------- the hangout steps

// hangoutPeopleAt: how many of the keys are within r of (x,y), and which.
func hangoutPeopleAt(s *Snapshot, keys []string, x, y, r float64) []string {
	var out []string
	for _, k := range keys {
		n := npcSnapshot(entOf(k))
		if n.ID == "" {
			continue
		}
		if p, ok := s.ped(n.ID); ok && !p.Dead && math.Hypot(p.X-x, p.Y-y) <= r {
			out = append(out, k)
		}
	}
	return out
}

// objPeopleKeys: a step's participants as keys (participantIds, else the hangout's participants).
func objPeopleKeys(q *Quest, o *QuestObjective) []string {
	var keys []string
	for _, vn := range pStrs(o, "participantIds") {
		if n, ok := apiPerson(vn); ok && n.Key != "" {
			keys = append(keys, n.Key)
		}
	}
	if len(keys) == 0 && q.Hangout != nil { // everyone on the outing: the organiser too (a 1:1 needs them there)
		keys = append(append(keys, q.Hangout.Organizer), q.Hangout.Participants...)
	}
	return keys
}

func minutesWords(m float64) string {
	h, mm := int(m)/60, int(m)%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d minutes", mm)
	case mm == 0:
		return fmt.Sprintf("%d hour%s", h, map[bool]string{true: "", false: "s"}[h == 1])
	}
	return fmt.Sprintf("%d hour%s %d minutes", h, map[bool]string{true: "", false: "s"}[h == 1], mm)
}

func init() {
	regObj(&objHandler{Name: "CollectParticipants", Phase: 1, Hangout: true, Desc: "Pick up one or more people: each counts once they're with you (within the radius, or in your car).",
		Params: []objParam{{"participantIds", "list", "their ViceNet IDs", true}, {"locationKey", "string", "where they are (a key of the quest's locations)", false}, {"radius", "number", "metres (default 10)", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if len(pStrs(o, "participantIds")) == 0 {
				return errors.New("participantIds is needed")
			}
			for _, vn := range pStrs(o, "participantIds") {
				if _, err := questActor(vn); err != nil {
					return err
				}
			}
			return nil
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			keys := objPeopleKeys(q, o)
			got := pStrs(o, "collected")
			for _, k := range keys {
				if indexOf(got, k) >= 0 {
					continue
				}
				n := npcSnapshot(entOf(k))
				if n.Deceased {
					return objResult{Failed: true, Reason: n.Name + " died"}
				}
				if p, ok := s.ped(n.ID); ok && !p.Dead && (s.distToPlayer(p) <= pNum(o, "radius", 10) || (p.Veh && s.Player.Veh && s.distToPlayer(p) < 4) || (n.Following && s.distToPlayer(p) <= hangoutJoinM)) {
					got = append(got, k)
				}
			}
			if o.Params == nil {
				o.Params = map[string]any{}
			}
			o.Params["collected"] = got
			if q.Hangout != nil {
				for _, k := range got {
					if indexOf(q.Hangout.With, k) < 0 {
						q.Hangout.With = append(q.Hangout.With, k)
					}
				}
			}
			if len(got) >= len(keys) {
				return objResult{Done: true}
			}
			var left []string
			for _, k := range keys {
				if indexOf(got, k) < 0 {
					left = append(left, socialKeyName(k))
				}
			}
			return objResult{Progress: fmt.Sprintf("pick up %s (%d of %d with you)", strings.Join(left, ", "), len(got), len(keys))}
		}})
	regObj(&objHandler{Name: "MeetGroup", Phase: 1, Hangout: true, Desc: "Meet several people at a place: you're there and they are.",
		Params: []objParam{{"participantIds", "list", "their ViceNet IDs", true}, {"locationKey", "string", "the place", true}, {"radius", "number", "metres (default 25)", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questLoc(q, o); err != nil {
				return err
			}
			if len(pStrs(o, "participantIds")) == 0 {
				return errors.New("participantIds is needed")
			}
			return nil
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			r := placeR(o, 25)
			// (2.2.46) whoever is already with you (your companion, or within 15 m) isn't someone to meet: "Meet
			// Debbie at Market Xero" while Debbie stood next to you. The step is about the others; with nobody
			// else, it's done.
			keys, need := objPeopleKeys(q, o), []string(nil)
			for _, k := range keys {
				if !hangoutWithYou(s, k) {
					need = append(need, k)
				}
			}
			if len(need) == 0 {
				return objResult{Done: true}
			}
			var names []string
			for _, k := range need {
				names = append(names, socialKeyName(k))
			}
			if d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y); d > r {
				return objResult{Progress: fmt.Sprintf("meet %s at %s (%s away)", strings.Join(names, ", "), l.Label, distWords(d))}
			}
			here := hangoutPeopleAt(s, need, s.Player.X, s.Player.Y, r)
			if len(here) >= len(need) {
				return objResult{Done: true}
			}
			return objResult{Progress: fmt.Sprintf("at %s: %d of %d here", l.Label, len(here), len(need))}
		}})
	regObj(&objHandler{Name: "SpendTimeTogether", Phase: 1, Hangout: true, Desc: "Time together at a place: it counts only while you and enough of them are there (a short absence pauses it).",
		Params: []objParam{{"locationKey", "string", "the place", true}, {"durationGameMinutes", "number", "game minutes (usually 30-480; 10-720 accepted)", true}, {"participantIds", "list", "who (default: everyone on the outing)", false},
			{"minimumParticipants", "number", "how many of them must be there (default all, at least 1)", false}, {"radius", "number", "metres (at least 75)", false},
			{"activity", "string", "dining | drinks | nightlife | beach | shopping | scenic | relax | coffee | time", false}},
		Validate: func(q *Quest, o *QuestObjective) error {
			if _, err := questLoc(q, o); err != nil {
				return err
			}
			if m := pNum(o, "durationGameMinutes", 0); m < 10 || m > 12*60 {
				return errors.New("durationGameMinutes must be 10 to 720")
			}
			return nil
		},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			want := pNum(o, "durationGameMinutes", 60)
			acc := pNum(o, "accumulated", 0)
			last := int64(pNum(o, "lastGameMinute", float64(gm)))
			if o.Params == nil {
				o.Params = map[string]any{}
			}
			o.Params["lastGameMinute"] = float64(gm)
			dt := float64(gm - last)
			if dt < 0 || dt > 15 { // a time skip (sleep, a load): not counted
				dt = 0
			}
			r := math.Max(placeR(o, 75), 75) // (2.2.42) the place and right around it (next door, the lot, the sidewalk)
			keys := objPeopleKeys(q, o)
			min := int(pNum(o, "minimumParticipants", float64(len(keys))))
			if min > len(keys) {
				min = len(keys)
			}
			if min < 1 && len(keys) > 0 {
				min = 1
			}
			d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y)
			here := hangoutPeopleAt(s, keys, s.Player.X, s.Player.Y, r)
			valid := d <= r && len(here) >= min && !s.Player.Combat && s.Player.Wanted == 0
			if valid {
				acc += dt
				o.Params["accumulated"] = acc
				if q.Hangout != nil {
					if q.Hangout.Present == nil {
						q.Hangout.Present = map[string]int{}
					}
					for _, k := range here {
						q.Hangout.Present[k] += int(dt)
					}
					if indexOf(keys, q.Hangout.Organizer) < 0 && len(hangoutPeopleAt(s, []string{q.Hangout.Organizer}, s.Player.X, s.Player.Y, r)) > 0 {
						q.Hangout.Present[q.Hangout.Organizer] += int(dt)
					}
				}
			}
			label := firstNonEmpty(o.Description, "Spend time together at "+l.Label)
			if acc >= want {
				return objResult{Done: true}
			}
			prog := fmt.Sprintf("%s: %s / %s", label, minutesWords(acc), minutesWords(want))
			switch {
			case d > r:
				prog += fmt.Sprintf(" (paused: get to %s, %s away)", l.Label, distWords(d))
			case len(here) < min:
				prog += fmt.Sprintf(" (paused: %d of %d of them here)", len(here), min)
			}
			return objResult{Progress: prog}
		}})
	regObj(&objHandler{Name: "PurchaseRefreshments", Phase: 1, Hangout: true, Desc: "Get food or drinks there: any purchase nearby, something handed to someone on the outing, or eating or drinking there together. Not a particular item.",
		Params:   []objParam{{"locationKey", "string", "the place", true}, {"radius", "number", "metres (default 150: next door counts)", false}},
		Validate: func(q *Quest, o *QuestObjective) error { _, err := questLoc(q, o); return err },
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			l, err := questLoc(q, o)
			if err != nil {
				return objResult{Failed: true, Reason: err.Error()}
			}
			r := math.Max(placeR(o, 150), 150) // next door counts, whatever radius the plan gave
			since := q.StartedAt               // (2.2.42) anything during the outing near the place counts, even before this step came up
			if since.IsZero() {
				since = o.StartedAt
			}
			if _, ok := lastPurchaseNear(l.X, l.Y, r, since); ok {
				return objResult{Done: true}
			}
			if d := math.Hypot(s.Player.X-l.X, s.Player.Y-l.Y); d > r {
				return objResult{Progress: fmt.Sprintf("get something to eat or drink at or near %s (%s away)", l.Label, distWords(d))}
			}
			return objResult{Progress: "buy anything to eat or drink nearby, or hand someone on the outing something"}
		}})
	regObj(&objHandler{Name: "DropOffParticipants", Phase: 1, Hangout: true, Desc: "Take everyone home: each counts once they're at their place and out of your car.",
		Params: []objParam{{"participantIds", "list", "who (default: everyone on the outing)", false}, {"radius", "number", "metres from their home (default 30)", false}},
		Tick: func(q *Quest, o *QuestObjective, s *Snapshot, gm int64) objResult {
			keys := objPeopleKeys(q, o)
			done := pStrs(o, "dropped")
			var left []string
			for _, k := range keys {
				if indexOf(done, k) >= 0 {
					continue
				}
				n := npcSnapshot(entOf(k))
				a := homeOf(n)
				p, ok := s.ped(n.ID)
				if a == nil || a.Homeless || (a.X == 0 && a.Y == 0) {
					// no home known: dropped once they're out of your car and you've driven 50 m off
					if !ok || (!p.Veh && s.distToPlayer(p) > 50) {
						done = append(done, k)
						continue
					}
				} else if ok && !p.Veh && math.Hypot(p.X-a.X, p.Y-a.Y) <= pNum(o, "radius", 30) {
					done = append(done, k)
					continue
				}
				left = append(left, n.Name)
			}
			if o.Params == nil {
				o.Params = map[string]any{}
			}
			o.Params["dropped"] = done
			if q.Hangout != nil {
				var with []string
				for _, k := range q.Hangout.With {
					if indexOf(done, k) < 0 {
						with = append(with, k)
					}
				}
				q.Hangout.With = with
			}
			if len(left) == 0 {
				return objResult{Done: true}
			}
			return objResult{Progress: "take " + strings.Join(left, ", ") + " home"}
		}})
}

// (2.2.42) what counts as getting food or drinks for PurchaseRefreshments: any purchase near the place (the game's
// cash, or the bank paying on foot), anything handed to someone on the outing, eating or drinking (health up), or the
// game seeing you out for food or drinks with them. Not the exact item the step's words name. The 2.2.41 step heard
// only a cash purchase: a meal bought next door and handed to Whitney left it stuck.
var (
	buyMu sync.Mutex
	buys  []struct {
		at   time.Time
		x, y float64
		how  string
	}
)

var foodOutRe = regexp.MustCompile(`(?i)\b(out for (food|drinks?|a drink|coffee)|ate or drank|eating|drinking)\b`)

func notePurchase(e Event) {
	how := ""
	switch e.Type {
	case "player_bought":
		how = "bought something"
	case "item_given", "item_handed":
		if e.Originator != "player" {
			return
		}
		if _, on := activeHangoutOf(relKey(e.Target)); !on {
			return
		}
		how = "handed something over"
	case "activity_recognized", "player_activity":
		if !foodOutRe.MatchString(e.Text) {
			return
		}
		how = "ate or drank there"
	default:
		return
	}
	x, y := e.X, e.Y
	if x == 0 && y == 0 {
		if s := currentWorld(); s != nil {
			x, y = s.Player.X, s.Player.Y
		}
	}
	buyMu.Lock()
	buys = append(buys, struct {
		at   time.Time
		x, y float64
		how  string
	}{time.Now(), x, y, how})
	if len(buys) > 50 {
		buys = buys[len(buys)-50:]
	}
	buyMu.Unlock()
}

func lastPurchaseNear(x, y, r float64, since time.Time) (time.Time, bool) {
	buyMu.Lock()
	defer buyMu.Unlock()
	for i := len(buys) - 1; i >= 0; i-- {
		b := buys[i]
		if b.at.Before(since) {
			break
		}
		if math.Hypot(b.x-x, b.y-y) <= r {
			return b.at, true
		}
	}
	return time.Time{}, false
}

// ---------------------------------------------------------------- with you for the outing (tag-along)

// hangoutTagWants: the people collected for an outing in progress, with you until they're dropped off or it ends.
func hangoutTagWants(s *Snapshot) map[string]string {
	out := map[string]string{}
	questMu.Lock()
	defer questMu.Unlock()
	for _, q := range questsSortedLocked() {
		if q.Hangout == nil || q.Status != QInProgress {
			continue
		}
		for _, k := range q.Hangout.With {
			n := npcSnapshot(entOf(k))
			if n.ID != "" && !n.Deceased {
				out[n.ID] = q.ID
			}
		}
	}
	return out
}

// ---------------------------------------------------------------- surprises (no AI call: planned up front)

var surpriseAt = map[string]time.Time{}

// hangoutSurpriseTick: a planned development whose moment has come is suggested by the organiser, once.
func hangoutSurpriseTick(s *Snapshot) {
	if s == nil {
		return
	}
	_, raining := weatherNow(s)
	type offer struct {
		qid, org, line string
	}
	var offers []offer
	questMu.Lock()
	for _, q := range questsSortedLocked() {
		if q.Hangout == nil || q.Status != QInProgress {
			continue
		}
		cur := q.cur()
		for i := range q.Hangout.Surprises {
			sp := &q.Hangout.Surprises[i]
			if sp.Offered {
				continue
			}
			due := false
			switch {
			case sp.When == "rain":
				due = raining
			case strings.HasPrefix(sp.When, "during:"):
				due = cur != nil && cur.ID == strings.TrimPrefix(sp.When, "during:") && time.Since(cur.StartedAt) > 2*time.Minute
			case strings.HasPrefix(sp.When, "after:"):
				id := strings.TrimPrefix(sp.When, "after:")
				for _, o := range q.Objectives {
					if o.ID == id && o.Status == ObjCompleted {
						due = true
					}
				}
			}
			if !due || time.Since(surpriseAt[q.ID]) < 5*time.Minute {
				continue
			}
			sp.Offered = true
			surpriseAt[q.ID] = time.Now()
			offers = append(offers, offer{q.ID, q.Hangout.Organizer, sp.Line + "|" + sp.ID})
			saveQuestsLocked()
			break
		}
	}
	questMu.Unlock()
	for _, o := range offers {
		org := npcSnapshot(entOf(o.org))
		line, sid, _ := strings.Cut(o.line, "|")
		trig := fmt.Sprintf("(On your outing with %s, you have an idea: %s Suggest it, in your own words, briefly; it's fine if they'd rather not.)", playerName(), line)
		id, qid := org.ID, o.qid
		hgMu.Lock()
		pendingSurprise[qid] = sid
		hgMu.Unlock()
		requestSpeak(P1Directed, "hangout-surprise", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 0, t) })
	}
}

var pendingSurprise = map[string]string{} // quest id -> the surprise just suggested

// hangoutAnswer: the player's words about a suggested development: yes adds it (never past 5 steps), no drops it.
func hangoutAnswer(orgKey, said string) {
	q, ok := activeHangoutOf(orgKey)
	if !ok || q.Hangout.Organizer != orgKey {
		return
	}
	hgMu.Lock()
	sid := pendingSurprise[q.ID]
	hgMu.Unlock()
	if sid == "" {
		return
	}
	yes, no := hangoutYesRe.MatchString(said), hangoutNoRe.MatchString(said) || regexp.MustCompile(`(?i)^\s*(no|nah|nope)\b`).MatchString(said)
	if !yes && !no {
		return
	}
	hgMu.Lock()
	delete(pendingSurprise, q.ID)
	hgMu.Unlock()
	questMu.Lock()
	defer questMu.Unlock()
	qq := questByID[q.ID]
	if qq == nil || qq.Hangout == nil {
		return
	}
	for i := range qq.Hangout.Surprises {
		sp := &qq.Hangout.Surprises[i]
		if sp.ID != sid {
			continue
		}
		if no {
			sp.Declined = true
			saveQuestsLocked()
			return
		}
		sp.Taken = true
		if sp.Objective != nil {
			o := *sp.Objective
			o.Status, o.Optional = "", true
			if o.ID == "" {
				o.ID = sp.ID
			}
			replaced := false
			if sp.Replaces != "" {
				for j, x := range qq.Objectives {
					if x.ID == sp.Replaces && j > qq.Current && x.Status != ObjCompleted {
						qq.Objectives[j] = &o
						replaced = true
					}
				}
			}
			if !replaced && len(qq.Objectives) < 5 {
				at := qq.Current + 1
				if at > len(qq.Objectives) {
					at = len(qq.Objectives)
				}
				qq.Objectives = append(qq.Objectives[:at], append([]*QuestObjective{&o}, qq.Objectives[at:]...)...)
			}
		}
		saveQuestsLocked()
		docWrite("quests", fmt.Sprintf("hangout %s: %s (taken)", qq.ID, sp.Line))
		return
	}
}

// ---------------------------------------------------------------- the end: rewards, needs, one shared experience

func hangoutTierKind(tier string) string {
	switch tier {
	case "short", "outing", "extended", "celebration":
		return "hangout_" + tier
	}
	return "hangout_outing"
}

var hangoutNeedType = map[string]string{"dining": "dining", "coffee": "dining", "drinks": "drinks", "nightlife": "drinks", "beach": "beach", "shopping": "shopping", "scenic": "beach", "relax": "time", "time": "time"}

// hangoutEnded: completed (full reward) or ended early (a little for the time really spent; nothing for those who
// weren't there). Once per quest and person (the ledger's transaction id).
func hangoutEnded(q Quest, completed bool) {
	if q.Hangout == nil {
		return
	}
	h := q.Hangout
	go hangoutLetGo(h.Joined) // (2.2.52) goodbyes take a few seconds: not held up here
	people := append([]string{h.Organizer}, h.Participants...)
	activities := map[string]bool{}
	var places []string
	for _, o := range q.Objectives {
		if a := pStr(o, "activity"); a != "" && o.Status == ObjCompleted {
			activities[a] = true
		}
		if l := q.Locations[pStr(o, "locationKey")]; l != nil && l.Label != "" && o.Status == ObjCompleted && indexOf(places, l.Label) < 0 {
			places = append(places, l.Label)
		}
	}
	rewarded := map[string]string{}
	var names []string
	for _, k := range people {
		mins := h.Present[k]
		was := mins > 0 || indexOf(h.With, k) >= 0 || k == h.Organizer && completed
		if !was {
			continue // never there: nothing (an accepted invitation isn't a reward)
		}
		kind := hangoutTierKind(h.Tier)
		if !completed {
			if mins < 20 {
				continue
			}
			kind = "hangout_partial"
		}
		romantic := relView(k).Romantic >= 50
		ap, fresh := applyRel(k, "hangout:"+q.ID+":"+k, kind, "hangout", "spent time together: "+q.Title, nil, RewardCtx{Initiated: h.Initiator == "player", Romantic: romantic})
		if fresh {
			rewarded[k] = fmt.Sprintf("affinity %+.1f, trust %+.1f, familiarity %+.1f", ap.Affinity, ap.Trust, ap.Familiarity*2.5)
		}
		for a := range activities {
			if t := hangoutNeedType[a]; t != "" {
				needsSatisfied(k, t)
			}
		}
		names = append(names, socialKeyName(k))
	}
	// one shared experience for the whole outing
	if len(names) > 0 {
		what := q.Title
		if len(places) > 0 {
			what += " (" + strings.Join(places, ", then ") + ")"
		}
		for _, k := range people {
			if _, ok := rewarded[k]; !ok && !(completed && k == h.Organizer) {
				continue
			}
			var others []string
			for _, n := range names {
				if n != socialKeyName(k) {
					others = append(others, n)
				}
			}
			with := playerName()
			if len(others) > 0 {
				with += " and " + strings.Join(others, " and ")
			}
			verb := "Spent time with "
			if !completed {
				verb = "Started an outing with "
			}
			sxAdd(k, "hangout", firstNonEmpty(places...), verb+with+": "+what+".")
		}
	}
	questMu.Lock()
	if qq := questByID[q.ID]; qq != nil && qq.Hangout != nil {
		qq.Hangout.Rewarded = rewarded
		qq.Hangout.Ended = map[bool]string{true: "completed", false: "ended early"}[completed]
		qq.Hangout.With = nil
		saveQuestsLocked()
	}
	questMu.Unlock()
	hgMu.Lock()
	if p := hgPlans[h.PlanID]; p != nil {
		p.Status = map[bool]string{true: "completed", false: "ended"}[completed]
	}
	hgMu.Unlock()
	// walking out on invitations you accepted, again and again: some trust
	if !completed && h.Initiator == "npc" && h.Present[h.Organizer] < 10 {
		hgMu.Lock()
		hgBail[h.Organizer] = append(hgBail[h.Organizer], time.Now())
		var recent []time.Time
		for _, t := range hgBail[h.Organizer] {
			if time.Since(t) < 7*24*time.Hour {
				recent = append(recent, t)
			}
		}
		hgBail[h.Organizer] = recent
		n := len(recent)
		hgMu.Unlock()
		if n >= 2 {
			applyRel(h.Organizer, fmt.Sprintf("hangout-bail:%s", q.ID), "wasted_time", "penalty", "you keep agreeing to plans with them and walking out", nil, RewardCtx{})
		}
	}
	docWrite("quests", fmt.Sprintf("hangout %s %s: %d people rewarded", q.ID, map[bool]string{true: "completed", false: "ended early"}[completed], len(rewarded)))
}

var hgBail = map[string][]time.Time{}

// sxAdd: one shared experience and its memory (the activity system's record, without its per-activity rewards).
func sxAdd(key, typ, place, summary string) {
	sxMu.Lock()
	sxList = append(sxList, sharedExp{NPC: key, Type: typ, Place: place, Summary: summary, Role: "participant", Initiator: "player", Outcome: "completed",
		Significance: 0.6, Count: 1, First: time.Now(), Last: time.Now()})
	if len(sxList) > 400 {
		sxList = sxList[len(sxList)-400:]
	}
	sxDirty = true
	sxMu.Unlock()
	addMemory(entOf(key), summary)
	emitEvent("shared_experience_created", map[string]any{"activity": typ, "place": place}, entOf(key), "player", EmitOpts{Text: summary, ShortLived: true, Importance: 1})
}

// ---------------------------------------------------------------- what they know during it (compact)

func hangoutNote(n NPC) []string {
	q, ok := activeHangoutOf(n.Key)
	if !ok {
		if p := latestPlan(n.Key); p != nil {
			return []string{fmt.Sprintf("[HANGOUT PLAN] You suggested to %s: %q. It isn't agreed yet: if they say yes, it's on (CreateHangoutQuest); if they want changes, adjust it (ModifyHangout in person; by text, a new PlanHangout). You want to do this with them: keep it friendly.", playerName(), truncate(p.Text, 200))}
		}
		return nil
	}
	h := q.Hangout
	var who []string
	for _, k := range append([]string{h.Organizer}, h.Participants...) {
		if k != n.Key {
			who = append(who, socialKeyName(k))
		}
	}
	var done, left []string
	cur := ""
	for i, o := range q.Objectives {
		d := firstNonEmpty(o.Description, o.Type)
		if l, err := questLoc(&q, o); err == nil && l.Label != "" && !strings.Contains(strings.ToLower(d), strings.ToLower(l.Label)) {
			d += " at " + l.Label // (2.2.42) the real place, so what they say matches the plan
		}
		switch {
		case o.Status == ObjCompleted:
			done = append(done, d)
		case i == q.Current:
			cur = d
			if o.Progress != "" {
				cur += " (" + o.Progress + ")"
			}
		default:
			left = append(left, d)
		}
	}
	org := "you organised it"
	if h.Organizer != n.Key {
		org = socialKeyName(h.Organizer) + " organised it"
	}
	note := fmt.Sprintf("[HANGOUT] %s: a day out with %s and %s (%s; just for fun, nobody's paid).", q.Title, playerName(), firstNonEmpty(strings.Join(who, ", "), "nobody else"), org)
	if len(done) > 0 {
		note += " Done: " + strings.Join(done, "; ") + "."
	}
	if cur != "" {
		note += " Now: " + cur + "."
	}
	if len(left) > 0 {
		note += " Still planned: " + strings.Join(left, "; ") + "."
	}
	note += " These are the places of the plan: talk about them, not somewhere else."
	// (2.2.46) agreed means glad to be here: Debbie greeted you at the bar with "you just standin' around lookin'
	// for a handout?", and Tanya, brought along to meet you, acted like she didn't want to be there
	if h.Organizer == n.Key {
		note += fmt.Sprintf(" You wanted this and you're glad %s came: warm and easy with them, in your own voice (teasing is fine, put-downs, suspicion and attitude aren't). The others are your friends: you talk about them like friends.", playerName())
	} else {
		note += fmt.Sprintf(" You came because %s is your friend and wanted you to meet %s, and you're up for it: friendly and curious about them, in your own voice (no attitude, no suspicion, no wanting to leave). %s is your friend: never talk about them like a stranger.", socialKeyName(h.Organizer), playerName(), socialKeyName(h.Organizer))
	}
	if w := hangoutWhereEveryone(q, n); w != "" {
		note += " " + w
	}
	return []string{note}
}

// hangoutWhereEveryone (2.2.44): where each person on the outing really is now, for the step's place. Without it
// Natasha texted "Tasha's inside, grab a seat" while Tasha wasn't in the game at all.
func hangoutWhereEveryone(q Quest, self NPC) string {
	h := q.Hangout
	s := currentWorld()
	if h == nil || s == nil {
		return ""
	}
	var place *QuestLocation
	if o := q.cur(); o != nil {
		if l, err := questLoc(&q, o); err == nil {
			place = l
		}
	}
	state := func(key string) string {
		n := npcSnapshot(entOf(key))
		if n.ID == "" {
			return "isn't there yet"
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead {
			return "isn't there yet"
		}
		if p.Veh && s.distToPlayer(p) < 15 {
			return "is in the car with " + playerName()
		}
		if place != nil && math.Hypot(p.X-place.X, p.Y-place.Y) < 75 {
			return "is at " + place.Label + " now"
		}
		if s.distToPlayer(p) < 15 {
			return "is with " + playerName()
		}
		if place != nil {
			return "is on the way, not at " + place.Label + " yet"
		}
		return "is on the way"
	}
	var parts []string
	for _, k := range append([]string{h.Organizer}, h.Participants...) {
		who, st := socialKeyName(k), state(k)
		if k == self.Key {
			who = "You"
			st = strings.Replace(strings.Replace(st, "isn't", "aren't", 1), "is ", "are ", 1)
		}
		parts = append(parts, who+" "+st)
	}
	pl := "the place"
	if place != nil {
		pl = place.Label
	}
	return "WHERE EVERYONE REALLY IS (" + pl + "): " + strings.Join(parts, "; ") + ". Say nothing else about where anyone is or what they're doing there: you don't know more than this."
}

// ---------------------------------------------------------------- invitations from friends (by phone)

func hangoutInviteChance(level string, romantic bool) float64 {
	if romantic {
		return 0.35
	}
	switch level {
	case "Trusted Companion":
		return 0.3
	case "Close Friend":
		return 0.25
	case "Good Friend":
		return 0.15
	case "Friend":
		return 0.1
	case "Familiar", "Acquaintance":
		return 0.04
	}
	return 0 // strangers, hostile, disliked: never
}

// hangoutInviteTick: now and then a friend texts an invitation (the phone's mission controls answer it).
func hangoutInviteTick() {
	c := C()
	if !c.QuestsEnabled || !c.HangoutInvites || time.Now().Before(hgNext) {
		return
	}
	s := currentWorld()
	if s == nil || s.Player.Wanted > 0 || s.Player.Combat {
		return
	}
	gap := time.Duration(max(20, c.HangoutInviteMinutes)) * time.Minute
	hgNext = time.Now().Add(gap/2 + time.Duration(rand.Int63n(int64(gap))))
	if questCount(QPending) >= c.QuestMaxPending {
		return
	}
	type cand struct {
		n NPC
		w float64
	}
	var cs []cand
	for _, n := range personas() {
		if n.Deceased || n.Following || n.Guard || !getRelation(n.Key, "player").Contact {
			continue
		}
		hgMu.Lock()
		recent := time.Since(hgLast[n.Key]) < 3*time.Hour
		hgMu.Unlock()
		if recent {
			continue
		}
		if _, busy := activeHangoutOf(n.Key); busy {
			continue
		}
		v := relView(n.Key)
		if w := hangoutInviteChance(v.Level, v.Romantic >= 50); w > 0 {
			cs = append(cs, cand{n, w})
		}
	}
	if len(cs) == 0 {
		return
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].w > cs[j].w })
	pick := cs[0]
	if rand.Float64() > pick.w*2 {
		return
	}
	hgMu.Lock()
	hgLast[pick.n.Key] = time.Now()
	hgMu.Unlock()
	go friendInvite(pick.n)
}

// friendInvite: their invitation as a hangout quest offered by text (Accept / Deny / Deny (Silent)).
func friendInvite(g NPC) {
	v := relView(g.Key)
	idea := "a casual hangout"
	switch {
	case v.Romantic >= 50:
		idea = "a date, just the two of you"
	case v.Level == "Close Friend" || v.Level == "Trusted Companion":
		idea = "something personal: a longer outing, maybe with a friend of theirs"
	case v.Level == "Familiar" || v.Level == "Acquaintance":
		idea = "a casual group thing: a few of their friends getting drinks or food"
	}
	p := newHangoutPlan(g, "(you're inviting "+playerName()+" by text: "+idea+")", "", "", nil)
	hgMu.Lock()
	p.Why, p.Phone = "npc:invite", true
	if t, ok := randomHangoutTemplateFor(g); ok && rand.Intn(2) == 0 { // half the time a ready shape, for variety; (2.2.58) one that fits them
		p.Template = t.ID
	}
	hgMu.Unlock()
	friendInviteWith(g, p)
}

// friendInviteWith (2.2.41): their invitation from a plan (theirs, or set up on the dashboard), offered by text.
func friendInviteWith(g NPC, p *hangoutPlan) {
	hgMu.Lock()
	p.Status = "planning" // being written: not a proposal to answer in person
	hgMu.Unlock()
	waitPlayerFirst(10 * time.Second)
	msgs := []Msg{{Role: "user", Content: hangoutPrompt(g, p) + "\nThis one is an INVITATION they text " + playerName() + ": \"offer_text\" is their text, casual and short (\"a few of us are getting drinks tonight, you coming?\")."}}
	for try := 0; try < 2; try++ {
		out, err := chat(intelRole(), withLang(msgs), "IntelEngine")
		if err != nil {
			return
		}
		q, err := parseHangoutQuest(out, g, p)
		if err == nil {
			q.Hangout.Initiator = "npc"
			var j struct {
				Offer string `json:"offer_text"`
			}
			if a, b := strings.Index(out, "{"), strings.LastIndex(out, "}"); a >= 0 && b > a {
				_ = json.Unmarshal([]byte(looseJSON(out[a:b+1])), &j)
			}
			c, cerr := createQuest(q, "hangout")
			if cerr == nil {
				if _, oerr := offerQuest(c.ID, firstNonEmpty(j.Offer, "Wanna hang out?")); oerr == nil {
					hgMu.Lock()
					p.Status, p.QuestID = "active", c.ID
					hgMu.Unlock()
					docWrite("quests", fmt.Sprintf("hangout invitation from %s: %q (%s)", g.Name, c.Title, c.ID))
					return
				}
				_, _ = cancelQuest(c.ID, "couldn't be offered")
			}
			err = cerr
			dropMissionPeople(q.NewPeople)
		}
		msgs = append(msgs, Msg{Role: "assistant", Content: out}, Msg{Role: "user", Content: "That can't be used: " + fmt.Sprint(err) + ". Fix exactly that and answer the whole JSON again."})
	}
	hgMu.Lock()
	p.Status = "failed"
	if p.Why == "" || strings.HasPrefix(p.Why, "npc:") || p.Why == "dashboard" {
		p.Why = "the invitation couldn't be written"
	}
	hgMu.Unlock()
	publish("quest", g.Name, "Hangout invitation couldn't be written", nil)
}

func runHangouts() {
	go hangoutJoinLoop()
	time.Sleep(2 * time.Minute)
	hgNext = time.Now().Add(time.Duration(10+rand.Intn(20)) * time.Minute)
	for {
		time.Sleep(10 * time.Second)
		if !isConnected() || !gameActive() {
			continue
		}
		s := currentWorld()
		hangoutSurpriseTick(s)
		hangoutInviteTick()
	}
}

// hangoutHeard (2.2.41): the player's words to someone who suggested an outing: yes to the latest plan starts it
// (the quest is written in the background); yes / no to an idea on an outing in progress.
func hangoutHeard(targetID, said string) {
	if key := relKey(targetID); key != "" && key != "player" {
		hangoutHeardKey(key, said)
	}
}

// hangoutHeardKey: in person or by text. "You pick, I'll say yes" agrees in advance to the plan they come up with
// next (not to one already on the table: they were asked for something better); a plain yes agrees to the plan.
func hangoutHeardKey(key, said string) {
	hangoutAnswer(key, said)
	if hangoutPreYesRe.MatchString(said) {
		hgMu.Lock()
		hgPreYes[key] = time.Now()
		hgMu.Unlock()
		return
	}
	p := latestPlan(key)
	if p == nil || time.Since(p.Created) < 300*time.Millisecond {
		return
	}
	switch {
	case hangoutNoRe.MatchString(said):
		hgMu.Lock()
		p.Status, p.Why = "cancelled", "you said not now"
		hgMu.Unlock()
	case hangoutYesRe.MatchString(said):
		go buildHangoutQuest(p.ID, true)
	}
}

var (
	// agreeing before the plan exists ("come up with something, I'll say yes")
	hangoutPreYesRe = regexp.MustCompile(`(?i)\b(i'?ll (say yes|go with (it|whatever)|be down)|whatever you (pick|want|choose|decide|come up with)|you (pick|choose|decide)( it)?|up to you|your call|surprise me|(just )?come up with (something|a plan|anything)|i'?m down for (anything|whatever)|anything'?s fine)\b`)
	hgPreYes        = map[string]time.Time{} // organiser key -> when the player agreed in advance (10 minutes)
)

// hangoutSaysNo: a no, or putting it off ("nah", "not today", "maybe later").
// hangoutPlayerEnds (2.2.46): the player calls the outing off ("let's call it", "I gotta go", "another time").
var hangoutEndRe = regexp.MustCompile(`(?i)\b(cancel|call (it|this|the \w+) off|call it( a night| a day)?\b|forget (it|the \w+)|never ?mind|not today|another (time|day)|rain ?check|postpone|reschedule|some other time|maybe later|can'?t make it|i (gotta|got to|have to|need to|must) (go|leave|bounce|head out|run|split)|i'?m (out|done|leaving|heading (out|home)|going home|off)|let'?s (stop|end|wrap|call)|(end|stop) (the|this) (hangout|outing|night|thing)|it'?s off|we'?re done)\b`)

func hangoutPlayerEnds(said string) bool { return said != "" && hangoutEndRe.MatchString(said) }

func hangoutSaysNo(said string) bool {
	return hangoutNoRe.MatchString(said) || hangoutNoStartRe.MatchString(said) || strings.TrimSpace(said) == ""
}

var hangoutNoStartRe = regexp.MustCompile(`(?i)^\s*(no|nah|nope|naw)\b`)

func hangoutPreAgreed(key string) bool {
	hgMu.Lock()
	defer hgMu.Unlock()
	return time.Since(hgPreYes[key]) < 10*time.Minute
}

// hangoutAskedByText: the player's texts to them in the last 20 minutes asked to hang out or plan something.
func hangoutAskedByText(key string) bool {
	th := thread(key)
	for i := len(th) - 1; i >= 0 && i >= len(th)-8; i-- {
		m := th[i]
		if time.Since(m.Time) > 20*time.Minute {
			break
		}
		if m.From == "player" && (hangoutAskRe.MatchString(m.Text) || hangoutPreYesRe.MatchString(m.Text) || hangoutPlanRe.MatchString(m.Text)) {
			return true
		}
	}
	return false
}

var hangoutPlanRe = regexp.MustCompile(`(?i)\b(make|come up with|think of|plan) (a |us a )?(plan|something)|plan (a|an|us a) (hangout|outing|day|night)\b`)

// phonePlanHangout (2.2.41): their texted plan. Started when the player already agreed in advance (or the text
// he's answering says go), else it waits for his yes.
func phonePlanHangout(n NPC, prm map[string]string) string {
	var people []string
	for _, w := range strings.Split(prm["participants"], ",") {
		if w = strings.TrimSpace(w); w == "" {
			continue
		}
		if f, err := knownFriend(n, w); err == nil && f != nil {
			people = append(people, firstNonEmpty(f.VNID, f.Key))
		}
	}
	prefs := strings.TrimSpace(strings.Join(nonEmpty(prm["place"], prm["preferences"]), "; "))
	p := newHangoutPlan(n, firstNonEmpty(prm["_reply"], prm["activity"]), prm["activity"], prefs, people)
	hgMu.Lock()
	p.Phone, p.When = true, strings.TrimSpace(prm["time"])
	hgMu.Unlock()
	pl := prm["_player"]
	if hangoutPreAgreed(n.Key) || hangoutYesRe.MatchString(pl) || (hangoutAskRe.MatchString(pl) && hangoutGoRe.MatchString(pl)) {
		go buildHangoutQuest(p.ID, true)
		return "Hangout: planning " + firstNonEmpty(prm["activity"], "the outing")
	}
	return "Hangout idea (waiting on your yes)"
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// ---------------------------------------------------------------- the dialogue actions

func hangoutOK(n NPC) bool {
	if n.Key == "" || n.Police {
		return false
	}
	if isCompanionNPC(n) {
		return true
	}
	v := relView(n.Key)
	switch v.Level {
	case "Stranger", "Hostile", "Disliked":
		return false
	}
	_, emp := employeeByKey(n.Key)
	return !emp || v.Affinity >= 25 // an employee only with a real personal relationship
}

func hangoutActions() []*ActionDef {
	return []*ActionDef{
		{Name: "PlanHangout", Category: "Social", DefaultOn: true,
			Params:      `{"activity": "what you'd do (beach, food, drinks, a drive...)", "participants": "friends of yours to bring, by name, or empty", "preferences": "anything that shapes it (somewhere quiet, cheap, tonight...)"}`,
			Description: "{{ player.name }} wants to do something fun or relaxing with you (\"let's plan something\", \"what do you want to do today?\", \"I'm bored\", \"night out?\"). Propose a CONCRETE plan in your line (where, what, maybe a friend of yours: \"let's pick up Vanessa, hit the beach a couple hours, then smoothies\"), never a vague \"sure, whatever you want\". Say it like you're up for it (friendly, not suspicious of why they asked). It's a plan until they agree.",
			Effect:      "your plan is kept; when they agree it becomes a Hangout (no money: a good time together)", When: "they ask you to plan or do something together (2.2.41)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { // = can_plan_hangout; is_in_combat == false
				_, busy := activeHangoutOf(n.Key)
				return hangoutOK(n) && !busy && !p.Combat
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				var people []string
				for _, w := range strings.Split(prm["participants"], ",") {
					if w = strings.TrimSpace(w); w == "" {
						continue
					}
					if f, err := knownFriend(n, w); err == nil && f != nil {
						people = append(people, firstNonEmpty(f.VNID, f.Key))
					}
				}
				said := firstNonEmpty(prm["_line"], prm["activity"])
				p := newHangoutPlan(n, said, prm["activity"], prm["preferences"], people)
				// the ask already said go: started now (written in the background)
				if pl, at := lastPlayerLineTo(n.ID); hangoutPreAgreed(n.Key) || (time.Since(at) < 2*time.Minute && hangoutAskRe.MatchString(pl) && hangoutGoRe.MatchString(pl)) {
					go buildHangoutQuest(p.ID, true)
					return n.Name + " is planning the outing"
				}
				return ""
			}},
		{Name: "CreateHangoutQuest", Category: "Social", DefaultOn: true,
			Description: "{{ player.name }} just AGREED to the outing you proposed (\"sounds good\", \"let's do it\"): it's on.",
			Effect:      "your proposed plan becomes an active Hangout", When: "you proposed an outing and they agreed (2.2.41)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return latestPlan(n.Key) != nil },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				p := latestPlan(n.Key)
				if p == nil {
					return ""
				}
				if pl, at := lastPlayerLineTo(n.ID); !hangoutPreAgreed(n.Key) && (time.Since(at) > 3*time.Minute || hangoutSaysNo(pl)) {
					prm["_failed"] = playerName() + " hasn't agreed to it yet"
					return ""
				}
				go buildHangoutQuest(p.ID, true)
				return ""
			}},
		{Name: "InviteFriendToHangout", Category: "Social", DefaultOn: true,
			Params:      `{"person": "a friend of yours by name: someone you know, or a new friend's first name (they're made: a friend of yours the player has never met)", "activity": "what for"}`,
			Description: "Invite a friend of yours (a friend, a coworker, family, your partner, or a friend {{ player.name }} has never met) to join the outing you're planning or are on with {{ player.name }}.",
			Effect:      "they're part of the plan (or the outing): they come along; a friend nobody has met yet is made and comes over", When: "planning or on an outing (2.2.41)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				_, busy := activeHangoutOf(n.Key)
				return busy || latestPlan(n.Key) != nil
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				f, err := knownFriend(n, prm["person"])
				// (2.2.49) a friend the NPC doesn't know by that name, or one you've met when you asked for someone
				// new: a new friend is made (before: "you don't know anyone called that", and nobody came)
				if err != nil || f == nil || (playerHasMet(*f) && wantsNewFriend(n)) {
					name := strings.TrimSpace(prm["person"])
					if f != nil {
						name = "" // not another one by the name of someone you know
					}
					if p := latestPlan(n.Key); p != nil { // only a plan yet: the outing's maker makes them, for then
						hgMu.Lock()
						p.Prefs = strings.TrimSpace(p.Prefs + fmt.Sprintf("; bring along %s, a friend of %s's the player has never met (a new person, in new_people)", firstNonEmpty(name, "a friend"), n.Name))
						hgMu.Unlock()
						return ""
					}
					id, err2 := bringFriendAtMode(n, n.ID, firstNonEmpty(prm["activity"], "to come along on the outing"), name, nil, true)
					if err2 != nil {
						prm["_failed"] = "no friend could be made to come (" + err2.Error() + ")"
						return ""
					}
					nf := npcSnapshot(id)
					hangoutAddPerson(n, nf.Key, nf.Name, nf.VNID)
					return n.Name + "'s friend " + nf.Name + " is coming along"
				}
				hangoutAddPerson(n, f.Key, f.Name, f.VNID)
				if _, ok := activeHangoutOf(n.Key); ok {
					// they come over (the friend system: walked over if near, else they come)
					if msg := fetchNamedFriend(s, n, f.Name, ""); msg != "" {
						return msg
					}
				}
				return ""
			}},
		{Name: "ModifyHangout", Category: "Social", DefaultOn: true,
			Params:      `{"changes": "what changes (somewhere else, later, bring someone, skip something)"}`,
			Description: "Change the outing you proposed, as {{ player.name }} asks (a different place, another time, someone else along). Not a new plan: the same one, changed.",
			Effect:      "your plan is updated", When: "you proposed an outing and they want it different (2.2.41)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return latestPlan(n.Key) != nil },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				if p := latestPlan(n.Key); p != nil && strings.TrimSpace(prm["changes"]) != "" {
					hgMu.Lock()
					p.Prefs = strings.TrimSpace(p.Prefs + "; changed: " + prm["changes"])
					p.Created = time.Now()
					hgMu.Unlock()
				}
				return ""
			}},
		{Name: "CancelHangout", Category: "Social", DefaultOn: true,
			Params:      `{"reason": "why"}`,
			Description: "{{ player.name }} wants to call off or end the outing (or put it off). No hard feelings: it just ends.",
			Effect:      "the outing ends (time really spent together still counts a little)", When: "planning or on an outing (2.2.41)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				_, busy := activeHangoutOf(n.Key)
				return busy || latestPlan(n.Key) != nil
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				// (2.2.46) only when YOU call it off: Tanya, brought along to meet you, ended the outing herself
				// ("he's being weird") when you called her by the wrong name. Someone who agreed to a hangout
				// doesn't walk out on it.
				said, at := lastPlayerLineTo(firstNonEmpty(n.ID, n.Key))
				asked := hangoutPlayerEnds(said) || (said != "" && latestPlan(n.Key) != nil && hangoutSaysNo(said)) // a plan not agreed yet: a "no" is enough
				if !asked || time.Since(at) > 3*time.Minute {
					docWrite("guardrail", fmt.Sprintf("%s tried to call off the hangout (%q) without %s asking: kept on", n.Name, prm["reason"], playerName()))
					return ""
				}
				if p := latestPlan(n.Key); p != nil {
					hgMu.Lock()
					p.Status, p.Why = "cancelled", firstNonEmpty(prm["reason"], "called off")
					hgMu.Unlock()
					return ""
				}
				if q, ok := activeHangoutOf(n.Key); ok {
					_, _ = cancelQuest(q.ID, firstNonEmpty(prm["reason"], "called off"))
				}
				return ""
			}},
	}
}

func init() { actionDefs = append(actionDefs, hangoutActions()...) }

// ---------------------------------------------------------------- (2.2.46) joining you

// hangoutJoinLoop: everyone on an outing becomes your companion the moment you're within 15 m of them (you on
// foot or slow): the first part of any hangout, without having to ask them along. You walked up to Debbie at the
// bar for "Drinks with Tanya" and had to say "let's go" first. They're let go again when the outing ends (unless
// they were already your companions before it).
func hangoutJoinLoop() {
	for {
		time.Sleep(2 * time.Second)
		if !isConnected() || !gameActive() {
			continue
		}
		hangoutJoinTick(currentWorld())
	}
}

const hangoutJoinM = 15

func hangoutJoinTick(s *Snapshot) {
	if s == nil || s.Player.Wanted > 0 || (s.Player.Veh && s.Player.Speed > 3) {
		return
	}
	type join struct{ qid, key, title string }
	var joins []join
	questMu.Lock()
	for _, q := range questsSortedLocked() {
		if q.Hangout == nil || q.Status != QInProgress {
			continue
		}
		for _, k := range append([]string{q.Hangout.Organizer}, q.Hangout.Participants...) {
			joins = append(joins, join{q.ID, k, q.Title})
		}
	}
	questMu.Unlock()
	for _, j := range joins {
		n := npcSnapshot(entOf(j.key))
		if n.ID == "" || n.Deceased || n.Following || n.Guard || n.Police {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead || p.Combat || p.Flee || s.distToPlayer(p) > hangoutJoinM {
			continue
		}
		act("bodyguard", n, "", "")
		setFollowing(n.ID, true, true)
		questMu.Lock()
		if q := questByID[j.qid]; q != nil && q.Hangout != nil && indexOf(q.Hangout.Joined, j.key) < 0 {
			q.Hangout.Joined = append(q.Hangout.Joined, j.key)
			saveQuestsLocked()
		}
		questMu.Unlock()
		docWrite("quests", fmt.Sprintf("%s: %s is with you now (within %d m): your companion for the outing", j.title, n.Name, hangoutJoinM))
		emitEvent("follower_changed", map[string]any{"following": true, "hangout": j.qid}, n.Key, "player", EmitOpts{Text: n.Name + " is with " + playerName() + " for the outing", ShortLived: true})
	}
}

// hangoutLetGo: the companions an outing made go back to their own lives (not out of your car while you drive).
// (2.2.52) each says goodbye first (a leaving remark about the time they had), then goes: they just walked off.
func hangoutLetGo(keys []string) {
	for _, k := range keys {
		n := npcSnapshot(entOf(k))
		if n.ID == "" || n.Deceased || !n.Following {
			continue
		}
		hangoutGoodbye(n)
		act("stop_following", n, "", "")
		setFollowing(n.ID, false, false)
		markDismissed(n.ID)
		dropTalk(n.ID)
		docWrite("quests", n.Name+": the outing is over: back to their own day")
		go func(key, id string) {
			time.Sleep(6 * time.Second)
			waitForDropOff(key, id)
			if f := npcSnapshot(key); !f.Following && !f.Guard && !f.Deceased {
				leaveByCar(f)
			}
		}(n.Key, n.ID)
	}
}

// hangoutWithYou (2.2.46): this person on an outing is with you already: following you (your companion) or
// within 15 m.
func hangoutWithYou(s *Snapshot, key string) bool {
	n := npcSnapshot(entOf(key))
	if n.ID == "" || n.Deceased {
		return false
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Dead {
		return false
	}
	return s.distToPlayer(p) <= hangoutJoinM || (n.Following && s.distToPlayer(p) <= 60)
}

// hangoutWithNow (2.2.46): the giver is with the player right now: no step to meet or pick them up.
func hangoutWithNow(s *Snapshot, g NPC) string {
	if s == nil || g.Key == "" || !hangoutWithYou(s, g.Key) {
		return ""
	}
	return fmt.Sprintf("- %s is WITH %s right now: no step to meet or pick up %s (start with going somewhere together, or with meeting the others).\n", g.Name, playerName(), g.Name)
}

// hangoutAddPerson (2.2.49): someone joins the plan, or the outing under way.
func hangoutAddPerson(n NPC, key, name, vnid string) {
	if key == "" {
		return
	}
	if p := latestPlan(n.Key); p != nil {
		hgMu.Lock()
		if indexOf(p.Participants, firstNonEmpty(vnid, key)) < 0 {
			p.Participants = append(p.Participants, firstNonEmpty(vnid, key))
		}
		hgMu.Unlock()
		return
	}
	if q, ok := activeHangoutOf(n.Key); ok {
		questMu.Lock()
		if qq := questByID[q.ID]; qq != nil && qq.Hangout != nil && indexOf(qq.Hangout.Participants, key) < 0 {
			qq.Hangout.Participants = append(qq.Hangout.Participants, key)
			if qq.Hangout.Names == nil {
				qq.Hangout.Names = map[string]string{}
			}
			qq.Hangout.Names[key] = name
			saveQuestsLocked()
		}
		questMu.Unlock()
	}
}

// hangoutGoodbye (2.2.52): a short goodbye to the player, said before they leave (waited for, up to 15 s).
func hangoutGoodbye(n NPC) {
	if !isConnected() {
		return
	}
	trig := "(The outing with " + playerName() + " is over and you're heading off now. Say goodbye to them in your own voice: a short leaving remark about the time you had, maybe when you'll see them again.)"
	said := make(chan struct{}, 1)
	requestSpeak(P1Directed, "hangout-bye-"+n.ID, trig, 0, func(t *SpeechTurn) {
		npcRespondT(n.ID, "player", trig, 1, t)
		said <- struct{}{}
	})
	select {
	case <-said:
	case <-time.After(15 * time.Second):
		return
	}
	for t0 := time.Now(); time.Since(t0) < 10*time.Second && pedSpeakingNow(n.ID); time.Sleep(300 * time.Millisecond) {
	}
}
