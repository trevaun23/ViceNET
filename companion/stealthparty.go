package main

// (2.2.31) Companion stealth awareness and whispering.
//
// One party stealth state, worked out from the game every time it's asked (no AI call):
//   Combat      you or a companion in a real fight: the game's combat AI comes first, nobody whispers
//   Recovering  the 20 s after a fight, while you're still crouched
//   Stealth     you're crouched (the game's ducking state), or you told them to keep quiet ("keep quiet", "sneak
//               with me", "whisper": 10 minutes, or until "you can talk normally")
//   Cautious    you're where the game had someone warn you off (its own trespass warning, 60 m, 15 minutes), or
//               on a gang's ground ViceNet knows of; your own business counts as yours, a public place as public
//   Normal      none of these
// Where you are, for that: Authorized (your place), Public (a shop, restaurant, park...), Restricted (gang ground),
// Unauthorized (warned off), Unknown.
//
// In Stealth or Cautious, companions:
//   - whisper: every line goes out as a whisper (their tone kept: an annoyed whisper, a nervous whisper), whatever
//     tone the model wrote, checked again right before the voice is made; quieter on engines with no whisper
//     (Windows, Piper...), and never the normal-voice audio of the same line (a whisper is its own line)
//   - are heard only within 4 m: their words don't reach anyone further off (dialogue history, memories, the
//     Game Master), and the dialogue event carries no words
//   - say less: background scenes, reactions and NPC-to-NPC chains are held; what you say to them is still
//     answered, and urgent lines still go out
// They don't announce it.

import (
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"time"
)

var (
	quietUntil     atomic.Int64 // unix ms: you told them to keep quiet
	stealthFightAt atomic.Int64 // unix ms: the last fight seen
	stSuppressed   atomic.Int64 // lines held because of stealth
	stLogMu        sync.Mutex
	stLog          []string
)

var (
	quietOnRe  = regexp.MustCompile(`(?i)\b(keep (it )?(quiet|down|it down)|be quiet|stay quiet|quiet down|shh+|sneak with me|stay low|keep your voice down|whisper|hush)\b`)
	quietOffRe = regexp.MustCompile(`(?i)\b(you can talk( normally)?|talk normally|normal voice|stop whispering|we'?re clear|we'?re good now|it'?s safe now)\b`)
)

func stNote(s string) {
	stLogMu.Lock()
	stLog = append(stLog, time.Now().Format("15:04:05")+" "+s)
	if len(stLog) > 80 {
		stLog = stLog[len(stLog)-80:]
	}
	stLogMu.Unlock()
}

// stealthOrder: what the player said, for "keep quiet" / "talk normally".
func stealthOrder(text string) {
	switch {
	case quietOffRe.MatchString(text):
		if quietUntil.Load() > 0 {
			quietUntil.Store(0)
			stNote("you said they can talk normally")
		}
	case quietOnRe.MatchString(text):
		quietUntil.Store(time.Now().Add(10 * time.Minute).UnixMilli())
		stNote("you told them to keep quiet (10 minutes)")
	}
}

// locationAuth: whether the player is allowed where they are.
func locationAuth(s *Snapshot) string {
	if s == nil {
		return "Unknown"
	}
	x, y := s.Player.X, s.Player.Y
	if _, ok := ownBusinessAt(x, y, 45); ok {
		return "Authorized"
	}
	if trespassAt(x, y) {
		return "Unauthorized"
	}
	if gangGroundAt(x, y, "") != "" {
		return "Restricted"
	}
	switch c, _ := placeClassCached(x, y); c {
	case "restaurant", "bar", "nightclub", "clothing", "store", "gas", "beach", "park", "hospital", "bank":
		return "Public"
	}
	return "Unknown"
}

