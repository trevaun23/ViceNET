package main

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Stealth (1.6). While the player sneaks, an NPC only knows they're there once the game has them in that
// NPC's sight (facing them, clear line of sight) or the NPC fights them. Until then the NPC's prompts carry no
// name, look, gear or items for the player, in replies, action choices and thoughts; what's done to them
// arrives without the player's name. What they saw before the player hid, they still remember (history and
// memories are untouched).
//
// Speaking while hidden: NPCs in earshot who haven't spotted the player hear the exact words from someone
// out of sight and can answer: the one aimed at or named, else the nearest. If someone who can see the
// player (a follower) heard it too, they answer and the others only react. A whisper reaches the unaware only
// as a whisper, and carries a few metres. Who heard the player's voice in the last few game days recognises it.
// Speaking makes noise (off by default): unaware NPCs near the voice turn to it and may come looking.

var (
	stMu       sync.Mutex
	voiceHeard = map[string][2]time.Time{} // NPC key -> when they last heard the player's voice, and the time before
	sawPlayer  = map[string]time.Time{}    // NPC key -> when they last had the player in sight
)

// playerHidden: stealth is on and the player sneaks.
func playerHidden() bool {
	if !C().Stealth {
		return false
	}
	s := currentWorld()
	return s != nil && s.Player.Stealth
}

// awareOfPlayer: this NPC knows the player is there right now.
func awareOfPlayer(id string) bool {
	if id == "" || id == "player" || !playerHidden() {
		return true
	}
	s := currentWorld()
	p, ok := s.ped(id)
	if !ok {
		return false
	}
	if p.Follower || p.Guard || p.Tgt == "player" || (p.Sees != nil && *p.Sees) {
		return true
	}
	// spotted a moment ago: the game's detection doesn't drop someone the instant they turn away
	stMu.Lock()
	t := sawPlayer[npcKeyOf(id)]
	stMu.Unlock()
	return time.Since(t) < 4*time.Second
}

// noteStealth runs with every snapshot: who has the player in sight now.
func noteStealth(s *Snapshot) {
	if s == nil || !s.Player.Stealth {
		return
	}
	now := time.Now()
	stMu.Lock()
	defer stMu.Unlock()
	for _, p := range s.Peds {
		if (p.Sees != nil && *p.Sees) || p.Tgt == "player" {
			sawPlayer[npcKeyOf(p.ID)] = now
		}
	}
}

func npcKeyOf(id string) string {
	n := npcSnapshot(id)
	if n.Key != "" {
		return n.Key
	}
	return id
}

// gameDays: real time to game days (a game day is 48 real minutes).
func gameDays(d time.Duration) float64 { return d.Minutes() / 48 }

func recognisesVoice(id string) bool {
	stMu.Lock()
	h, ok := voiceHeard[npcKeyOf(id)]
	stMu.Unlock()
	// the line they're hearing right now doesn't count: they knew the voice from before it
	t := h[0]
	if time.Since(t) < 2*time.Minute {
		t = h[1]
		ok = !t.IsZero()
	}
	days := C().VoiceMemoryDays
	if days <= 0 {
		days = 3
	}
	return ok && gameDays(time.Since(t)) <= days
}

func noteVoiceHeard(ids []string) {
	stMu.Lock()
	defer stMu.Unlock()
	for _, id := range ids {
		k := npcKeyOf(id)
		h := voiceHeard[k]
		if time.Since(h[0]) > 2*time.Minute {
			h[1] = h[0] // a new conversation: the last one becomes "before"
		}
		h[0] = time.Now()
		voiceHeard[k] = h
	}
}

// unseenPlayerLabel: how an NPC who hasn't spotted the player refers to them.
func unseenPlayerLabel(id string) string {
	if recognisesVoice(id) {
		return "someone out of sight (you know that voice: " + playerName() + ")"
	}
	return "someone out of sight"
}

// hiddenPlayerInfo: the "player" prompt variable for an NPC who hasn't spotted them: no name, look, gear.
func hiddenPlayerInfo(id string) map[string]any {
	l := unseenPlayerLabel(id)
	return map[string]any{"UUID": "player", "name": l, "isPlayer": true, "__str__": l, "isHidden": true,
		"state": "unseen: you can't see them, you don't know who or what they are", "items": jValue([]string{})}
}

var whisperRe = regexp.MustCompile(`(?i)^\s*(\*whispers?\*|\(whispers?\)|\[whispers?\]|/w\s|whisper:)\s*`)

// splitWhisper: "*whisper* get down" -> ("get down", true).
func splitWhisper(text string) (string, bool) {
	if m := whisperRe.FindStringIndex(text); m != nil {
		return strings.TrimSpace(text[m[1]:]), true
	}
	return text, false
}

