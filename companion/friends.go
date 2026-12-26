package main

import (
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Bring a friend (1.23): an NPC calls over (or brings along to a visit) a friend: a new ped who spawns next to
// them and follows them. The friend's model is picked from the game's ped models by what was asked for, in
// this order: the sex (exact), then the age group, then the rest (style, money). "One of your girlfriends" from
// a young woman: a young woman; "one of your older sugar daddies": a man one age group older (y -> m, m -> o)
// with money. Some variety: the same style isn't required (the same model can come up too).

type friendWant struct {
	gender string // m / f
	age    string // y / m / o
	style  string
	wealth string
}

// friendWantFrom: what the request asks for, starting from the NPC's own model.
func friendWantFrom(base, ask string) friendWant {
	pp := parseModelName(base)
	w := friendWant{}
	switch pp.Gender {
	case "male":
		w.gender = "m"
	case "female":
		w.gender = "f"
	}
	w.age = map[string]string{"young": "y", "middle-aged": "m", "older": "o"}[pp.Age]
	w.style, w.wealth = pp.Style, pp.Wealth
	l := " " + strings.ToLower(ask) + " "
	has := func(ws ...string) bool {
		for _, x := range ws {
			if strings.Contains(l, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("girlfriend", " girl", "woman", "women", "female", "lady", "ladies", "sister", "mom", "aunt", " gal", "chick", "wife", "her "):
		w.gender = "f"
	case has("boyfriend", " boy", " guy", " man ", " men ", "male", " dude", " bro", "brother", "homie", "daddy", "dad", "uncle", "husband", " him "):
		w.gender = "m"
	}
	older := func(a string) string { return map[string]string{"y": "m", "m": "o", "o": "o", "": "m"}[a] }
	younger := func(a string) string { return map[string]string{"o": "m", "m": "y", "y": "y", "": "y"}[a] }
	switch {
	case has("older", " old ", "sugar daddy", "sugar daddies", "sugar mama", "mature", "grandpa", "grandma", "senior"):
		w.age = older(w.age)
	case has("younger", " young ", "college", " kid"):
		w.age = younger(w.age)
	}
	switch {
	case has("sugar", "rich", "wealthy", "loaded", "baller"):
		w.wealth = "high"
	case has("broke", "homeless", "poor"):
		w.wealth = "low"
	}
	for _, st := range []string{"tourist", "beach", "gym", "business", "formal", "party", "club", "casual", "hipster", "golf", "surfer"} {
		if has(st) {
			w.style = st
		}
	}
	return w
}

// pickFriendModel: a model name for the friend ("" none).
func pickFriendModel(base, ask string) string {
	w := friendWantFrom(base, ask)
	loadModelNames()
	modelMu.Lock()
	names := make([]string, 0, len(modelNames))
	for _, m := range modelNames {
		names = append(names, m.Name)
	}
	modelMu.Unlock()
	type sc struct {
		name  string
		score float64
	}
	var cands []sc
	for _, nm := range names {
		l := strings.ToLower(nm)
		if !strings.HasPrefix(l, "a_") || isAnimalModel(l) {
			continue
		}
		f := strings.Split(l, "_")
		if len(f) < 4 {
			continue
		}
		if w.gender != "" && f[1] != w.gender {
			continue // the sex is never wrong
		}
		pp := parseModelName(l)
		s := 0.0
		age := map[string]string{"young": "y", "middle-aged": "m", "older": "o"}[pp.Age]
		switch {
		case w.age == "" || age == w.age:
			s += 100
		case (w.age == "y" && age == "m") || (w.age == "o" && age == "m") || (w.age == "m" && age != ""):
			s += 30
		}
		if w.wealth != "" && pp.Wealth == w.wealth {
			s += 20
		}
		if w.style != "" && strings.Contains(l, w.style) {
			s += 15
		}
		if strings.Contains(l, "vagrant") || strings.Contains(l, "homeless") {
			if w.wealth != "low" {
				s -= 60
			}
		}
		s += rand.Float64() * 12 // variety
		cands = append(cands, sc{nm, s})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	k := min(5, len(cands))
	return cands[rand.Intn(k)].name
}

// bringFriend: spawn a friend next to the NPC (ped id), following them. Returns the friend's id.
func bringFriend(n NPC, pedID, ask string) (string, error) {
	return bringFriendNamed(n, pedID, ask, "")
}

// bringFriendNamed (1.28): the friend they talked about ("Jen") is spawned out of sight, behind the camera, and
// walks over: nobody pops into existence in front of the player. They get the name that was used.
func bringFriendNamed(n NPC, pedID, ask, wantName string) (string, error) {
	return bringFriendAt(n, pedID, ask, wantName, nil)
}

// bringFriendAt (2.0.68): at: where the new friend is spawned (nil: out of sight, as before; else right there, and
// they don't walk over: a friend riding in the car is put in it by the caller).
func bringFriendAt(n NPC, pedID, ask, wantName string, at *[3]float64) (string, error) {
	return bringFriendAtMode(n, pedID, ask, wantName, at, false)
}

// bringFriendAtMode: byAction (2.0.96, the BringFriend action): outside, the friend starts out of sight a good way
// off, gets their car, drives over, parks, gets out and then follows whoever called them; inside a building they
// start out of sight further off on foot and come over (running when far), then follow.
func bringFriendAtMode(n NPC, pedID, ask, wantName string, at *[3]float64, byAction bool) (string, error) {
	s := currentWorld()
	if s == nil {
		return "", fmt.Errorf("the game isn't connected")
	}
	p, ok := s.ped(pedID)
	if !ok {
		return "", fmt.Errorf("%s isn't around", n.Name)
	}
	base := n.ModelName
	if base == "" {
		base = modelNameFor(p.MK)
	}
	// (2.2.51) a friend called by name is the sex the name is ("Tasha" never comes as a man)
	if wf := friendFirstName(wantName); wf != "" {
		if m, known := nameSex(wf); known && !strings.Contains(" "+strings.ToLower(ask)+" ", map[bool]string{true: " man ", false: " woman "}[m]) {
			ask = strings.TrimSpace(ask + map[bool]string{true: " man", false: " woman"}[m])
		}
	}
	name := pickFriendModel(base, ask)
	if name == "" {
		return "", fmt.Errorf("no ped model fits %q", ask)
	}
	// out of sight: behind the camera (the player's back), 25-30 m off; then they walk over
	sx, sy, sz := spawnBehind(s, 25+rand.Float64()*5)
	if s.distToPlayer(p) > 40 {
		// the one bringing them is out of sight themselves (a visitor on the way): right next to them
		sx, sy, sz = p.X+1.6, p.Y+1.2, p.Z
	}
	if at != nil {
		sx, sy, sz = at[0], at[1], at[2]
	}
	byCar := false
	if byAction && at == nil {
		if s.Player.Interior == 0 {
			// outside: on a road out of sight, ~150 m off; their car is brought to them there and they drive over
			bx, by, bz := spawnBehind(s, 150)
			if x, y, z, _, ok := roadNode(bx, by, bz); ok {
				bx, by, bz = x, y, z
			}
			sx, sy, sz, byCar = bx, by, bz, true
		} else {
			// inside a building: out of sight further off, on foot (they run over while far)
			sx, sy, sz = spawnBehind(s, 60+rand.Float64()*15)
		}
	}
	id, err := spawnPedAt(modelKeyOf(name), sx, sy, sz, s.Player.H)
	if err != nil && !spawnSurelyNothing(err) {
		// (2.1.11) the spawner may have made them without handing them back ("unknown"): a new person of that model
		// right at the spot is the friend
		time.Sleep(2 * time.Second)
		if w := currentWorld(); w != nil {
			mk := modelKeyOf(name)
			for _, q := range w.Peds {
				if !q.Dead && sameModel(q.MK, mk) && npcSnapshot(q.ID).VNID == "" && (q.X-sx)*(q.X-sx)+(q.Y-sy)*(q.Y-sy) < 100 {
					id, err = q.ID, nil
					break
				}
			}
		}
	}
	if err != nil {
		return "", err
	}
	keepAlive(id)
	// (1.25) the friend becomes a persistent character right away (they used to vanish shortly after showing
	// up): as soon as they're in the game's snapshot they get a record, a ViceNet ID and are kept alive.
	// (2.0.9) wait for their record too, not just the ped: naming them before the record existed silently
	// did nothing, and they came in under a random name ("Lainy" showed up as someone else entirely)
	for t0 := time.Now(); time.Since(t0) < 8*time.Second; time.Sleep(250 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if _, ok := w.ped(id); ok && getNPC(id) != nil {
				break
			}
		}
	}
	wantFirst := friendFirstName(wantName)
	if f := getNPC(id); f != nil && wantFirst != "" && !nameFitsSex(wantFirst, f.Male) {
		docWrite("friend", fmt.Sprintf("%s: the friend who came is a %s, so not %q: their own name", n.Name, map[bool]string{true: "man", false: "woman"}[f.Male], wantFirst))
		wantFirst = "" // (2.2.51) never a name of the other sex on them
	}
	if f := getNPC(id); f != nil && wantFirst != "" {
		// the name the NPC used for them, kept through persisting (KeepFirst)
		withNPC(id, func(x *NPC) {
			x.First = wantFirst
			x.KeepFirst = true
			x.ModelName = name
			applyName(x)
			x.Memories = append(x.Memories, time.Now().Format("Jan 2 15:04")+": "+n.Name+" asked you to come over and you came.")
		})
	} else if f == nil && wantFirst != "" {
		// (2.1.6) not in the game's snapshot yet (a friend who drives over starts ~150 m off): named as soon as
		// their record exists, instead of coming in under a random name
		go nameFriendWhenSeen(id, wantFirst, name, n.Name)
	} else if f != nil {
		// (1.27) a friend doesn't share the first name of who brought them (or anyone else here)
		if taken := firstNamesAround(s, id); taken[strings.ToLower(strings.Fields(f.Name + " x")[0])] {
			for i := uint32(1); i < 40; i++ {
				cand := pickFirstName(seeded(f.Key, "fname")+i*7919, f.Male, p.X, p.Y, f.Group)
				if cand != "" && !taken[strings.ToLower(cand)] {
					withNPC(id, func(x *NPC) {
						if x.GameName == "" {
							x.First = cand
							applyName(x)
						}
					})
					break
				}
			}
		}
		withNPC(id, func(x *NPC) {
			x.ModelName = name
			x.Memories = append(x.Memories, time.Now().Format("Jan 2 15:04")+": You came along with your friend "+n.Name+".")
		})
	}
	if at == nil && byCar {
		go friendDrivesOver(id, pedID) // (2.0.96) by car, then follows
		go friendArrives(id, pedID)
	} else if at == nil {
		friendFollowsHost(id, pedID) // (2.0.94) follows who brought them (a companion's friend: a companion)
		go friendArrives(id, pedID)
	}
	if _, err := persistNPC(id, "came along as "+n.Name+"'s friend"); err != nil {
		logf("BringFriend: making %s persistent: %v", npcName(id), err)
		keepAlive(id)
	}
	learnNumbers(id, pedID)     // friends have each other's numbers (after persisting: the record's key changes)
	if knowsPlayerName(pedID) { // (2.1.5) heard of the player from whoever brought them
		learnPlayerName(id, "heard about them from "+n.Name)
	}
	togMu.Lock()
	togStrong[togKey(id, pedID)] = time.Now().Add(30 * time.Minute)
	togMu.Unlock()
	addMemory(pedID, "You brought your friend "+npcName(id)+" along.")
	publish("action", n.Name, fmt.Sprintf("%s brought a friend: %s (%s)", n.Name, npcName(id), name), nil)
	return id, nil
}

// firstNamesAround: first names of the people near p (and of anyone linked to them), lower case.
func firstNamesAround(s *Snapshot, except string) map[string]bool {
	out := map[string]bool{}
	if s == nil {
		return out
	}
	for _, q := range s.Peds {
		if q.ID == except || !q.Human {
			continue
		}
		if o := npcSnapshot(q.ID); o.Key != "" {
			out[strings.ToLower(strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0])] = true
		}
	}
	return out
}

// friendArrives: once the friend who walked in reaches who brought them, they turn to the player and join the
// conversation (the talk package).
func friendArrives(id, host string) {
	// (2.0.9) followed by record, not by a ped id that was right at the start: someone coming from elsewhere
	// is out of the game's snapshot for a while (and their entity can change when they're spawned for the
	// trip), so not seeing them isn't "gone". Up to 5 minutes; only a dead friend or a host gone 30 s ends it.
	fKey, hKey := memKey(id), memKey(host)
	var hostMissing time.Time
	for i := 0; i < 300; i++ {
		time.Sleep(time.Second)
		w := currentWorld()
		if w == nil {
			continue
		}
		if fKey != "" {
			if e := npcSnapshot(fKey).ID; e != "" {
				id = e
			}
		}
		if hKey != "" {
			if e := npcSnapshot(hKey).ID; e != "" {
				host = e
			}
		}
		f, ok1 := w.ped(id)
		h, ok2 := w.ped(host)
		if ok1 && f.Dead {
			return
		}
		if !ok2 {
			if hostMissing.IsZero() {
				hostMissing = time.Now()
			} else if time.Since(hostMissing) > 30*time.Second {
				return
			}
			continue
		}
		hostMissing = time.Time{}
		if !ok1 {
			continue
		}
		if pedDist(f, h) < 4 || w.distToPlayer(f) < 5 {
			applyTalkPackage(id, "player")
			// (2.0.9) the arrival is said, not silent: the one who asked introduces them, then they say hi -
			// so nobody keeps "waiting for" a friend who's already standing there
			fn, hn := npcName(id), npcName(host)
			addMemory(host, fn+" got here and joined you.")
			addMemory(id, "You got here and joined "+hn+" and "+playerName()+".")
			emitEvent("friend_arrived", map[string]any{"friend": fn, "host": hn}, id, host, EmitOpts{Text: fn + " arrived and joined " + hn, Importance: 2})
			trigH := "(" + fn + ", the friend you asked to come, just walked up and is here now. Greet them and introduce them to " + playerName() + " in one short line. Stop waiting for them: they're here.)"
			requestSpeak(P1Directed, "friend-arrived", trigH, 0, func(t *SpeechTurn) { npcRespondT(host, id, trigH, 1, t) })
			trigF := "(You just got here: " + hn + " asked you to come meet " + playerName() + ". Say hi.)"
			go func() {
				time.Sleep(4 * time.Second)
				requestSpeak(P1Directed, "friend-arrived", trigF, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trigF, 1, t) })
			}()
			return
		}
	}
}

