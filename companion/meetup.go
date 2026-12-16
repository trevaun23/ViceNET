package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// NPC-to-NPC meetups (1.31). When two NPCs who are talking to each other agree to meet somewhere later, the
// plan is between them, not with the player: MeetPlayer / VisitPlayer / PickUpPlayer aren't offered when the
// line is said to another NPC; PlanMeetup is. If the player comes within the meetup radius of the place in the
// hours after the time (Settings), both are put there from their persistent profiles: one walks, the other
// walks along with them. Nobody is spawned when the player isn't around to see it.

type NPCMeetup struct {
	ID      int64     `json:"id"`
	AKey    string    `json:"a_key"`
	AName   string    `json:"a_name"`
	BKey    string    `json:"b_key"`
	BName   string    `json:"b_name"`
	Place   string    `json:"place"`
	X       float64   `json:"x"`
	Y       float64   `json:"y"`
	Z       float64   `json:"z"`
	At      time.Time `json:"at"` // game date and time
	Created time.Time `json:"created"`
	State   string    `json:"state"` // planned | happened | expired | cancelled
	Note    string    `json:"note,omitempty"`
}

var (
	muMu      sync.Mutex
	muList    []*NPCMeetup
	muNextID  int64 = 1
	muLoaded  bool
	dlgTgtMu  sync.Mutex
	dlgTarget = map[string]string{} // speaker id -> who they're talking to right now
)

// playerOnlyActions: plans that are about the player; not offered when the line is said to another NPC.
var playerOnlyActions = map[string]bool{"MeetPlayer": true, "VisitPlayer": true, "PickUpPlayer": true}

// actionsForTarget: the actions that make sense for a line said to target.
func actionsForTarget(acts []*ActionDef, speaker, target string) []*ActionDef {
	toNPC := target != "" && target != "player" && target != "self" && target != "phone"
	dlgTgtMu.Lock()
	if toNPC {
		dlgTarget[speaker] = target
	} else {
		delete(dlgTarget, speaker)
	}
	dlgTgtMu.Unlock()
	out := acts[:0:0]
	for _, a := range acts {
		if toNPC && playerOnlyActions[a.Name] {
			continue
		}
		if !toNPC && a.Name == "PlanMeetup" {
			continue
		}
		out = append(out, a)
	}
	return out
}

func meetupFile() string { return filepath.Join(chainDir(), "npc_meetups.json") }

func muLoad() {
	if muLoaded {
		return
	}
	muLoaded = true
	b, err := os.ReadFile(meetupFile())
	if err != nil {
		return
	}
	var st struct {
		Next    int64
		Meetups []*NPCMeetup
	}
	if json.Unmarshal(b, &st) == nil {
		muList, muNextID = st.Meetups, max(st.Next, 1)
	}
}

func muSaveLocked() {
	if len(muList) > 60 {
		muList = muList[len(muList)-60:]
	}
	b, _ := json.MarshalIndent(map[string]any{"Next": muNextID, "Meetups": muList}, "", " ")
	_ = os.WriteFile(meetupFile(), b, 0o644)
}

func npcMeetups() []NPCMeetup {
	muMu.Lock()
	defer muMu.Unlock()
	muLoad()
	out := make([]NPCMeetup, 0, len(muList))
	for i := len(muList) - 1; i >= 0; i-- {
		out = append(out, *muList[i])
	}
	return out
}

// personaFor: the persistent record of an entity or a name (made persistent if it isn't yet).
func personaFor(idOrName string) (NPC, error) {
	idOrName = strings.TrimSpace(idOrName)
	if idOrName == "" {
		return NPC{}, errors.New("nobody named")
	}
	low := strings.ToLower(idOrName)
	for _, n := range personas() {
		if n.ID == idOrName || n.Key == idOrName || strings.EqualFold(n.Name, idOrName) {
			return n, nil
		}
	}
	for _, n := range personas() {
		if f := strings.ToLower(strings.Fields(n.Name + " x")[0]); len(f) > 2 && (f == low || strings.HasPrefix(low, f+" ")) {
			return n, nil
		}
	}
	// someone in the world right now (by entity, or by name nearby)
	id := idOrName
	if s := currentWorld(); s != nil {
		if _, ok := s.ped(id); !ok {
			id = ""
			for _, p := range s.Peds {
				if strings.EqualFold(npcName(p.ID), idOrName) {
					id = p.ID
					break
				}
			}
		}
	}
	if id == "" {
		return NPC{}, errors.New("no one called " + idOrName)
	}
	if _, err := persistNPC(id, "plans to meet someone"); err != nil {
		return NPC{}, err
	}
	n := npcSnapshot(id)
	if n.VNID == "" {
		return NPC{}, errors.New(n.Name + " couldn't be made persistent")
	}
	return n, nil
}

