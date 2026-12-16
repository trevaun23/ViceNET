package main

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// 2.0.6: what NPCs know about what's happening to the player and to themselves:
//   - the player picking someone up / putting them down, being pulled out of a car, busted, wasted;
//   - a gun pointed at them (by the player or by another NPC): they respond at once;
//   - their own health (what hurts, no running), unconscious = only groans;
//   - coming back to the player after being away: a greeting first;
//   - not getting stuck on one topic, and words everyone's using lately.

var (
	psMu      sync.Mutex
	aimedAt   = map[string]time.Time{} // target -> last gun-pointed reaction
	hurtWhere = map[string]string{}    // npc id -> what hurts (from what happened to them)
)

func detectPlayerState(prev, cur *Snapshot) {
	notePlayerCar(cur) // (2.0.83)
	pl, pp := cur.Player, prev.Player
	// carrying
	if pl.Carry != pp.Carry {
		if pl.Carry != "" {
			id := pl.Carry
			addEventData(cur, "player_picked_up", "carry-"+id, 10*time.Second, 3, playerName()+" picked up "+npcName(id)+" and is carrying them", pl.X, pl.Y, pl.Z, []string{"player", id}, false, map[string]any{"target": id})
			addMemory(id, playerName()+" picked you up and carried you.")
			speakIfAwake(cur, id, "("+playerName()+" just picked you up and is carrying you. React right now.)")
		}
		if pp.Carry != "" {
			id := pp.Carry
			addEventData(cur, "player_put_down", "drop-"+id, 10*time.Second, 2, playerName()+" put "+npcName(id)+" down", pl.X, pl.Y, pl.Z, []string{"player", id}, false, map[string]any{"target": id})
			addMemory(id, playerName()+" put you down.")
			speakIfAwake(cur, id, "("+playerName()+" just put you down after carrying you. React right now.)")
		}
	}
	// busted / wasted
	if pl.Arr && !pp.Arr {
		addEventData(cur, "player_busted", "busted", time.Minute, 5, playerName()+" got arrested by the police (busted)", pl.X, pl.Y, pl.Z, []string{"player"}, true, map[string]any{"stars": pp.Wanted})
		companionsReact(cur, "(The police just arrested "+playerName()+": busted. React out loud right now.)")
		go regroupAfterRespawn("busted", pl.X, pl.Y)
	}
	if pl.PDead && !pp.PDead {
		addEventData(cur, "player_wasted", "wasted", time.Minute, 5, playerName()+" went down (wasted)", pl.X, pl.Y, pl.Z, []string{"player"}, true, nil)
		companionsReact(cur, "("+playerName()+" just went down, badly hurt or dead: wasted. React out loud right now.)")
		go regroupAfterRespawn("wasted", pl.X, pl.Y)
	}
	// an NPC pointing a gun at another NPC
	for _, p := range cur.Peds {
		if p.Dead || !p.Aimg || p.Tgt == "" || p.Tgt == "player" {
			continue
		}
		if t, ok := cur.ped(p.Tgt); ok && t.Human && !t.Dead {
			gunPointedAt(t, p.ID)
		}
	}
}