// fetchNamedFriend (1.28): "bring Jen over": Jen is here (someone they know by that name, or anyone with that
// first name close by) -> they walk over, tell her, and come back with her; Jen is someone they know who isn't
// here -> she comes (recalled out of sight); Jen is a friend nobody has met -> a friend by that name walks in
// from out of sight.
func fetchNamedFriend(s *Snapshot, n NPC, name, ask string) string {
	name = strings.TrimSpace(name)
	// (2.2.49) "who" copied from the description ("for a new friend") is no description: the player's own words are
	if a := strings.ToLower(strings.TrimSpace(ask)); a == "" || strings.Contains(a, "new friend") || a == "a friend of yours" || a == "friend" || a == "a friend" {
		if said, at := lastPlayerLineTo(firstNonEmpty(n.ID, n.Key)); said != "" && time.Since(at) < 3*time.Minute {
			ask = said
		}
	}
	// (2.2.49) asked for someone NEW ("a friend I've never met", "another girl like you", "not Ricky"): Debbie called
	// Tanya, and Tanya called Ricky, both people Jason already knew. Someone the player has met (or who's with
	// you already) is never the one who comes then: a new friend does, under the name they said.
	if o, ok := friendByFirst(n, s, name); name != "" && ok && playerHasMet(o) && (wantsNewFriend(n) || saidNotThem(n, strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0])) {
		{
			publish("action", n.Name, "BringFriend: "+playerName()+" asked for someone new, and they know "+o.Name+": a new friend comes instead", nil)
			// a name of their own: another "Ricky" would be taken for the one you know (they're introduced by name
			// when they get there)
			id, err := bringFriendAtMode(n, n.ID, ask, "", nil, true)
			if err != nil {
				publish("action", n.Name, "BringFriend: "+err.Error(), nil)
				return ""
			}
			return n.Name + "'s friend " + npcName(id) + " is coming over"
		}
	}
	// (2.1.11) a name of someone already with you (Kim "bringing" Marisol, who stood right there as your
	// companion) brings nobody: it's a new friend under no name instead
	if f := strings.ToLower(strings.Fields(name + " x")[0]); name != "" {
		for _, q := range s.Peds {
			o := npcSnapshot(q.ID)
			if q.ID == n.ID || q.Dead || o.Key == "" {
				continue
			}
			if strings.ToLower(strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0]) == f && (q.Follower || q.Guard || isCompanionNPC(o) || s.distToPlayer(q) < 15) {
				publish("action", n.Name, "BringFriend: "+o.Name+" is already here: a new friend comes instead", nil)
				name = ""
				break
			}
		}
	}
	first := strings.ToLower(strings.Fields(name + " x")[0])
	if name != "" {
		// here
		var best Ped
		bd := 1e9
		for _, q := range s.Peds {
			if q.ID == n.ID || q.Dead || !q.Human || q.Prot {
				continue
			}
			o := npcSnapshot(q.ID)
			if strings.ToLower(strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0]) != first {
				continue
			}
			if d := s.distToPlayer(q); d < 70 && d < bd {
				best, bd = q, d
			}
		}
		if best.ID != "" {
			if a := actionByName("FetchPerson"); a != nil && actionEnabled("FetchPerson") {
				if msg := a.run(s, n, map[string]string{"target": npcName(best.ID)}); msg != "" {
					return msg
				}
			}
			// no Intel plugin: walk over, tell them, come back together
			go simpleFetch(n, best.ID)
			return n.Name + " goes to get " + npcName(best.ID)
		}
		// someone they know by that name, not here
		for _, k := range append(append([]string{}, n.Numbers...), relationKeys(n)...) {
			o, ok := personaOrNPC(k)
			if !ok || o.VNID == "" || strings.ToLower(strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0]) != first {
				continue
			}
			if msg, err := startVisit(o, n.ID, false, n.Name+" asked you to come over and meet "+playerName()); err == nil {
				go friendArrives(firstNonEmpty(npcSnapshot(o.Key).ID, o.Key), n.ID)
				go followWhenHere(o.Key, n.ID) // (2.0.96) once they've arrived they follow who called them
				return o.Name + " is on the way (" + msg + ")"
			}
		}
	}
	id, err := bringFriendAtMode(n, n.ID, ask, name, nil, true) // (2.0.96) by car (outside), then follows
	if err != nil {
		publish("action", n.Name, "BringFriend: "+err.Error(), nil)
		return ""
	}
	return n.Name + "'s friend " + npcName(id) + " is coming over"
}