func planMeetup(a NPC, prm map[string]string) (string, error) {
	with := prm["with"]
	if with == "" {
		dlgTgtMu.Lock()
		with = dlgTarget[a.ID]
		dlgTgtMu.Unlock()
	}
	if with == "" {
		return "", errors.New("meet with whom?")
	}
	if strings.TrimSpace(prm["place"]) == "" || strings.EqualFold(strings.TrimSpace(prm["place"]), "here") && strings.TrimSpace(prm["time"]) == "" {
		return "", errors.New("needs a place and a time")
	}
	now, ok := gameNowT()
	if !ok {
		return "", errors.New("the game isn't connected")
	}
	at, ok := parseWhen(prm["time"], now)
	if !ok {
		return "", errors.New("needs a later time (\"tonight at 9\", \"in two hours\")")
	}
	pl, ok := resolvePlace(prm["place"], a.ID)
	if !ok {
		return "", errors.New("no place called " + prm["place"])
	}
	if a.VNID == "" {
		if pa, err := personaFor(a.ID); err == nil {
			a = pa
		} else {
			return "", err
		}
	}
	b, err := personaFor(with)
	if err != nil {
		return "", err
	}
	if b.Key == a.Key {
		return "", errors.New("can't meet themselves")
	}
	muMu.Lock()
	muLoad()
	for _, m := range muList {
		if m.State == "planned" && ((m.AKey == a.Key && m.BKey == b.Key) || (m.AKey == b.Key && m.BKey == a.Key)) {
			m.State, m.Note = "cancelled", "replaced by a new plan"
		}
	}
	m := &NPCMeetup{ID: muNextID, AKey: a.Key, AName: a.Name, BKey: b.Key, BName: b.Name, Place: pl.Name, X: pl.X, Y: pl.Y, Z: pl.Z, At: at, Created: time.Now(), State: "planned"}
	muNextID++
	muList = append(muList, m)
	muSaveLocked()
	muMu.Unlock()
	addMemory(a.Key, fmt.Sprintf("You and %s planned to meet at %s, %s.", b.Name, pl.Name, whenText(at)))
	addMemory(b.Key, fmt.Sprintf("You and %s planned to meet at %s, %s.", a.Name, pl.Name, whenText(at)))
	return fmt.Sprintf("%s and %s will meet at %s, %s", a.Name, b.Name, pl.Name, whenText(at)), nil
}

func runNPCMeetups() {
	for {
		time.Sleep(3 * time.Second)
		if !gameActive() {
			continue
		}
		s := currentWorld()
		now, ok := gameNowT()
		if s == nil || !ok {
			continue
		}
		c := C()
		radius := c.MeetupRadiusM
		window := time.Duration(c.MeetupWindowH * float64(time.Hour))
		muMu.Lock()
		muLoad()
		var due []*NPCMeetup
		changed := false
		for _, m := range muList {
			if m.State != "planned" {
				continue
			}
			if now.After(m.At.Add(window)) || now.Before(m.At.Add(-24*time.Hour)) && time.Since(m.Created) > 72*time.Hour {
				m.State, m.Note, changed = "expired", "you weren't around", true
				continue
			}
			if !now.Before(m.At) && math.Hypot(s.Player.X-m.X, s.Player.Y-m.Y) <= radius {
				m.State, changed = "happening", true
				due = append(due, m)
			}
		}
		if changed {
			muSaveLocked()
		}
		muMu.Unlock()
		for _, m := range due {
			err := stageMeetup(s, m)
			muMu.Lock()
			if err != nil {
				m.State, m.Note = "expired", err.Error()
			} else {
				m.State, m.Note = "happened", "you came by"
			}
			muSaveLocked()
			muMu.Unlock()
			if err != nil {
				docWrite("meetup", fmt.Sprintf("%s & %s at %s: %v", m.AName, m.BName, m.Place, err))
			}
		}
	}
}

