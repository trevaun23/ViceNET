package main

// (2.2.41) Hangout templates and the dashboard's "Plan a hangout".
//
// A template is a ready shape for an outing: its steps (hangout steps only, five at most) and what it's about.
// IntelEngine fills in the real places, people and words for the person who organises it, and the steps must come
// back exactly as the template has them. Used from the dashboard (Missions & Hangouts > Hangouts), and now and
// then for a friend's invitation.
//
// The dashboard can start one now (the organiser and you meet up, or they're with you already) or have the organiser
// text you an invitation (Accept / Deny / Deny (Silent)).

import (
	"errors"
	"math"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"time"
)

type hangoutTemplate struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Activity string   `json:"activity"`
	Tier     string   `json:"tier"`
	Steps    []string `json:"steps"`
	Seed     string   `json:"seed"`
}

var hangoutTemplates = []hangoutTemplate{
	{"coffee_catchup", "Coffee catch-up", "coffee", "short", []string{"MeetGroup", "PurchaseRefreshments", "SpendTimeTogether"}, "A low-key catch-up over coffee at a café: meet there, get something, sit and talk a while."},
	{"grab_a_bite", "Grab a bite", "dining", "outing", []string{"CollectParticipants", "PurchaseRefreshments", "SpendTimeTogether", "DropOffParticipants"}, "Pick them up, get food somewhere they like (a diner, a taco stand, a burger joint), eat together, take them home."},
	{"beach_day", "Beach day", "beach", "outing", []string{"CollectParticipants", "SpendTimeTogether", "PurchaseRefreshments", "DropOffParticipants"}, "An afternoon at a real beach: pick them up, hang out on the sand, grab drinks or snacks nearby, take them home."},
	{"night_out", "Night out", "nightlife", "extended", []string{"CollectParticipants", "SpendTimeTogether", "SpendTimeTogether", "DropOffParticipants"}, "A night out: pick them up, drinks at a bar, then a club or a second spot, then home. The first time together is drinks, the second nightlife."},
	{"scenic_drive", "Scenic drive", "scenic", "outing", []string{"CollectParticipants", "GoToLocation", "SpendTimeTogether", "DropOffParticipants"}, "A drive somewhere with a view (a viewpoint, the waterfront, a pier): pick them up, drive out, take it in together, drive back."},
	{"shopping_trip", "Shopping trip", "shopping", "outing", []string{"MeetGroup", "SpendTimeTogether", "PurchaseRefreshments"}, "Meet at a shopping area, browse the shops together, then grab something to drink."},
	{"meet_the_crew", "Meet the crew", "drinks", "outing", []string{"MeetGroup", "IntroduceNPCs", "SpendTimeTogether"}, "The organiser's friends are out somewhere: meet the group, bring two of them together who should know each other (the IntroduceNPCs step: the organiser and a friend, or two friends), then drinks together."},
	{"chill_session", "Chill session", "relax", "short", []string{"MeetGroup", "SpendTimeTogether"}, "Nothing planned: meet somewhere relaxed (a park, a bench by the water, a lounge) and just hang out."},
	{"celebration", "Celebration", "dining", "celebration", []string{"CollectParticipants", "SpendTimeTogether", "SpendTimeTogether", "DropOffParticipants"}, "Something to celebrate (a birthday, a new job, a win): pick them up, a proper dinner, then drinks or a club, then home."},
}

func hangoutTemplateByID(id string) (hangoutTemplate, bool) {
	for _, t := range hangoutTemplates {
		if t.ID == id {
			return t, true
		}
	}
	return hangoutTemplate{}, false
}

func randomHangoutTemplate() (hangoutTemplate, bool) {
	if len(hangoutTemplates) == 0 {
		return hangoutTemplate{}, false
	}
	return hangoutTemplates[rand.Intn(len(hangoutTemplates))], true
}

// checkHangoutTemplates: every template uses hangout steps the game can check, five at most.
func checkHangoutTemplates() error {
	for _, t := range hangoutTemplates {
		if len(t.Steps) < 1 || len(t.Steps) > 5 {
			return errors.New(t.ID + ": 1 to 5 steps")
		}
		for _, st := range t.Steps {
			if !hangoutAllowed[st] {
				return errors.New(t.ID + ": " + st + " isn't a hangout step")
			}
			if h := objHandlers[st]; h == nil || !h.supported() {
				return errors.New(t.ID + ": " + st + " can't be checked in the game")
			}
		}
	}
	return nil
}