func relationKeys(n NPC) []string {
	var out []string
	for _, r := range relationsOf(firstNonEmpty(n.ID, n.Key), 1) {
		if k, _ := r["with"].(string); k != "" && k != "player" {
			out = append(out, k)
		}
	}
	return out
}

// simpleFetch: walk over to them, say something, and both come back to the player.
func simpleFetch(n NPC, target string) {
	sendCmd("ACT", "approach", n.ID, target, "")
	for i := 0; i < 60; i++ {
		time.Sleep(time.Second)
		w := currentWorld()
		if w == nil {
			continue
		}
		a, ok1 := w.ped(n.ID)
		b, ok2 := w.ped(target)
		if !ok1 || !ok2 || a.Combat {
			return
		}
		if pedDist(a, b) < 3 {
			break
		}
	}
	trig := fmt.Sprintf("(You walked over to %s. %s wants to meet them: ask them to come over with you, short.)", npcName(target), playerName())
	requestSpeak(P1Directed, "fetch", trig, 0, func(ts *SpeechTurn) { npcRespondT(n.ID, target, trig, 2, ts) })
	time.Sleep(5 * time.Second)
	sendCmd("ACT", "approach", n.ID, noID, "")
	sendCmd("ACT", "tail", target, n.ID, "")
	addMemory(target, n.Name+" brought you over to meet "+playerName())
	friendArrives(target, n.ID)
}

