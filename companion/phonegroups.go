package main

import (
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Group chats on the ViceNet phone (1.23). A group has a name and members from your contacts; you can add and
// remove people and rename it. Its thread lives next to the one-to-one threads (key "group:<id>"). After you
// write, the people you @mentioned answer first, then others may chime in, reacting to you AND to each other
// (up to 4 replies a round). Members get a note when someone is added or removed. A member who's right there
// with you takes out their phone while they type. Plans made in a group work like one-to-one plans (each
// member can MeetPlayer / VisitPlayer / PickUpPlayer).
//
// In game: the phone's list starts with your groups and "+ New group". In a group thread, "@" opens a small
// picker above the text box (Up/Down, Enter puts the name in; Backspace closes it). Tab opens the group's
// settings (name, members).

type PhoneGroup struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Members []string  `json:"members"` // NPC record keys
	Created time.Time `json:"created"`
}

const groupPrefix = "group:"

func isGroupKey(k string) bool { return strings.HasPrefix(k, groupPrefix) }

func groupByKey(k string) *PhoneGroup {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	if phoneData.Groups == nil {
		return nil
	}
	if g := phoneData.Groups[strings.TrimPrefix(k, groupPrefix)]; g != nil {
		c := *g
		c.Members = append([]string(nil), g.Members...)
		return &c
	}
	return nil
}