// hiddenSpeech decides who answers a line the player says while hidden. It returns the answering NPC and the
// trigger for them, and makes the unaware who only heard it react (and, with noise on, look for the voice).
func hiddenSpeech(s *Snapshot, target, text string, whisper bool) (string, string) {
	r := nearbyR()
	if whisper {
		r = 4
	}
	var aware, unaware, heardWords []Ped
	for _, p := range earshot(s, 12, "") {
		if s.distToPlayer(p) > r {
			continue
		}
		if awareOfPlayer(p.ID) {
			aware = append(aware, p)
		} else {
			unaware = append(unaware, p)
		}
		if !whisper || awareOfPlayer(p.ID) {
			heardWords = append(heardWords, p)
		}
	}
	var ids []string
	for _, p := range heardWords {
		ids = append(ids, p.ID)
	}
	// answering: someone who can see the player first (a follower), then the one aimed at / named, else nearest
	answer := ""
	for _, p := range aware {
		if p.ID == target || answer == "" {
			answer = p.ID
		}
	}
	if answer == "" && len(unaware) > 0 {
		answer = unaware[0].ID
		for _, p := range unaware {
			if p.ID == target {
				answer = p.ID
			}
		}
	}
	// the unaware who don't answer only react: they heard a voice (or a whisper) from nowhere
	for _, p := range unaware {
		if p.ID == answer {
			continue
		}
		heard := fmt.Sprintf("You hear a voice from somewhere out of sight: \"%s\"", text)
		if whisper {
			heard = "You hear someone whispering nearby, out of sight; you can't make out the words."
		}
		addHistory(p.ID, unseenPlayerLabel(p.ID), map[bool]string{true: "(whispering)", false: text}[whisper])
		addMemory(p.ID, "heard "+map[bool]string{true: "someone whispering", false: "a voice"}[whisper]+" nearby without seeing who")
		if C().SpeechNoise {
			go seekVoice(p.ID, whisper)
		}
		_ = heard
	}
	if len(unaware) > 0 {
		label := "a voice from out of sight"
		if whisper {
			label = "a whisper from out of sight"
		}
		emitEvent("unseen_voice", map[string]any{"whisper": whisper}, "", "", EmitOpts{Text: "Someone nearby heard " + label, ShortLived: true, Importance: 2})
	}
	noteVoiceHeard(ids)
	if answer == "" {
		return "", ""
	}
	var trig string
	switch {
	case awareOfPlayer(answer):
		if whisper {
			trig = fmt.Sprintf("%s, hidden, whispers to you: \"%s\". Answer quietly.", playerName(), text)
		} else {
			trig = fmt.Sprintf("%s, hidden, says to you: \"%s\"", playerName(), text)
		}
	case whisper:
		trig = "You hear someone whispering nearby, out of sight; you can't make out the words. You don't know who it is."
	default:
		trig = fmt.Sprintf("A voice from somewhere out of sight says: \"%s\". You can't see who it is.", text)
		if recognisesVoice(answer) {
			trig += " You know that voice: it's " + playerName() + "."
		}
	}
	return answer, trig
}

// seekVoice: speaking makes noise: an unaware NPC turns to the voice and may come to look.
func seekVoice(id string, whisper bool) {
	s := currentWorld()
	p, ok := s.ped(id)
	if !ok || p.Combat || p.Veh {
		return
	}
	r := 15.0
	if whisper {
		r = 4
	}
	if s.distToPlayer(p) > r {
		return
	}
	sendCmd("ACT", "face", id, noID, "")
	if rand.Float64() < 0.4 {
		time.Sleep(1500 * time.Millisecond)
		sendCmd("ACT", "approach", id, noID, "")
	}
}

// hidePlayerName: an event text about what the player did, as the victim knows it: without their name when
// the player is hidden and the victim hasn't spotted them.
func hidePlayerName(text, victim string) string {
	if victim == "" || victim == "player" || !playerHidden() || awareOfPlayer(victim) {
		return text
	}
	return strings.ReplaceAll(text, playerName(), "someone unseen")
}

// ---------------------------------------------------------------- fight sides (1.6)

// fightSides: in a fight, who this NPC is trying to take down, who fights beside them, and who turned on
// them (an ally or a member of their own group now fighting them). "" outside a fight.
func fightSides(s *Snapshot, id string) string {
	if s == nil {
		return ""
	}
	me, ok := s.ped(id)
	if !ok || (!me.Combat && me.Tgt == "") {
		return ""
	}
	name := func(x string) string {
		if x == "player" {
			if !awareOfPlayer(id) {
				return unseenPlayerLabel(id)
			}
			return playerName()
		}
		return npcName(x)
	}
	var b strings.Builder
	if me.Tgt != "" {
		fmt.Fprintf(&b, "You are fighting: %s.", name(me.Tgt))
	}
	var allies, turned, foes []string
	for _, p := range s.Peds {
		if p.ID == id || p.Dead || p.Tgt == "" {
			continue
		}
		switch {
		case p.Tgt == id && (p.Grp == me.Grp && p.Grp != 0 || p.Follower && me.Follower):
			turned = append(turned, name(p.ID))
		case p.Tgt == id:
			foes = append(foes, name(p.ID))
		case me.Tgt != "" && p.Tgt == me.Tgt:
			allies = append(allies, name(p.ID))
		}
	}
	// the player's companions fight on the player's side
	if me.Tgt == "player" {
		for _, p := range s.Peds {
			if (p.Follower || p.Guard) && !p.Dead && p.ID != id {
				foes = append(foes, name(p.ID)+" (with "+name("player")+")")
			}
		}
	}
	if len(foes) > 0 {
		fmt.Fprintf(&b, " Also against you: %s.", strings.Join(dedupe(foes), ", "))
	}
	if len(allies) > 0 {
		fmt.Fprintf(&b, " On your side: %s; don't warn them about themselves or attack them.", strings.Join(dedupe(allies), ", "))
	}
	if len(turned) > 0 {
		fmt.Fprintf(&b, " Turned on you: %s (one of your own, now attacking you).", strings.Join(dedupe(turned), ", "))
	}
	return strings.TrimSpace(b.String())
}

func dedupe(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range l {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