// friendDrivesOver (2.0.96): the friend gets their car, drives to whoever called them, parks, gets out and then
// follows them. No car to be had: they walk over and follow.
func friendDrivesOver(id, host string) {
	time.Sleep(1500 * time.Millisecond) // their record (and car on record) first
	f := npcSnapshot(id)
	s := currentWorld()
	if s == nil || f.Key == "" {
		friendFollowsHost(id, host)
		return
	}
	h, ok := s.ped(host)
	if !ok {
		friendFollowsHost(id, host)
		return
	}
	fetchOwnCarAndDrive(f, h.X, h.Y, h.Z) // their car, in, drive over, park in front, walk up
	// out of the car and close to the one who called them (or 4 minutes): from then on they follow them
	for t0 := time.Now(); time.Since(t0) < 4*time.Minute; time.Sleep(time.Second) {
		w := currentWorld()
		if w == nil {
			continue
		}
		fid := firstNonEmpty(npcSnapshot(f.Key).ID, id)
		fp, ok1 := w.ped(fid)
		hp, ok2 := w.ped(host)
		if ok1 && fp.Dead {
			return
		}
		if ok1 && ok2 && !fp.Veh && pedDist(fp, hp) < 12 {
			friendFollowsHost(fid, host)
			return
		}
	}
	friendFollowsHost(firstNonEmpty(npcSnapshot(f.Key).ID, id), host)
}

