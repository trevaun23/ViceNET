package main

import (
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Phone plans (1.27): meet-ups and visits wait until they're settled, a group's meet-up is one action for
// everyone who's in (GroupMeet), the same action isn't done twice in a row, directions go on the map, and groups
// talk on their own now and then.

var (
	phoneActMu   sync.Mutex
	phoneActLast = map[string]time.Time{} // npc|action|details -> when
)

func actionSig(key, action string, params map[string]string) string {
	var ks []string
	for k, v := range params {
		if strings.HasPrefix(k, "_") {
			continue
		}
		ks = append(ks, strings.ToLower(k)+"="+strings.ToLower(strings.TrimSpace(v)))
	}
	sort.Strings(ks)
	return key + "|" + strings.ToLower(action) + "|" + strings.Join(ks, ";")
}

// phoneActionDup: the same action with the same details for this person within 10 minutes (a meet-up, a visit
// or a pickup also counts as a duplicate while one is already planned).
func phoneActionDup(key, action string, params map[string]string) bool {
	sig := actionSig(key, action, params)
	phoneActMu.Lock()
	defer phoneActMu.Unlock()
	if t, ok := phoneActLast[sig]; ok && time.Since(t) < 10*time.Minute {
		return true
	}
	phoneActLast[sig] = time.Now()
	switch strings.ToLower(action) {
	case "meetplayer", "visitplayer", "pickupplayer":
		phoneActMu.Unlock()
		pend := pendingMeeting(key) != nil
		phoneActMu.Lock()
		if pend && strings.TrimSpace(params["time"]) == "" {
			return true // something is already planned with them, and this adds nothing new
		}
	}
	return false
}

var nowWords = regexp.MustCompile(`(?i)\b(now|right now|rn|asap|right away|on my way|omw|be (right )?there|coming over|come over|pull up|swing by|tonight|this (afternoon|evening|morning)|in (a|an|\d+) (min|minute|hour|sec)|at \d|\d ?(am|pm)|noon|midnight|tomorrow)\b`)

// missingPlanInfo: why a meet-up or a visit can't be set up yet ("" = it can).
func missingPlanInfo(action string, params map[string]string) string {
	a := strings.ToLower(action)
	if a != "meetplayer" && a != "visitplayer" && a != "groupmeet" {
		return ""
	}
	said := params["time"] + " " + params["_reply"] + " " + params["_player"]
	here := strings.EqualFold(strings.TrimSpace(params["place"]), "here") || strings.EqualFold(strings.TrimSpace(params["where"]), "player")
	if !nowWords.MatchString(said) && !(here && strings.TrimSpace(params["_reply"]) != "") {
		return "no time agreed yet"
	}
	switch a {
	case "meetplayer":
		if strings.TrimSpace(params["place"]) == "" {
			return "no place agreed yet"
		}
	case "groupmeet":
		if strings.TrimSpace(params["where"]) == "" {
			return "no place agreed yet"
		}
		if strings.TrimSpace(params["members"]) == "" {
			return "nobody listed as coming"
		}
	}
	return ""
}

// groupMeet: everyone in the list who's in this group and said they're coming meets the player (where = player)
// or at the place, at the time. One action for the group.
func groupMeet(caller NPC, params map[string]string) string {
	g := groupByKey(params["_group"])
	if g == nil {
		return ""
	}
	in := map[string]bool{}
	for _, m := range g.Members {
		in[m] = true
	}
	gk := groupPrefix + g.ID
	spoke := map[string]bool{}
	for _, m := range thread(gk) {
		if m.From == "npc" && time.Since(m.Time) < 30*time.Minute {
			spoke[m.Who] = true
		}
	}
	var keys []string
	seen := map[string]bool{}
	for _, raw := range strings.FieldsFunc(strings.Trim(params["members"], "[] "), func(r rune) bool { return r == ',' || r == ' ' }) {
		raw = strings.Trim(raw, `"' `)
		if raw == "" {
			continue
		}
		k := ""
		if n, err := contactKey(raw); err == nil {
			k = n.Key
		} else {
			for _, m := range g.Members {
				if strings.EqualFold(strings.Fields(hrtName(m) + " x")[0], raw) {
					k = m
				}
			}
		}
		// only members of this group who have actually written in it lately (they said if they're coming)
		if k != "" && in[k] && !seen[k] && (spoke[k] || k == caller.Key) {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	if !seen[caller.Key] && in[caller.Key] {
		keys = append(keys, caller.Key)
	}
	if len(keys) == 0 {
		return ""
	}
	where := strings.TrimSpace(params["where"])
	var names, done []string
	for _, k := range keys {
		n, ok := personaByKey(k)
		if !ok {
			continue
		}
		if f := npcSnapshot(n.Key); f.Following || f.Guard || n.Following || n.Guard {
			continue // (2.0.42) your companions are already with you: not part of a meet-up
		}
		p := map[string]string{"time": params["time"], "_reply": params["_reply"], "_player": params["_player"], "_group": params["_group"]}
		if k == caller.Key {
			p["bring"] = params["bring"] // (2.0.68) the one setting it up brings their friend
		}
		act := "MeetPlayer"
		if strings.EqualFold(where, "player") || strings.EqualFold(where, "here") || strings.EqualFold(where, "you") {
			act = "VisitPlayer"
		} else {
			p["place"] = where
		}
		if r := runPhoneAction(n, act, p); r != "" {
			done = append(done, n.Name)
		}
		names = append(names, n.Name)
	}
	if len(done) == 0 {
		return ""
	}
	for _, k := range keys {
		addMemory(k, fmt.Sprintf("The group \"%s\" set up a meet-up: %s, %s, with %s.", g.Name, firstNonEmpty(where, "at "+playerName()+"'s"), firstNonEmpty(params["time"], "now"), strings.Join(names, ", ")))
	}
	return fmt.Sprintf("GroupMeet: %s · %s · %s", strings.Join(done, ", "), firstNonEmpty(where, "you"), firstNonEmpty(params["time"], "now"))
}

// giveDirections: the place they named goes on the player's map.
func giveDirections(n NPC, params map[string]string) string {
	s := currentWorld()
	if s == nil || !s.Player.Veh {
		return ""
	}
	pl, ok := resolvePlace(strings.TrimSpace(params["place"]), "")
	if !ok {
		return ""
	}
	if err := setWaypoint(pl.X, pl.Y, pl.Z); err != nil {
		return ""
	}
	addMemory(n.Key, "You gave "+playerName()+" directions to "+pl.Name+".")
	return "GiveDirections: " + pl.Name + " (on your map)"
}

// mentionsPlayer: a group message that @mentions the player (only those notify).
func mentionsPlayer(text string) bool {
	low := strings.ToLower(text)
	first := strings.ToLower(strings.Fields(playerName() + " x")[0])
	return strings.Contains(low, "@"+first) || strings.Contains(low, "@"+strings.ToLower(playerName()))
}

// runGroupChatter: now and then (Settings: group_chatter_min), a member of one of your groups writes in it on
// their own: their day, a plan, a joke, a question for the others. The rest may react. No notification unless
// you're @mentioned.
func runGroupChatter() {
	for {
		time.Sleep(time.Minute)
		c := C()
		if !c.GroupChatter || !gameActive() {
			continue
		}
		phoneMu.Lock()
		var gs []*PhoneGroup
		for _, g := range phoneData.Groups {
			if len(g.Members) >= 2 {
				c := *g
				c.Members = append([]string(nil), g.Members...)
				gs = append(gs, &c)
			}
		}
		last := phoneData.LastGroupChatter
		phoneMu.Unlock()
		every := time.Duration(max(3, c.GroupChatterMin)) * time.Minute
		if len(gs) == 0 || time.Since(last) < every || rand.Float64() > 0.4 {
			continue
		}
		g := gs[rand.Intn(len(gs))]
		// the last message there was a while ago (nobody's mid-conversation)
		if th := thread(groupPrefix + g.ID); len(th) > 0 && time.Since(th[len(th)-1].Time) < 4*time.Minute {
			continue
		}
		var cands []string
		for _, k := range g.Members {
			n, ok := personaByKey(k)
			if !ok {
				continue
			}
			if _, d, here := nearPlayer(n); here && d < 30 {
				continue // with the player: they'd just say it
			}
			if rand.Float64() < talkChance(n, 0.6) {
				cands = append(cands, k)
			}
		}
		if len(cands) == 0 {
			continue
		}
		phoneMu.Lock()
		phoneData.LastGroupChatter = time.Now()
		savePhoneLocked()
		phoneMu.Unlock()
		k := cands[rand.Intn(len(cands))]
		if groupReplyU(g, k, false, true) {
			// (2.0.62) the others take it up among themselves: a short back-and-forth of up to three replies,
			// each from someone other than whoever wrote last (not a string of messages at the player)
			lastW := k
			for i := 0; i < 3 && rand.Float64() < []float64{0.8, 0.6, 0.4}[i]; i++ {
				time.Sleep(time.Duration(5000+rand.Intn(10000)) * time.Millisecond)
				o := others(g.Members, lastW)
				if len(o) == 0 {
					break
				}
				nk := o[rand.Intn(len(o))]
				if !groupReplyU(g, nk, false, false) {
					break
				}
				lastW = nk
			}
		}
	}
}

// Text topics (1.27): what an unprompted text is about, rotated per person so it isn't always the news. Their
// traits, their day, what they know about the player, past and future plans give it the details.
var textTopics = []struct {
	t string
	w int
}{
	{"something from their day: work, an errand, someone they ran into, what they're doing right now", 4},
	{"a plan or an invitation for later: somewhere they like, something to do together", 3},
	{"following up on something they did or talked about with the player before (one of their memories)", 3},
	{"something about the player: a tease, a compliment, a question about what the player's been up to", 3},
	{"a favour, a problem, or advice they need", 2},
	{"gossip about someone they both know, or someone in their life", 2},
	{"how they feel about the player and them (what their traits make of it)", 2},
	{"a funny or weird thing they just saw or that happened to them", 2},
	{"something they're looking forward to or worried about (their plans, their money, their family)", 2},
	{"just checking in, in their own way", 1},
	{"something in the city or on the news, only because it affects them personally", 1},
}

var (
	topicMu   sync.Mutex
	topicLast = map[string][]int{} // thread/person -> recent topic indexes
)

func pickTextTopic(n NPC, where string) string {
	topicMu.Lock()
	defer topicMu.Unlock()
	k := n.Key + "|" + where
	recent := map[int]bool{}
	for _, i := range topicLast[k] {
		recent[i] = true
	}
	t := traitsOf(n)
	total := 0
	w := make([]int, len(textTopics))
	for i, tp := range textTopics {
		if recent[i] {
			continue
		}
		w[i] = tp.w * 10
		switch i {
		case 1:
			w[i] += max(0, t["party_loving"]/10) + max(0, t["extroverted"]/10)
		case 3, 6:
			w[i] += max(0, t["romantic"]/10) + max(0, t["affectionate"]/10) + max(0, t["flirtatious"]/10)
		case 5:
			w[i] += max(0, t["judgmental"]/10) + max(0, t["talkative"]/10)
		case 4:
			w[i] += max(0, t["opportunistic"]/10)
		case 10:
			w[i] -= max(0, -t["social_media_obsessed"]/20)
		}
		if w[i] < 1 {
			w[i] = 1
		}
		total += w[i]
	}
	pick := 0
	if total > 0 {
		r := rand.Intn(total)
		for i := range w {
			if r < w[i] {
				pick = i
				break
			}
			r -= w[i]
		}
	}
	l := append(topicLast[k], pick)
	if len(l) > 4 {
		l = l[len(l)-4:]
	}
	topicLast[k] = l
	return textTopics[pick].t
}
