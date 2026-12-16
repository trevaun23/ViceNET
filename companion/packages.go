package main

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Packages (SkyrimNet's package system): short-term behaviours an actor has for a while. ViceNet keeps the
// list, the priorities and the removal timers; ViceNet.asi carries out what a package means in the game.
//
// ViceNet_TalkPackage is SkyrimNet's conversation package ([ENGAGED]): when an NPC talks to someone outside
// combat, it stops walking or running, faces its partner and briefly follows them while the conversation
// lasts. Every line refreshes it; after TalkPackageIdleS seconds without a line it is removed.

const TalkPackage = "ViceNet_TalkPackage"

type Package struct {
	Actor      string    `json:"actor"` // entity reference
	ActorName  string    `json:"actor_name"`
	Name       string    `json:"name"`
	Priority   int       `json:"priority"`
	Flags      int       `json:"flags"`
	Persistent bool      `json:"persistent"`
	Behaviour  string    `json:"behaviour"` // talk | hold | follow | none
	Target     string    `json:"target,omitempty"`
	TargetName string    `json:"target_name,omitempty"`
	Added      time.Time `json:"added"`
	RemoveAt   time.Time `json:"remove_at,omitempty"` // zero = until removed
	Source     string    `json:"source"`
}

var (
	pkgMu    sync.Mutex
	pkgs     = map[string][]*Package{} // actor entity -> packages, highest priority first
	pkgDescs = map[string]string{
		TalkPackage: "[ENGAGED] in a conversation: you stopped what you were doing to talk",
	}
)

func pkgActor(id string) string {
	if _, n, ok := resolveActor(id); ok && n != nil {
		return n.ID
	}
	return id
}

// registerPackage adds or refreshes a package (SkyrimNet RegisterPackage).
func registerPackage(actor, name string, priority, flags int, persistent bool, behaviour, target, source string) *Package {
	actor = pkgActor(actor)
	if actor == "" || actor == "player" {
		return nil
	}
	pkgMu.Lock()
	var p *Package
	for _, x := range pkgs[actor] {
		if x.Name == name {
			p = x
		}
	}
	fresh := p == nil
	if fresh {
		p = &Package{Actor: actor, Name: name, Added: time.Now()}
		pkgs[actor] = append(pkgs[actor], p)
	}
	p.Priority, p.Flags, p.Persistent, p.Behaviour, p.Target, p.Source = priority, flags, persistent, behaviour, target, source
	sort.SliceStable(pkgs[actor], func(i, j int) bool { return pkgs[actor][i].Priority > pkgs[actor][j].Priority })
	top := pkgs[actor][0]
	pkgMu.Unlock()
	p.ActorName = npcName(actor)
	if target != "" {
		p.TargetName = npcName(target)
	}
	if top == p {
		applyBehaviour(p)
	}
	if fresh {
		emitEvent("package_apply", map[string]any{"actor": p.ActorName, "package_type": name, "package": name}, actor, target, EmitOpts{})
		publish("package", p.ActorName, p.ActorName+" + "+name, nil)
	}
	return p
}

func applyBehaviour(p *Package) {
	tgt := p.Target
	if tgt == "" || tgt == "player" {
		tgt = noID
	}
	switch p.Behaviour {
	case "talk", "hold", "follow":
		pace := "walk"
		if p.Behaviour != "hold" && talkUrgent(p.Actor) {
			pace = "run" // (1.16.2) people walk over to who they talk to; they run only when it's urgent
		}
		sendCmd("PKG", p.Actor, p.Behaviour, tgt, pace)
	}
}

// unregisterPackage removes one package now (SkyrimNet UnregisterPackage).
func unregisterPackage(actor, name string) bool {
	actor = pkgActor(actor)
	pkgMu.Lock()
	list := pkgs[actor]
	var removed *Package
	for i, x := range list {
		if x.Name == name {
			removed = x
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(pkgs, actor)
	} else {
		pkgs[actor] = list
	}
	var next *Package
	if len(list) > 0 {
		next = list[0]
	}
	pkgMu.Unlock()
	if removed == nil {
		return false
	}
	if next != nil {
		applyBehaviour(next)
	} else if removed.Behaviour != "" && removed.Behaviour != "none" {
		sendCmd("PKG", actor, "clear", noID)
	}
	onPackageRemoved(actor, name)
	emitEvent("package_remove", map[string]any{"actor": removed.ActorName, "package_type": name, "package": name}, actor, removed.Target, EmitOpts{})
	publish("package", removed.ActorName, removed.ActorName+" − "+name, nil)
	return true
}

// scheduleRemoval (SkyrimNet ScheduleDelayedPackageRemoval): remove after delay (re-scheduling replaces it).
func scheduleRemoval(actor, name string, delay time.Duration) bool {
	actor = pkgActor(actor)
	pkgMu.Lock()
	defer pkgMu.Unlock()
	for _, x := range pkgs[actor] {
		if x.Name == name {
			x.RemoveAt = time.Now().Add(delay)
			return true
		}
	}
	return false
}

// cancelPendingTasks (SkyrimNet CancelPendingPackageTasks): keep the actor's packages, drop their timers.
func cancelPendingTasks(actor string) int {
	actor = pkgActor(actor)
	pkgMu.Lock()
	defer pkgMu.Unlock()
	n := 0
	for _, x := range pkgs[actor] {
		if !x.RemoveAt.IsZero() {
			x.RemoveAt = time.Time{}
			n++
		}
	}
	return n
}

func clearAllPackages(actor string) int {
	actor = pkgActor(actor)
	n := 0
	for _, name := range packageNames(actor) {
		if unregisterPackage(actor, name) {
			n++
		}
	}
	return n
}

func clearAllPackagesGlobally(includePersistent bool) int {
	pkgMu.Lock()
	type an struct{ a, n string }
	var all []an
	for a, l := range pkgs {
		for _, p := range l {
			if includePersistent || !p.Persistent {
				all = append(all, an{a, p.Name})
			}
		}
	}
	pkgMu.Unlock()
	for _, x := range all {
		unregisterPackage(x.a, x.n)
	}
	return len(all)
}

func hasPackage(actor, name string) bool {
	actor = pkgActor(actor)
	pkgMu.Lock()
	defer pkgMu.Unlock()
	for _, x := range pkgs[actor] {
		if strings.EqualFold(x.Name, name) {
			return true
		}
	}
	return false
}

func packageNames(actor string) []string {
	actor = pkgActor(actor)
	pkgMu.Lock()
	defer pkgMu.Unlock()
	var out []string
	for _, x := range pkgs[actor] {
		out = append(out, x.Name)
	}
	return out
}

func packageList(actor string) []Package {
	pkgMu.Lock()
	defer pkgMu.Unlock()
	var out []Package
	for a, l := range pkgs {
		if actor != "" && a != pkgActor(actor) {
			continue
		}
		for _, x := range l {
			out = append(out, *x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added.After(out[j].Added) })
	return out
}

// packageText: the actor's packages for its prompt.
func packageText(actor string) string {
	var parts []string
	for _, p := range packageList(actor) {
		d := pkgDescs[p.Name]
		if d == "" {
			d = p.Name
		}
		if p.Name == TalkPackage && p.TargetName != "" {
			d += " with " + p.TargetName
		}
		parts = append(parts, d)
	}
	return strings.Join(parts, "; ")
}

// applyTalkPackage: the conversation package for one line of dialogue.
func applyTalkPackage(actor, partner string) {
	if !C().TalkPackage {
		sendCmd("ACT", "face", actor, map[bool]string{true: noID, false: partner}[partner == "player"], "")
		return
	}
	idle := time.Duration(C().TalkPackageIdleS) * time.Second
	if idle <= 0 {
		idle = 20 * time.Second
	}
	if hasPackage(actor, InteractionPackage) {
		return // (1.27) off doing something: they talk on the way, they don't stop for it
	}
	if n := npcSnapshot(actor); n.Following || n.Guard || hasPackage(actor, BodyguardPackage) || hasPackage(actor, FollowPackage) {
		// (2.0.31) a companion talks while they follow: the talk package took the game's follow task away, and
		// when it ended they had stopped following (and lost their map icon). No facing task either.
		return
	}
	registerPackage(actor, TalkPackage, 50, 0, false, "talk", partner, "builtin")
	scheduleRemoval(actor, TalkPackage, idle)
}

// runPackages removes expired packages, and conversation packages from actors who are fighting or gone.
func runPackages() {
	t := time.NewTicker(time.Second)
	for range t.C {
		s := currentWorld()
		syncCompanionPackages(s)
		noteCarMates(s)
		type an struct{ a, n string }
		var drop []an
		pkgMu.Lock()
		for a, l := range pkgs {
			for _, p := range l {
				if !p.RemoveAt.IsZero() && time.Now().After(p.RemoveAt) {
					drop = append(drop, an{a, p.Name})
					continue
				}
				if s != nil && p.Name == TalkPackage {
					ped, ok := s.ped(a)
					if !ok || ped.Dead || ped.Combat || ped.Flee {
						drop = append(drop, an{a, p.Name})
					}
				}
			}
		}
		pkgMu.Unlock()
		for _, x := range drop {
			unregisterPackage(x.a, x.n)
		}
	}
}

func describePackageAge(p Package) string {
	if p.RemoveAt.IsZero() {
		return "until removed"
	}
	return fmt.Sprintf("%.0fs left", time.Until(p.RemoveAt).Seconds())
}

// talkUrgent: a fight, a gun out, a hostile mood, fleeing: worth running for.
func talkUrgent(actor string) bool {
	s := currentWorld()
	if s == nil {
		return false
	}
	if s.Player.Shooting || s.Player.Combat {
		return true
	}
	p, ok := s.ped(actor)
	return ok && (p.Combat || p.Flee || p.Shoot || p.Rel >= 4)
}

// InteractionPackage (1.27): someone off doing something on their own (a LocalInteraction): above the
// conversation package, so a line said to them doesn't pull them back to stand and look at the speaker.
const InteractionPackage = "ViceNet_InteractionPackage"

func init() {
	pkgDescs[InteractionPackage] = "[BUSY] off doing something: you talk while you go, but you don't stop for it"
}

// releaseForAction drops the conversation hold so an action can move them, for d.
func releaseForAction(actor string, d time.Duration) {
	if hasPackage(actor, TalkPackage) {
		pkgMu.Lock()
		a := pkgActor(actor)
		list := pkgs[a]
		for i, x := range list {
			if x.Name == TalkPackage {
				pkgs[a] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(pkgs[a]) == 0 {
			delete(pkgs, a)
		}
		pkgMu.Unlock()
		sendCmd("PKG", pkgActor(actor), "clear", noID) // before the action's task, which comes right after
	}
	registerPackage(actor, InteractionPackage, 60, 0, false, "none", "", "action")
	scheduleRemoval(actor, InteractionPackage, d)
}