// (2.0.96) BringFriend: once per person every 5 minutes, and they check their phone to call them.
var (
	bringFriendMu   sync.Mutex
	bringFriendLast = map[string]time.Time{}
)

func bringFriendCooling(key string) bool {
	bringFriendMu.Lock()
	defer bringFriendMu.Unlock()
	return time.Since(bringFriendLast[key]) < 5*time.Minute
}

func noteBringFriend(key string) {
	bringFriendMu.Lock()
	bringFriendLast[key] = time.Now()
	bringFriendMu.Unlock()
}

// phoneCallEmote: the stand_cellphone scenario (0xA98783F1, the one that holds the phone; the game plays it for
// men and women alike) for 8 s, on foot only.
func phoneCallEmote(n NPC) {
	if s := currentWorld(); s != nil {
		if p, ok := s.ped(n.ID); ok && !p.Veh && !p.Combat && !p.Dead {
			act("scenario", n, "", fmt.Sprintf("%d:%d", uint32(0xA98783F1), 8000))
		}
	}
}

// followWhenHere (2.0.96): a friend on a visit (they come by car the visit's way) follows whoever called them once
// they're out of the car and close (up to 10 minutes).
func followWhenHere(fKey, host string) {
	for t0 := time.Now(); time.Since(t0) < 10*time.Minute; time.Sleep(2 * time.Second) {
		w := currentWorld()
		if w == nil {
			continue
		}
		fid := npcSnapshot(fKey).ID
		fp, ok1 := w.ped(fid)
		hp, ok2 := w.ped(host)
		if ok1 && fp.Dead {
			return
		}
		if ok1 && ok2 && !fp.Veh && pedDist(fp, hp) < 10 {
			friendFollowsHost(fid, host)
			return
		}
	}
}