// speakIfAwake: they say something, unless they're dead (an unconscious one only groans: npcRespondT).
func speakIfAwake(s *Snapshot, id, trig string) {
	if p, ok := s.ped(id); !ok || p.Dead || !p.Human {
		return
	}
	go requestSpeak(P2Urgent, "state", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
}

func companionsReact(s *Snapshot, trig string) {
	for _, p := range s.Peds {
		if (p.Follower || p.Guard) && !p.Dead && s.distToPlayer(p) < nearbyR()+3 {
			id := p.ID
			go requestSpeak(P2Urgent, "state", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
			return
		}
	}
}

// gunPointedAt (2.0.6): someone has a gun pointed at them: they respond out loud right away (once a minute).
func gunPointedAt(t Ped, by string) {
	psMu.Lock()
	if time.Since(aimedAt[t.ID]) < time.Minute {
		psMu.Unlock()
		return
	}
	aimedAt[t.ID] = time.Now()
	psMu.Unlock()
	who := playerName()
	tgt := "player"
	if by != "player" {
		who, tgt = npcName(by), by
		addMemory(t.ID, who+" pointed a gun at you.")
	}
	trig := fmt.Sprintf("(%s is pointing a gun right at you. Respond right now, the way you really would: freeze, beg, hands up, talk them down, or threaten back.)", who)
	if t.Follower || t.Guard {
		trig = fmt.Sprintf("(%s is pointing a gun at you, your own companion. Respond right now.)", who)
	}
	id := t.ID
	go requestSpeak(P2Urgent, "gun-pointed", trig, 0, func(ts *SpeechTurn) { npcRespondT(id, tgt, trig, 1, ts) })
}

func noteHurt(id, where string) {
	psMu.Lock()
	hurtWhere[id] = where
	psMu.Unlock()
}

// healthNote (2.0.6): for their prompt: how hurt they are, what hurts, and that they won't run.
func healthNote(id string) []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	p, ok := s.ped(id)
	if !ok || p.Dead || p.HP <= 0 {
		return nil
	}
	psMu.Lock()
	where := hurtWhere[id]
	psMu.Unlock()
	// (2.0.15) only someone ViceNet SAW get hurt (or really near death): plenty of people spawn below full health,
	// and every one of them was moaning about aches. And it colours the talk; it isn't the topic.
	switch {
	case p.HP < 120 || (where != "" && p.HP < 130):
		if where == "" {
			where = []string{"your ribs and your side", "your leg and your back", "your head and your shoulder"}[len(id)%3]
		}
		return []string{fmt.Sprintf("You're badly hurt (about %d%% health): %s. You don't want to run. Mention it only if it matters right now; don't make every line about the pain.", (p.HP-100)*100/100, where)}
	case where != "" && p.HP < 170:
		return []string{"You got hurt a bit (" + where + "); you'd rather not run. Not worth talking about unless asked."}
	}
	return nil
}

// wantedNote (2.0.6): an ongoing awareness note (like healthNote) of the player's current wanted level, so
// it's part of every line near them, not just a one-off reaction the moment they got busted or wasted.
func wantedNote(speaker string) []string {
	s := currentWorld()
	if s == nil || s.Player.Wanted <= 0 {
		return nil
	}
	if _, _, here := nearPlayer(npcSnapshot(speaker)); !here {
		return nil
	}
	return []string{fmt.Sprintf("%s is currently wanted by the police (%d star%s): cops may show up, it's risky to be seen with them, and it's on your mind.", playerName(), s.Player.Wanted, plural(s.Player.Wanted))}
}

// unconscious (2.0.6): down and barely conscious: no words, only groans.
func unconscious(p Ped) bool {
	if p.Dead {
		return false
	}
	if p.Down || (p.Ragdoll && p.HP > 0 && p.HP < 150) { // (2.0.18) the game says downed
		return true
	}
	// (2.0.34) lying limp for more than 2.5 s (knocked out with health left), and for a while after being downed
	ragMu.Lock()
	defer ragMu.Unlock()
	if t, ok := ragSince[p.ID]; ok && p.Ragdoll && time.Since(t) > 2500*time.Millisecond {
		return true
	}
	return time.Now().Before(koUntil[p.ID]) && p.Ragdoll
}

var (
	ragMu    sync.Mutex
	ragSince = map[string]time.Time{}
	koUntil  = map[string]time.Time{}
)

// noteRagdoll: when each ped went limp (from every snapshot).
func noteRagdoll(p Ped, at time.Time) {
	ragMu.Lock()
	defer ragMu.Unlock()
	if p.Ragdoll && !p.Dead {
		if _, ok := ragSince[p.ID]; !ok {
			ragSince[p.ID] = at
		}
	} else {
		delete(ragSince, p.ID)
	}
	if p.DS == 4 {
		koUntil[p.ID] = at.Add(90 * time.Second)
	}
}

var groans = []string{"*groans* Nnngh...", "*groans*", "Ugh... hhh...", "*coughs* Mmmh...", "Aaah... *wheezes*", "Hnnngh..."}

func groanLine() string { return groans[rand.Intn(len(groans))] }

// ---------------------------------------------------------------- coming back

var (
	awayMu    sync.Mutex
	awaySince = map[string]time.Time{} // follower key -> since when they've been far away / gone
	backAt    = map[string]time.Time{} // follower key -> when they got back
)

// runReturns: every 3 s, followers and companions who were over 100 m away (or out of the game's range) for 20 s
// or more and are now close again greet the player, and know they just got back.
func runReturns() {
	for {
		time.Sleep(3 * time.Second)
		s := currentWorld()
		if s == nil || !gameActive() {
			continue
		}
		for _, n := range allNPCs() {
			if !(n.Following || n.Guard) || n.Key == "" {
				continue
			}
			p, here := s.ped(n.ID)
			far := !here || s.distToPlayer(p) > 100
			awayMu.Lock()
			since, was := awaySince[n.Key]
			if far {
				if !was {
					awaySince[n.Key] = time.Now()
				}
				awayMu.Unlock()
				continue
			}
			if was {
				delete(awaySince, n.Key)
			}
			awayMu.Unlock()
			if was && time.Since(since) > 20*time.Second && here && s.distToPlayer(p) < 15 && !p.Dead {
				awayMu.Lock()
				backAt[n.Key] = time.Now()
				awayMu.Unlock()
				id := n.ID
				trig := "(You just got back to " + playerName() + " after being away for a bit. Greet them first, like people do when they rejoin someone, then if it fits say what you were up to. Don't start on some random topic.)"
				go requestSpeak(P3Reaction, "back", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
			}
		}
	}
}

// backNote: for their prompt, right after they got back, or right after they finished an action.
func backNote(n NPC) []string {
	var out []string
	awayMu.Lock()
	t, ok := backAt[n.Key]
	awayMu.Unlock()
	if ok && time.Since(t) < 90*time.Second {
		out = append(out, "You just got back to "+playerName()+" after being away: greet them before anything else, and don't jump to an unrelated topic.")
	}
	doneMu.Lock()
	l := doneActs[n.Key]
	doneMu.Unlock()
	if len(l) > 0 && time.Since(l[len(l)-1].At) < 2*time.Minute {
		out = append(out, "You just did "+l[len(l)-1].Name+": respond normally to what's being said now; mention what you did only if it fits.")
	}
	return out
}

// ---------------------------------------------------------------- topics and words

var stopWordsVN = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`about after again also always around because been before being could didn doesn don doing going gonna gotta have here into just know like little look maybe more much need never nothing only other really right said should some something still sure take than that their them then there these they thing think this those though through time today tonight want what when where which while with would yeah your you're you'll yours from were will well okay alright make made every even here's that's what's it's i'm don't can't won't didn't there's`) {
		stopWordsVN[w] = true
	}
}