func groupList() []PhoneGroup {
	phoneMu.Lock()
	defer phoneMu.Unlock()
	var out []PhoneGroup
	for _, g := range phoneData.Groups {
		c := *g
		c.Members = append([]string(nil), g.Members...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

func memberNames(keys []string) []string {
	var out []string
	for _, k := range keys {
		out = append(out, hrtName(k))
	}
	return out
}

// createGroup: a new group with these members (2+ contacts).
func createGroup(name string, members []string) (*PhoneGroup, error) {
	if len(members) < 2 {
		return nil, fmt.Errorf("a group needs at least two contacts")
	}
	if strings.TrimSpace(name) == "" {
		name = strings.Join(memberNames(members), ", ")
	}
	phoneMu.Lock()
	if phoneData.Groups == nil {
		phoneData.Groups = map[string]*PhoneGroup{}
	}
	phoneData.NextID++
	g := &PhoneGroup{ID: fmt.Sprint(phoneData.NextID), Name: truncate(strings.TrimSpace(name), 40), Members: members, Created: time.Now()}
	phoneData.Groups[g.ID] = g
	savePhoneLocked()
	phoneMu.Unlock()
	key := groupPrefix + g.ID
	appendMsg(key, PhoneMsg{From: "event", Text: playerName() + " made the group \"" + g.Name + "\" with " + strings.Join(memberNames(members), ", "), Time: time.Now(), GameTime: gameClock(), Read: true})
	for _, m := range members {
		addMemory(m, fmt.Sprintf("%s added you to a group chat \"%s\" with %s.", playerName(), g.Name, strings.Join(memberNames(others(members, m)), ", ")))
	}
	return g, nil
}

func others(list []string, not string) []string {
	var out []string
	for _, x := range list {
		if x != not {
			out = append(out, x)
		}
	}
	return out
}

// setGroupMembers: add and remove people; everyone left gets a note (and the removed know they're out).
func setGroupMembers(id string, members []string) {
	phoneMu.Lock()
	g := phoneData.Groups[id]
	if g == nil {
		phoneMu.Unlock()
		return
	}
	old := append([]string(nil), g.Members...)
	g.Members = members
	savePhoneLocked()
	phoneMu.Unlock()
	key := groupPrefix + id
	has := func(l []string, k string) bool {
		for _, x := range l {
			if x == k {
				return true
			}
		}
		return false
	}
	for _, k := range old {
		if !has(members, k) {
			appendMsg(key, PhoneMsg{From: "event", Text: playerName() + " removed " + hrtName(k) + " from the group", Time: time.Now(), GameTime: gameClock(), Read: true})
			addMemory(k, fmt.Sprintf("%s removed you from the group chat \"%s\".", playerName(), g.Name))
			for _, m := range members {
				addMemory(m, fmt.Sprintf("%s removed %s from the group chat \"%s\".", playerName(), hrtName(k), g.Name))
			}
		}
	}
	for _, k := range members {
		if !has(old, k) {
			appendMsg(key, PhoneMsg{From: "event", Text: playerName() + " added " + hrtName(k), Time: time.Now(), GameTime: gameClock(), Read: true})
			addMemory(k, fmt.Sprintf("%s added you to the group chat \"%s\".", playerName(), g.Name))
		}
	}
}

func renameGroup(id, name string) {
	name = truncate(strings.TrimSpace(name), 40)
	if name == "" {
		return
	}
	phoneMu.Lock()
	g := phoneData.Groups[id]
	if g != nil && g.Name != name {
		g.Name = name
		savePhoneLocked()
	}
	phoneMu.Unlock()
	if g != nil {
		appendMsg(groupPrefix+id, PhoneMsg{From: "event", Text: playerName() + " named the group \"" + name + "\"", Time: time.Now(), GameTime: gameClock(), Read: true})
	}
}

var mentionRe = regexp.MustCompile(`@([\p{L}'\-]+(?: [\p{L}'\-]+)?)`)

// groupMentions: the members @mentioned in a text.
func groupMentions(g *PhoneGroup, text string) []string {
	var out []string
	low := strings.ToLower(text)
	for _, k := range g.Members {
		nm := strings.ToLower(hrtName(k))
		first := strings.Fields(nm)
		if strings.Contains(low, "@"+nm) || (len(first) > 0 && strings.Contains(low, "@"+first[0])) {
			out = append(out, k)
		}
	}
	return out
}

// playerTextsGroup: you write in a group; then the replies.
func playerTextsGroup(key, text string) error {
	g := groupByKey(key)
	if g == nil {
		return fmt.Errorf("no such group")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("empty message")
	}
	appendMsg(key, PhoneMsg{From: "player", Text: text, Time: time.Now(), GameTime: gameClock(), Read: true, Source: "phone"})
	for _, m := range g.Members {
		addMemory(m, fmt.Sprintf("%s wrote in the group \"%s\": %q", playerName(), g.Name, text))
	}
	publish("phone", playerName(), "→ "+g.Name+": "+text, nil)
	go groupReplies(g, groupMentions(g, text))
	return nil
}

// groupReplies: mentioned members first, then whoever has something to add; they react to each other too.
func groupReplies(g *PhoneGroup, mentioned []string) {
	order := append([]string(nil), mentioned...)
	rest := others(g.Members, "")
	rand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	for _, k := range rest {
		dup := false
		for _, m := range order {
			dup = dup || m == k
		}
		if !dup {
			order = append(order, k)
		}
	}
	replies := 0
	for i, k := range order {
		if replies >= 4 {
			break
		}
		isMentioned := i < len(mentioned)
		if !isMentioned && replies > 0 && rand.Float64() < 0.45 {
			continue
		}
		time.Sleep(time.Duration(1500+rand.Intn(3000)) * time.Millisecond)
		if groupReply(g, k, isMentioned) {
			replies++
		}
	}
	// a second round: someone answers what another member said
	if replies >= 2 && rand.Float64() < 0.5 {
		k := order[rand.Intn(len(order))]
		time.Sleep(time.Duration(2000+rand.Intn(3000)) * time.Millisecond)
		groupReply(g, k, false)
	}
}

// groupReply: one member's text in the group ("" or NOTHING: they stay quiet).
func groupReply(g *PhoneGroup, key string, mentioned bool) bool {
	return groupReplyU(g, key, mentioned, false)
}

// groupReplyU: ... unprompted: nobody wrote anything new, they start something themselves (1.27).
func groupReplyU(g *PhoneGroup, key string, mentioned, unprompted bool) bool {
	n, ok := personaByKey(key)
	if !ok || injuredNow(n) { // (2.0.81) hurt: not on their phone
		return false
	}
	gk := groupPrefix + g.ID
	phoneMu.Lock()
	phoneTyping[gk] = true
	phoneMu.Unlock()
	uiDirty()
	defer func() {
		phoneMu.Lock()
		delete(phoneTyping, gk)
		phoneMu.Unlock()
		uiDirty()
	}()
	// right there with the player: the phone comes out while they type
	if p, d, here := nearPlayer(n); here && d < 40 && !p.Veh && C().Emotes {
		sendCmd("ACT", "scenario", p.ID, noID, fmt.Sprintf("%d:%d", bestPhoneScenario(), 9000))
	}
	var who []string
	for _, m := range g.Members {
		if m != key {
			who = append(who, hrtName(m)+" ("+relationLevel(getRelation(key, m))+" to you)")
		}
	}
	acts := eligiblePhoneActionsIn(n, true)
	var actLines []string
	for _, a := range acts {
		l := "- " + a.Name + ": " + a.Description
		if a.Params != "" {
			l += " PARAMS: " + a.Params
		}
		actLines = append(actLines, l)
	}
	where := npcWhereabouts(n)
	if rt := repeatedTopicNote(n); len(rt) > 0 { // (2.0.31)
		where += ". " + rt[0]
	}
	where += ". " + transportNote(n)[0] // (2.0.34)
	where += companionPhoneNote(n)      // (2.0.63) a companion knows they're one
	prompt := renderPrompt("phone_group_text", map[string]any{
		"setting": renderPrompt("setting", nil), "name": n.Name, "player": playerName(), "bio": bioText(n), "group": g.Name,
		"members": strings.Join(who, ", "), "relationship": playerRelationWords(key),
		"thread": groupThreadText(gk, 24), "time": gameClock(), "whereabouts": where, "mentioned": mentioned,
		"speech_style": speechStyleFor(n, n.ID), "actions": strings.Join(actLines, "\n"),
		"unprompted": unprompted, "topic": map[bool]string{true: pickTextTopic(n, "group:"+g.ID), false: ""}[unprompted],
		"members_ids":  groupMemberIDs(g),
		"player_quiet": !mentioned && playerQuietInGroup(gk), // (2.0.62)
	})
	out, err := chat("default", withLang([]Msg{{Role: "user", Content: prompt}}), n.Name+" (group text)")
	if err != nil {
		return false
	}
	text, action, params := splitAction(stripThinking(out))
	text = strings.Trim(strings.TrimSpace(text), `"`)
	if text == "" || strings.EqualFold(text, "nothing") || strings.HasPrefix(strings.ToUpper(text), "NOTHING") {
		return false
	}
	time.Sleep(time.Duration(min(5000, 35*len(text))) * time.Millisecond)
	actText := ""
	if action != "" {
		if params == nil {
			params = map[string]string{}
		}
		params["_reply"] = text
		params["_group"] = gk
		params["_player"] = lastPlayerGroupText(gk)
		actText = withActionDetails(runPhoneAction(n, action, params), params)
	}
	appendMsg(gk, PhoneMsg{From: "npc", Who: key, Text: text, Time: time.Now(), GameTime: gameClock(), Read: phoneViewing(gk), Action: actText, Source: "group"})
	go groupHeardInPerson(g, key, text)
	for _, m := range g.Members {
		if m != key {
			addMemory(m, fmt.Sprintf("%s wrote in the group \"%s\": %q", n.Name, g.Name, text))
		}
	}
	addMemory(key, fmt.Sprintf("You wrote in the group \"%s\": %q", g.Name, text))
	publish("phone", n.Name, "("+g.Name+") "+text, map[string]any{"call": lastCallFor(n.Name)})
	// (1.27) group messages only notify you when you're @mentioned (they still count as unread)
	if !phoneViewing(gk) && C().GameNotices && mentionsPlayer(text) {
		feedNotice(key, n.Name+" @ "+g.Name, text, "sms")
	}
	return true
}

func groupThreadText(key string, max int) string {
	th := thread(key)
	if len(th) > max {
		th = th[len(th)-max:]
	}
	var b strings.Builder
	for _, m := range th {
		switch m.From {
		case "event":
			fmt.Fprintf(&b, "[%s] (%s)\n", m.GameTime, m.Text)
		case "player":
			fmt.Fprintf(&b, "[%s] %s: %s\n", m.GameTime, playerName(), m.Text)
		default:
			fmt.Fprintf(&b, "[%s] %s: %s\n", m.GameTime, hrtName(m.Who), m.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

func groupMemberIDs(g *PhoneGroup) string {
	var l []string
	for _, k := range g.Members {
		if n, ok := personaByKey(k); ok {
			l = append(l, fmt.Sprintf("%s = %s", firstNonEmpty(n.VNID, k), n.Name))
		}
	}
	return strings.Join(l, ", ")
}

func lastPlayerGroupText(gk string) string {
	th := thread(gk)
	for i := len(th) - 1; i >= 0; i-- {
		if th[i].From == "player" {
			return th[i].Text
		}
	}
	return ""
}

// (1.31) removing a contact: off your phone (their thread goes, they leave your group chats, open plans are
// called off). They still know you; you can get their number again.
func removeContact(key string) error {
	n, ok := personaByKey(key)
	if !ok {
		return errors.New("no such contact")
	}
	pk, _, _ := pairKey(relKey(key), "player")
	relMu.Lock()
	if r := rels[pk]; r != nil {
		r.Contact = false
	}
	relMu.Unlock()
	saveRelations()
	phoneMu.Lock()
	delete(phoneData.Threads, key)
	for _, g := range phoneData.Groups {
		g.Members = others(g.Members, key)
	}
	for _, m := range phoneData.Meetings {
		if m.Key == key && (m.State == "pending" || m.State == "scheduled" || m.State == "traveling" || m.State == "waiting") {
			m.State, m.Note = "cancelled", "contact removed"
		}
	}
	savePhoneLocked()
	phoneMu.Unlock()
	docWrite("phone", "removed contact "+n.Name)
	publish("phone", playerName(), "Removed "+n.Name+" from contacts", nil)
	return nil
}

// deleteGroup (1.31): the group chat and its messages are gone.
func deleteGroup(id string) error {
	id = strings.TrimPrefix(id, groupPrefix)
	phoneMu.Lock()
	g := phoneData.Groups[id]
	if g == nil {
		phoneMu.Unlock()
		return errors.New("no such group")
	}
	name := g.Name
	delete(phoneData.Groups, id)
	delete(phoneData.Threads, groupPrefix+id)
	savePhoneLocked()
	phoneMu.Unlock()
	publish("phone", playerName(), "Deleted the group chat \""+name+"\"", nil)
	return nil
}

// groupChatNote (1.31): what was just said in their group chats (the last 45 minutes) is something to talk about
// in person: with you (you're in every group) or with another member who's there.
func groupChatNote(key, target string) []string {
	if key == "" {
		return nil
	}
	tk := ""
	if target != "" && target != "player" && target != "self" && target != "phone" {
		tk = npcSnapshot(target).Key
	}
	var out []string
	for _, g := range groupList() {
		if !containsStr(g.Members, key) || (tk != "" && !containsStr(g.Members, tk)) || (target != "player" && tk == "") {
			continue
		}
		th := thread(groupPrefix + g.ID)
		var lines []string
		for i := len(th) - 1; i >= 0 && len(lines) < 5; i-- {
			m := th[i]
			if time.Since(m.Time) > 45*time.Minute || m.From == "event" {
				break
			}
			who := playerName()
			if m.From == "npc" {
				who = hrtName(m.Who)
				if m.Who == key {
					who = "you"
				}
			}
			lines = append([]string{who + ": " + truncate(spokenPart(m.Text), 140)}, lines...)
		}
		if len(lines) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("Just now in your group chat \"%s\" (texts, not said out loud here): %s. You can bring it up in person if it fits (react to it, ask about it, tease about it), but don't read it out.", g.Name, strings.Join(lines, " | ")))
		if len(out) >= 2 {
			break
		}
	}
	return out
}

var grpInPersonAt time.Time

// groupHeardInPerson (1.31): another member of the group who's with you in person sometimes reacts out loud to
// the text that just came in ("Did you see what Dani just sent?"). At most once every 2 minutes.
func groupHeardInPerson(g *PhoneGroup, author, text string) {
	if time.Since(grpInPersonAt) < 2*time.Minute || rand.Float64() > 0.4 {
		return
	}
	s := currentWorld()
	if s == nil || speechBusy() {
		return
	}
	for _, k := range g.Members {
		if k == author {
			continue
		}
		n, ok := personaByKey(k)
		if !ok || n.ID == "" {
			continue
		}
		p, here := s.ped(n.ID)
		if !here || p.Dead || s.distToPlayer(p) > 8 {
			continue
		}
		grpInPersonAt = time.Now()
		time.Sleep(time.Duration(3+rand.Intn(5)) * time.Second) // reading it
		trig := fmt.Sprintf("(Your phone just buzzed: %s wrote in your group chat \"%s\" (which %s is in too): \"%s\". React out loud to %s about it, short, in your own words. Don't read it out word for word.)",
			hrtName(author), g.Name, playerName(), truncate(spokenPart(text), 160), playerName())
		id := n.ID
		requestSpeak(P3Reaction, "group-in-person", trig, 0, func(t *SpeechTurn) { npcRespondT(id, "player", trig, 1, t) })
		return
	}
}
