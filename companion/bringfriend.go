package main

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

// Bringing a friend (2.0.68): the "bring" parameter of VisitPlayer, PickUpPlayer and GroupMeet.
//
//   - Someone the player knows (a person ViceNet keeps, named in "bring"): they come along, unless they're already
//     the player's companion, have any package on them (busy with something ViceNet gave them), are dead, or
//     are the one bringing them. Then nobody comes along, and the activity feed says why.
//   - Anyone else ("one of my girlfriends", "an older guy I know", or a name nobody knows yet): a new person, as
//     before.
//   - They arrive with whoever brought them (walking with them; in a pick-up, in the back of the car) and follow
//     them (2.0.94: FriendFollowPackage); only a friend a companion brings becomes a companion.

// knownFriend: the person the player knows that "bring" names (nil: nobody known by that name).
func knownFriend(host NPC, ask string) (*NPC, error) {
	ask = strings.TrimSpace(strings.Trim(ask, `"'`))
	if ask == "" {
		return nil, nil
	}
	low := strings.ToLower(ask)
	var hits []NPC
	for _, n := range personasAll() {
		if n.Key == host.Key || n.VNID == "" {
			continue
		}
		first := strings.ToLower(firstNonEmpty(n.First, strings.Fields(n.Name + " x")[0]))
		if n.VNID == ask || strings.EqualFold(n.Name, ask) || (n.Nickname != "" && strings.EqualFold(n.Nickname, ask)) {
			hits = []NPC{n}
			break
		}
		if first != "" && (low == first || strings.HasPrefix(low, first+" ")) {
			hits = append(hits, n)
		}
	}
	if len(hits) != 1 {
		return nil, nil // nobody, or more than one by that first name: not someone the player knows for sure
	}
	f := hits[0]
	live := npcSnapshot(f.Key)
	switch {
	case live.Deceased || f.Deceased:
		return nil, fmt.Errorf("%s is dead", f.Name)
	case live.Following || live.Guard:
		return nil, fmt.Errorf("%s is already your companion", f.Name)
	case activeRide(f.Key) != nil || visiting(f.Key):
		return nil, fmt.Errorf("%s is on their way somewhere already", f.Name)
	}
	for _, a := range []string{live.ID, f.Key} {
		if a != "" {
			if p := packageNames(a); len(p) > 0 {
				return nil, fmt.Errorf("%s is busy (%s)", f.Name, strings.Join(p, ", "))
			}
		}
	}
	return &live, nil
}

func visiting(key string) bool {
	visitMu.Lock()
	defer visitMu.Unlock()
	v := visits[key]
	return v != nil && v.State != "arrived" && v.State != "failed"
}

// looksLikeName: "Jen", "Marco Diaz": a name (not "one of my girlfriends")
func looksLikeName(s string) bool {
	w := strings.Fields(s)
	if len(w) == 0 || len(w) > 2 {
		return false
	}
	for _, x := range w {
		r := []rune(x)
		if len(r) < 2 || r[0] < 'A' || r[0] > 'Z' {
			return false
		}
	}
	return true
}

// bringAlong: the friend comes with host (hostEnt: their entity, in the world). inCar: a car they ride in (the
// back seat), "" = they walk over with them. Returns the friend's entity.
func bringAlong(host NPC, hostEnt, ask, inCar string) (string, error) {
	ask = strings.TrimSpace(ask)
	if ask == "" {
		return "", errors.New("nobody to bring")
	}
	s := currentWorld()
	if s == nil {
		return "", errors.New("the game isn't connected")
	}
	hp, ok := s.ped(hostEnt)
	if !ok {
		return "", fmt.Errorf("%s isn't around", host.Name)
	}
	var at *[3]float64
	if inCar != "" {
		at = &[3]float64{hp.X + 2.2, hp.Y + 1.4, hp.Z}
	}
	f, err := knownFriend(host, ask)
	if err != nil {
		return "", err
	}
	var id, fKey string
	if f == nil {
		want := ""
		if looksLikeName(ask) {
			want = ask
		}
		id, err = bringFriendAt(host, hostEnt, ask, want, at)
		if err != nil {
			return "", err
		}
		fKey = npcSnapshot(id).Key
	} else {
		fKey = f.Key
		if e, here := inWorld(s, *f); here {
			id = e
			sendCmd("ACT", "clear", id, noID, "")
			if at != nil {
				placePed(id, fmt.Sprintf("%.2f,%.2f,%.2f", at[0], at[1], at[2]))
			}
		} else {
			x, y, z := spawnBehind(s, 25+rand.Float64()*5)
			if s.distToPlayer(hp) > 40 {
				x, y, z = hp.X+1.6, hp.Y+1.2, hp.Z
			}
			if at != nil {
				x, y, z = at[0], at[1], at[2]
			}
			id, err = spawnPersonAt(*f, x, y, z+0.5, s.Player.H)
			if err != nil {
				return "", fmt.Errorf("%s couldn't be brought: %v", f.Name, err)
			}
			linkEntity(f.Key, id)
			withNPC(f.Key, func(x *NPC) { x.Despawned = false; x.Respawns++ })
		}
		keepAlive(id)
		if at == nil {
			friendFollowsHost(id, hostEnt) // (2.0.94)
			go friendArrives(id, hostEnt)
		}
		addMemory(f.Key, host.Name+" asked you to come along to see "+playerName()+", and you came.")
		addMemory(host.Key, "You brought "+f.Name+" along.")
		learnNumbers(id, hostEnt)
		publish("action", host.Name, fmt.Sprintf("%s brought %s along", host.Name, f.Name), nil)
	}
	if inCar != "" {
		go func(id string) {
			time.Sleep(700 * time.Millisecond)
			sendCmd("INTOVEH", id, inCar, "1") // the back seat (the front is the player's)
		}(id)
	}
	_ = fKey
	if inCar != "" {
		go func(id string) { time.Sleep(time.Second); friendFollowsHost(id, hostEnt) }(id)
	}
	return id, nil
}

// FriendFollowPackage (2.0.94): a friend someone brought follows them around. The friend doesn't become your
// companion by themselves (they used to, the moment the one who brought them did): they stay with their friend.
// Only a friend brought by one of your companions joins you, as a companion, right away.
const FriendFollowPackage = "ViceNet_FriendFollowPackage"

func friendFollowsHost(fEnt, hostEnt string) {
	if fEnt == "" || hostEnt == "" {
		return
	}
	h := npcSnapshot(hostEnt)
	if h.Following || h.Guard {
		unregisterPackage(fEnt, TalkPackage)
		if makeCompanion(fEnt, "came along with "+h.Name) {
			docWrite("visit", npcName(fEnt)+" came along with your companion "+h.Name+": a companion too")
		}
		return
	}
	registerPackage(fEnt, FriendFollowPackage, 20, 0, false, "follow", hostEnt, "builtin")
	scheduleRemoval(fEnt, FriendFollowPackage, 45*time.Minute)
	addMemory(fEnt, "You're out with "+h.Name+" and stick with them.")
}