func contentWords(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range grWords(spokenPart(s)) {
		if len(w) < 5 || stopWordsVN[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

// fixationNote (2.0.6): a word (an interest, a topic) in 3 or more of their last 10 lines: drop it.
func fixationNote(n NPC) []string {
	count := map[string]int{}
	k := 0
	for i := len(n.History) - 1; i >= 0 && k < 10; i-- {
		if n.History[i].Speaker != n.Name {
			continue
		}
		k++
		for _, w := range contentWords(n.History[i].Text) {
			count[w]++
		}
	}
	var hot []string
	for w, c := range count {
		if c >= 3 {
			hot = append(hot, w)
		}
	}
	if len(hot) == 0 {
		return nil
	}
	sort.Strings(hot)
	if len(hot) > 4 {
		hot = hot[:4]
	}
	return []string{"You keep coming back to the same thing (" + strings.Join(hot, ", ") + "). Drop it unless " + playerName() + " brings it up: talk about something else, react to what's actually happening."}
}

// Words everyone's been using (2.0.6): distinctive words said by 3+ different people in the last 30 minutes are
// kept (a world memory, saved with the chain) and every NPC is told to stay away from them while they're "hot".
var (
	cwMu  sync.Mutex
	cwUse = map[string]map[string]time.Time{} // word -> speaker -> last used
)

func noteWordsUsed(speaker, line string) {
	cwMu.Lock()
	defer cwMu.Unlock()
	for _, w := range contentWords(line) {
		m := cwUse[w]
		if m == nil {
			m = map[string]time.Time{}
			cwUse[w] = m
		}
		m[speaker] = time.Now()
	}
}

func hotWords() []string {
	cwMu.Lock()
	defer cwMu.Unlock()
	var out []string
	for w, m := range cwUse {
		n := 0
		for sp, t := range m {
			if time.Since(t) > 30*time.Minute {
				delete(m, sp)
				continue
			}
			n++
		}
		if n == 0 {
			delete(cwUse, w)
		} else if n >= 3 {
			out = append(out, w)
		}
	}
	sort.Strings(out)
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func hotWordsNote() []string {
	h := hotWords()
	if len(h) == 0 {
		return nil
	}
	return []string{"Words everyone around here has been using lately (use your own words instead): " + strings.Join(h, ", ") + "."}
}

// (2.0.6) a word going "hot" (3+ speakers within 30 min) also gets written into the memory of everyone
// nearby as a real memory, via storeMemory, instead of only a standing prompt note - so it's recalled the
// normal way (recallMemories), and fades the normal way as it stops being relevant. cwStored tracks which
// words have already been seeded, so the same word isn't re-stored every tick while it's hot.
var cwStored = map[string]time.Time{}

var hotDropOnce sync.Once

func seedHotWordMemories() {
	if !C().HotWordMemories { // (2.0.95) off by default: a setting; the ones stored before go, once
		hotDropOnce.Do(func() {
			if n := dropHotWordMemories(); n > 0 {
				logf("overused-word memories: %d removed (the setting is off)", n)
			}
		})
		return
	}
	hot := hotWords()
	if len(hot) == 0 {
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	cwMu.Lock()
	var fresh []string
	now := time.Now()
	for _, w := range hot {
		if t, ok := cwStored[w]; !ok || now.Sub(t) > 20*time.Minute {
			cwStored[w] = now
			fresh = append(fresh, w)
		}
	}
	cwMu.Unlock()
	if len(fresh) == 0 {
		return
	}
	content := "People have been saying \"" + strings.Join(fresh, "\", \"") + "\" a lot lately. Worth saying it your own way instead of repeating it."
	for _, p := range s.Peds {
		if !p.Human || p.Dead || p.PC != 0 || s.distToPlayer(p) > 60 {
			continue
		}
		storeMemory(p.ID, content, MemoryOpts{Importance: 0.3, Tags: []string{"hot_word"}, Source: "hot_word"})
	}
}

// againstPlayerNow (2.0.9): someone who is against the player right now - fighting them, the game has them
// hating or disliking the player, ViceNet has them down as an enemy, or they're on a visit to hurt the player.
// Such a person never gets "fight on the player's side" (FightAlongsidePlayer).
func againstPlayerNow(p Ped, n NPC) bool {
	if p.Tgt == "player" || relRank(p.Rel) <= -2 {
		return true
	}
	if n.Key != "" {
		if hostileToPlayer(n) {
			return true
		}
		visitMu.Lock()
		v := visits[n.Key]
		hostileVisit := v != nil && v.Hostile && v.State != "failed"
		visitMu.Unlock()
		if hostileVisit {
			return true
		}
	}
	return false
}

// companionCalmNote (2.0.31): a companion has seen the player with a gun plenty: they don't flinch at it.
func companionCalmNote(n NPC) []string {
	if !(n.Following || n.Guard) || n.Captive {
		return nil
	}
	s := currentWorld()
	if s == nil || !(s.Player.Armed || s.Player.Shooting) {
		return nil
	}
	if s.Player.Aim != "" && s.Player.Aim == n.ID {
		return nil // pointed at YOU: that's different
	}
	return []string{"You're out with " + playerName() + " and you're used to them carrying: a gun in their hand doesn't scare or worry you, and you don't make a thing of it (unless they point it at you)."}
}

// transportNote (2.0.34): how they get around. Someone with a car drives (no Ubers, cabs or buses in what they
// say); only the very poor without one talk about buses and rides.
func transportNote(n NPC) []string {
	if n.Car != nil && strings.TrimSpace(n.Car.Name) != "" {
		return []string{"You have your own car (" + strings.TrimSpace(n.Car.Color+" "+n.Car.Name) + ") and drive everywhere: you never wait for an Uber, a cab or a bus, and you don't talk about them."}
	}
	if wealthOf(n, 0) == "low" {
		return []string{"You don't have a car: you get around by bus, on foot or by bumming rides."}
	}
	return []string{"You don't talk about Ubers, cabs or buses: you get around on your own."}
}