// friendFirstName (2.1.6): the first name out of BringFriend's "name" ("Jen", "Jen Ortiz", "my friend Jen",
// "\"Jen\""): the first word that looks like a name; "" when there's none.
func friendFirstName(s string) string {
	skip := map[string]bool{"my": true, "friend": true, "the": true, "a": true, "an": true, "girl": true, "guy": true, "homie": true,
		"cousin": true, "buddy": true, "boy": true, "girlfriend": true, "boyfriend": true, "named": true, "called": true, "her": true, "his": true, "this": true}
	for _, w := range strings.Fields(s) {
		w = strings.Trim(w, "\"'.,!?()[]:;")
		if w == "" || skip[strings.ToLower(w)] {
			continue
		}
		ok := true
		for _, r := range w {
			if !(unicode.IsLetter(r) || r == '-' || r == '\'') {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		rs := []rune(w)
		if strings.ToLower(w) == w || strings.ToUpper(w) == w {
			rs = []rune(strings.ToLower(w)) // "jen", "JEN": Jen; "DeShawn" stays as said
		}
		rs[0] = unicode.ToUpper(rs[0])
		return string(rs)
	}
	return ""
}

// nameFriendWhenSeen (2.1.6): the friend gets the first name they were called by once their record exists (up
// to 2 minutes), and is made persistent under it.
func nameFriendWhenSeen(id, first, model, host string) {
	for t0 := time.Now(); time.Since(t0) < 2*time.Minute; time.Sleep(time.Second) {
		if getNPC(id) == nil {
			continue
		}
		withNPC(id, func(x *NPC) {
			if nameFitsSex(first, x.Male) { // (2.2.51) never a name of the other sex
				x.First = first
				x.KeepFirst = true
			}
			if x.ModelName == "" {
				x.ModelName = model
			}
			applyName(x)
			x.Memories = append(x.Memories, time.Now().Format("Jan 2 15:04")+": "+host+" asked you to come over and you came.")
		})
		if !isPersisted(id) {
			_, _ = persistNPC(id, "came along as "+host+"'s friend")
		}
		docWrite("friends", host+"'s friend is "+npcName(id)+" (the name "+host+" gave them)")
		return
	}
}

// wantsNewFriend (2.2.49): the player's last words to them ask for someone they haven't met.
var newFriendRe = regexp.MustCompile(`(?i)\b(never met|haven'?t met|not met|don'?t know|someone (new|else|different)|somebody (new|else)|new (friend|girl|guy|person|people)|another (friend|girl|guy|one|chick|homie|woman|man)|other (friend|girl|guy)|not (him|her|them|that one)|anyone else|somebody i don'?t know)\b`)

func wantsNewFriend(n NPC) bool {
	said, at := lastPlayerLineTo(firstNonEmpty(n.ID, n.Key))
	return said != "" && time.Since(at) < 3*time.Minute && newFriendRe.MatchString(said)
}

// saidNotThem (2.2.49): the player turned that one down by name ("no not Ricky").
func saidNotThem(n NPC, first string) bool {
	said, at := lastPlayerLineTo(firstNonEmpty(n.ID, n.Key))
	if said == "" || first == "" || time.Since(at) > 3*time.Minute {
		return false
	}
	return regexp.MustCompile(`(?i)\bnot\s+` + regexp.QuoteMeta(first) + `\b`).MatchString(said)
}

// friendByFirst: the person that first name means for them: someone here, or someone they know.
func friendByFirst(n NPC, s *Snapshot, name string) (NPC, bool) {
	first := strings.ToLower(strings.Fields(name + " x")[0])
	same := func(o NPC) bool {
		return strings.ToLower(strings.Fields(firstNonEmpty(o.First, o.Name) + " x")[0]) == first
	}
	if s != nil {
		for _, q := range s.Peds {
			if o := npcSnapshot(q.ID); q.ID != n.ID && o.Key != "" && same(o) && s.distToPlayer(q) < 70 {
				return o, true
			}
		}
	}
	for _, k := range append(append([]string{}, n.Numbers...), relationKeys(n)...) {
		if o, ok := personaOrNPC(k); ok && same(o) {
			return o, true
		}
	}
	return NPC{}, false
}

// playerHasMet: the player has dealt with them before (talked, knows their name, has their number).
func playerHasMet(o NPC) bool {
	if o.Following || o.Guard {
		return true
	}
	r := getRelation(o.Key, "player")
	return r.Contact || r.Interactions > 0 || r.KnowsName["player"] || knowsNameOf("player", firstNonEmpty(o.ID, o.Key))
}