// planHangoutFromDashboard: mode "start" (it's on now) or "invite" (they text you an invitation).
func planHangoutFromDashboard(orgID, tpl, activity, prefs, mode string, friends []string) (*hangoutPlan, error) {
	g, ok := apiPerson(orgID)
	if !ok || g.Key == "" {
		return nil, errors.New("no such person")
	}
	if g.Deceased {
		return nil, errors.New(g.Name + " is dead")
	}
	if _, busy := activeHangoutOf(g.Key); busy {
		return nil, errors.New(g.Name + " is already on a hangout with you")
	}
	if mode == "invite" {
		if _, err := contactKey(g.Key); err != nil {
			return nil, errors.New(g.Name + " can't text you (you don't have their number)")
		}
	}
	var people []string
	for _, f := range friends {
		if p, ok := apiPerson(f); ok && p.Key != "" && p.Key != g.Key {
			people = append(people, firstNonEmpty(p.VNID, p.Key))
		}
	}
	switch tpl {
	case "random":
		if t, ok := randomHangoutTemplate(); ok {
			tpl = t.ID
		}
	case "":
	default:
		if _, ok := hangoutTemplateByID(tpl); !ok {
			return nil, errors.New("no such template: " + tpl)
		}
	}
	if t, ok := hangoutTemplateByID(tpl); ok && activity == "" {
		activity = t.Activity
	}
	text := "(planned from the dashboard: " + firstNonEmpty(activity, "something fun together") + ")"
	p := newHangoutPlan(g, text, activity, prefs, people)
	hgMu.Lock()
	p.Template = tpl
	p.Phone = !organiserNearPlayer(g)
	if mode == "invite" {
		p.Why, p.Phone = "npc:dashboard", true
	} else {
		p.Why = "dashboard"
	}
	hgMu.Unlock()
	if mode == "invite" {
		go friendInviteWith(g, p)
	} else {
		go buildHangoutQuest(p.ID, true)
	}
	docWrite("quests", "hangout planned from the dashboard: "+g.Name+" ("+mode+", template "+firstNonEmpty(tpl, "none")+")")
	return p, nil
}

func organiserNearPlayer(g NPC) bool {
	s := currentWorld()
	if s == nil || g.ID == "" {
		return false
	}
	p, ok := s.ped(g.ID)
	return ok && !p.Dead && math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) < 40
}

type hangoutPlanView struct {
	ID        string    `json:"id"`
	Organizer string    `json:"organizer"`
	Name      string    `json:"name"`
	Text      string    `json:"text"`
	Activity  string    `json:"activity,omitempty"`
	Template  string    `json:"template,omitempty"`
	When      string    `json:"when,omitempty"`
	ByText    bool      `json:"by_text"`
	Status    string    `json:"status"`
	Why       string    `json:"why,omitempty"`
	QuestID   string    `json:"quest_id,omitempty"`
	Created   time.Time `json:"created"`
}

func hangoutPlansView() []hangoutPlanView {
	hgMu.Lock()
	defer hgMu.Unlock()
	var out []hangoutPlanView
	for _, p := range hgPlans {
		out = append(out, hangoutPlanView{p.ID, p.Organizer, p.Name, p.Text, p.Activity, p.Template, p.When, p.Phone, p.Status, p.Why, p.QuestID, p.Created})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	if len(out) > 30 {
		out = out[:30]
	}
	return out
}

func apiHangouts(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("GET /api/v1/hangouts", func(w http.ResponseWriter, r *http.Request) {
		ok(w, map[string]any{"templates": hangoutTemplates, "plans": hangoutPlansView(), "templates_ok": checkHangoutTemplates() == nil})
	})
	h("POST /api/v1/hangouts", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Organizer    string   `json:"organizer"`
			Template     string   `json:"template"` // an id, "random" or ""
			Activity     string   `json:"activity"`
			Participants []string `json:"participants"`
			Preferences  string   `json:"preferences"`
			Mode         string   `json:"mode"` // start | invite
		}
		if readJSON(r, &in) != nil || strings.TrimSpace(in.Organizer) == "" {
			fail(w, 400, `{"organizer": "a person", "mode": "start" | "invite", "template": "id" | "random" | "", "activity", "participants": [...], "preferences"}`)
			return
		}
		if in.Mode != "invite" {
			in.Mode = "start"
		}
		if !C().QuestsEnabled {
			fail(w, 409, "Missions & Hangouts are turned off")
			return
		}
		p, err := planHangoutFromDashboard(in.Organizer, in.Template, strings.TrimSpace(in.Activity), strings.TrimSpace(in.Preferences), in.Mode, in.Participants)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, map[string]any{"plan": p.ID, "mode": in.Mode, "note": "IntelEngine is writing it (a few seconds); its state is under Plans"})
	})
}