// partyStealthState: the state for the player's party right now.
func partyStealthState() string {
	if !C().CompanionStealth {
		return "Normal"
	}
	s := currentWorld()
	if s == nil {
		return "Normal"
	}
	fight := s.Player.Combat || realFightRecent()
	if !fight {
		for _, p := range s.Peds {
			if (p.Follower || p.Guard) && p.Combat && !p.Dead {
				fight = true
				break
			}
		}
	}
	if fight {
		stealthFightAt.Store(time.Now().UnixMilli())
		return "Combat"
	}
	since := time.Since(time.UnixMilli(stealthFightAt.Load()))
	if s.Player.Stealth && since < 20*time.Second {
		return "Recovering"
	}
	if s.Player.Stealth || time.Now().UnixMilli() < quietUntil.Load() {
		return "Stealth"
	}
	switch locationAuth(s) {
	case "Unauthorized", "Restricted":
		return "Cautious"
	}
	return "Normal"
}

// stealthWhisper: this speaker's lines go out as whispers now (a companion, the party discreet).
func stealthWhisper(id string) bool {
	if id == "" || id == "player" || !isCompanionID(id) || speakerInVehicle(id) { // (2.2.42) never in a car
		return false
	}
	switch partyStealthState() {
	case "Stealth", "Cautious", "Recovering":
		return true
	}
	return false
}

// stealthHolds: a line of this priority waits out the stealth (background scenes, reactions, chains).
func stealthHolds(prio int, key string) bool {
	switch partyStealthState() {
	case "Stealth", "Cautious", "Recovering":
	default:
		return false
	}
	if prio == P3Reaction || prio == P4Continuation || (prio == P1Directed && key == "gm") {
		stSuppressed.Add(1)
		return true
	}
	return false
}

// stealthTone: the tone a whispered line is made with: the whisper, carrying their mood.
func stealthTone(tone string) string {
	switch normTone(tone) {
	case "", "neutral", "whispering", "hushed", "quiet":
		return "whispering"
	case "shouting":
		return "whisper:angry"
	}
	return "whisper:" + normTone(tone)
}

// stealthNote: for a companion's prompt while the party is discreet.
func stealthNote(n NPC) []string {
	if !isCompanionNPC(n) || speakerInVehicle(n.ID) { // (2.2.42) in a car they talk normally
		return nil
	}
	switch partyStealthState() {
	case "Stealth", "Recovering":
		return []string{"You're sneaking with " + playerName() + ": everything you say is whispered. Keep it short and to the point, nothing loud, no laughing, no small talk. Don't say that you're whispering or sneaking."}
	case "Cautious":
		return []string{"You and " + playerName() + " are somewhere you shouldn't be: keep your voice down (you whisper), keep it short, stay alert."}
	}
	return nil
}

func webStealth(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/stealth", func(w http.ResponseWriter, r *http.Request) {
		s := currentWorld()
		out := map[string]any{"state": partyStealthState(), "location": locationAuth(s), "suppressed": stSuppressed.Load(),
			"whisper_radius_m": 4, "quiet_ordered": time.Now().UnixMilli() < quietUntil.Load()}
		if s != nil {
			out["player_crouched"] = s.Player.Stealth
			var comps []map[string]any
			for _, p := range s.Peds {
				if p.Follower || p.Guard {
					comps = append(comps, map[string]any{"id": p.ID, "name": npcName(p.ID), "in_combat": p.Combat, "whispers": stealthWhisper(p.ID)})
				}
			}
			out["companions"] = comps
		}
		stLogMu.Lock()
		out["log"] = append([]string(nil), stLog...)
		stLogMu.Unlock()
		writeJSON(w, out)
	})
}

// speakerInVehicle (2.2.42): they're in a car (or on a bike) right now. Nobody whispers in a car: there's no one to
// hide from in there, and the party's stealth or caution outside doesn't carry into it.
func speakerInVehicle(id string) bool {
	if id == "" || id == "player" {
		return false
	}
	s := currentWorld()
	if s == nil {
		return false
	}
	p, ok := s.ped(id)
	return ok && p.Veh && !p.Dead
}
