package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Nicknames (1.25): people call friends by short forms and nicknames, not full names. A nickname someone
// gives (GiveNickname) is kept on the giver's record with the reason, and remembered by both sides.

type Nick struct {
	Name   string    `json:"name"`
	Who    string    `json:"who"` // the person's name when it was given
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

// nicknamesSection: the block in their profile.
func nicknamesSection(n NPC) string {
	if len(n.Nicknames) == 0 {
		return ""
	}
	var keys []string
	for k := range n.Nicknames {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("### What you call people (your nicknames for them; use them naturally, not in every line)\n")
	for _, k := range keys {
		x := n.Nicknames[k]
		who := x.Who
		if k == "player" {
			who = playerName()
		} else if nm := nameOrEmpty(k); nm != "" {
			who = nm
		}
		fmt.Fprintf(&b, "- %s: \"%s\"", who, x.Name)
		if x.Reason != "" {
			b.WriteString(" (" + x.Reason + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// resolvePerson: "player", a name of someone nearby, or someone they know.
func resolvePerson(n NPC, who string) (string, string) {
	w := strings.ToLower(strings.TrimSpace(who))
	if w == "" {
		return "", ""
	}
	pn := strings.ToLower(playerName())
	if w == "player" || w == "you" || w == pn || strings.HasPrefix(pn, w) || strings.HasPrefix(w, pn) {
		return "player", playerName()
	}
	match := func(name string) bool {
		l := strings.ToLower(name)
		f := strings.Fields(l + " x")[0]
		return l == w || f == w || strings.Contains(l, w) || strings.HasPrefix(w, f+" ")
	}
	if s := currentWorld(); s != nil {
		for _, p := range s.Peds {
			if p.ID != n.ID && p.Human && match(npcName(p.ID)) {
				o := npcSnapshot(p.ID)
				return firstNonEmpty(o.Key, p.ID), o.Name
			}
		}
	}
	for _, k := range n.Numbers {
		if o, ok := personaOrNPC(k); ok && match(o.Name) {
			return o.Key, o.Name
		}
	}
	for _, r := range relationsOf(firstNonEmpty(n.ID, n.Key), 0.5) {
		if nm, _ := r["with_name"].(string); nm != "" && match(nm) {
			k, _ := r["with"].(string)
			return k, nm
		}
	}
	return "", ""
}

// giveNickname: the GiveNickname action.
func giveNickname(n NPC, who, nick, reason string) string {
	nick = strings.Trim(strings.TrimSpace(nick), "\"'")
	if nick == "" || len(nick) > 30 {
		return ""
	}
	key, name := resolvePerson(n, who)
	if key == "" {
		return ""
	}
	reason = strings.TrimSpace(reason)
	withNPC(firstNonEmpty(n.Key, n.ID), func(x *NPC) {
		if x.Nicknames == nil {
			x.Nicknames = map[string]Nick{}
		}
		x.Nicknames[key] = Nick{Name: nick, Who: name, Reason: reason, Since: time.Now()}
	})
	why := ""
	if reason != "" {
		why = " because " + strings.TrimSuffix(reason, ".")
	}
	addMemory(firstNonEmpty(n.ID, n.Key), fmt.Sprintf("You started calling %s \"%s\"%s.", name, nick, why))
	if key != "player" {
		addMemory(key, fmt.Sprintf("%s started calling you \"%s\"%s.", n.Name, nick, why))
	}
	saveNPCStore()
	return fmt.Sprintf("%s calls %s \"%s\" now", n.Name, map[bool]string{true: "you", false: name}[key == "player"], nick)
}

// friendOfFriend: the people this NPC knows who are the player's friends or contacts.
func friendOfFriend(n NPC) []string {
	seen := map[string]bool{}
	var out []string
	consider := func(k string) {
		if k == "" || k == "player" || seen[k] || k == n.Key {
			return
		}
		seen[k] = true
		r := getRelation(k, "player")
		lv := relationLevel(r)
		if r.Contact || lv == "friend" || lv == "close friend" || lv == "confidant" {
			if nm := nameOrEmpty(k); nm != "" {
				out = append(out, nm)
			}
		}
	}
	for _, k := range n.Numbers {
		consider(k)
	}
	for _, r := range relationsOf(firstNonEmpty(n.ID, n.Key), 1) {
		if lv, _ := r["level"].(string); lv == "friend" || lv == "close friend" || lv == "confidant" {
			k, _ := r["with"].(string)
			consider(k)
		}
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// friendOfFriendNote: for the dialogue prompt.
func friendOfFriendNote(n NPC) string {
	if lv := relationLevel(getRelation(firstNonEmpty(n.ID, n.Key), "player")); lv == "enemy" {
		return ""
	}
	f := friendOfFriend(n)
	if len(f) == 0 {
		return ""
	}
	return fmt.Sprintf("%s is a friend of your friend %s: you're extremely nice to them: warm, welcoming, generous, on their side, glad to see them.", playerName(), strings.Join(f, " and "))
}