// meetupPed: their entity there (already in the world near the place) or a new one spawned there.
func meetupPed(s *Snapshot, key string, x, y, z float64) (string, error) {
	n, ok := personaByKey(key)
	if !ok {
		return "", errors.New("no persistent record")
	}
	if id, ok := inWorld(s, n); ok {
		if p, ok := s.ped(id); ok && math.Hypot(p.X-x, p.Y-y) < 60 {
			return id, nil
		}
	}
	if n.ModelKey == "" || strings.Trim(n.ModelKey, "0") == "" {
		return "", errors.New(n.Name + "'s look wasn't recorded")
	}
	id, err := spawnPersonAt(n, x, y, z+0.5, 0)
	if err != nil {
		return "", err
	}
	linkEntity(n.Key, id)
	withNPC(n.Key, func(x *NPC) { x.Despawned = false })
	keepAlive(id)
	return id, nil
}

func stageMeetup(s *Snapshot, m *NPCMeetup) error {
	x, y, z := m.X, m.Y, m.Z
	if z == 0 {
		z = s.Player.Z
	}
	// a walkable spot by the road at the place (the place's point can be inside a building)
	if rx, ry, rz, rh, ok := roadNode(x, y, z); ok && math.Hypot(rx-x, ry-y) < 40 {
		hr := rh * math.Pi / 180
		x, y, z = rx+math.Cos(hr)*4.5, ry+math.Sin(hr)*4.5, rz
	}
	a, err := meetupPed(s, m.AKey, x, y, z)
	if err != nil {
		return err
	}
	b, err := meetupPed(s, m.BKey, x+1.5, y+1.5, z)
	if err != nil {
		return err
	}
	sendCmd("ACT", "wander", a, noID, "")
	time.Sleep(600 * time.Millisecond)
	sendCmd("ACT", "tag_along", b, a, "")
	publish("action", m.AName, fmt.Sprintf("%s and %s are out at %s, like they planned", m.AName, m.BName, m.Place), nil)
	addMemory(m.AKey, fmt.Sprintf("You met up with %s at %s as planned.", m.BName, m.Place))
	addMemory(m.BKey, fmt.Sprintf("You met up with %s at %s as planned.", m.AName, m.Place))
	go func() {
		time.Sleep(5 * time.Second)
		trig := fmt.Sprintf("(You're out with %s at %s, like you two planned. Say something to them.)", m.BName, m.Place)
		requestSpeak(P3Reaction, "meetup", trig, 0, func(t *SpeechTurn) { npcRespondT(a, b, trig, 2, t) })
	}()
	return nil
}

func init() {
	actionDefs = append(actionDefs, &ActionDef{Name: "PlanMeetup", Category: "Social", DefaultOn: true,
		Params:      `{"with": "the name of the person you're talking to (or someone else you both know) you'll meet", "place": "where: a business, landmark, street or district", "time": "when, later: \"tonight at 9\", \"in two hours\", \"tomorrow at noon\""}`,
		Description: "Agree with the person you're talking to (not the player) to meet somewhere at a later time. Only when you both actually agreed on it.",
		Effect:      "an NPC-to-NPC plan: if the player is near the place around that time, both are there together",
		When:        "talking to another NPC; not police",
		eligible:    func(p Ped, n NPC, s *Snapshot) bool { return !n.Police && !(n.Following || p.Follower) }, // (2.0.42) not your companions
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			msg, err := planMeetup(n, prm)
			if err != nil {
				publish("action", n.Name, "PlanMeetup: "+err.Error(), nil)
				return ""
			}
			publish("action", n.Name, msg, nil)
			return msg
		}})
}
