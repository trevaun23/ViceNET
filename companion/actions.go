package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ActionDef is one thing an NPC can decide to do (SkyrimNet's action library). The AI sees only the enabled
// actions whose "when" fits right now.
type ActionDef struct {
	Name         string                                                 `json:"name"`
	Category     string                                                 `json:"category"`
	Description  string                                                 `json:"description"`
	Params       string                                                 `json:"params,omitempty"` // shown to the AI, e.g. {"target": "who"}
	Effect       string                                                 `json:"effect"`           // what happens in the game
	DefaultOn    bool                                                   `json:"default_on"`
	Experimental bool                                                   `json:"experimental"` // natives not confirmed in GTA VI yet
	When         string                                                 `json:"when"`
	File         ActionFile                                             `json:"file"`      // the YAML definition (v1.2 registry)
	Source       string                                                 `json:"source"`    // file | api:<mod>
	FileName     string                                                 `json:"file_name"` // actions\<file>.yaml
	eligible     func(p Ped, n NPC, s *Snapshot) bool                   // v1.1 rule, kept to test the YAML rules against
	run          func(s *Snapshot, n NPC, prm map[string]string) string // returns a notification ("" = none)
}

func act(game string, n NPC, target string, arg string) {
	if target == "" {
		target = noID
	}
	// (2.0.16) everyone following the player gets the companion script; (2.0.57) bodyguard or the plain follow
	// script, whichever Settings > Companions says (a captive held at gunpoint keeps the plain one: session.go)
	if (game == "follow" && target == noID) || game == "bodyguard" {
		game = companionCmd()
	}
	sendCmd("ACT", game, n.ID, target, arg)
	followerTakenOver(game, n, target, arg) // (1.26) ViceNet_BusyPackage
}

func onFoot(p Ped) bool       { return !p.Veh }
func wanted(s *Snapshot) bool { return s.Player.Wanted > 0 }

var actionDefs = []*ActionDef{
	// --- Companions
	{Name: "FollowPlayer", Category: "Companion", DefaultOn: true, Description: "Start following the player around (you go with them).",
		Effect: "the companion script (Settings: bodyguard or plain follow): follows, gets in the player's car with them; as a bodyguard also has their back in a fight", When: "not already following",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !n.Following && !n.Police },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			// (2.0.16) everyone who follows the player gets the bodyguard package: has your back in a fight,
			// rides along, sticks with you
			act("bodyguard", n, "", "")
			setFollowing(n.ID, true, true)
			return n.Name + " is with you (companion)"
		}},
	{Name: "BecomeCompanion", Category: "Companion", DefaultOn: true, Description: "Become the player's companion (their bodyguard): when they ask you to come along, do a job, run errands or have their back. From then on you're in the same boat: you stick together, fight side by side against anyone who comes at either of you, ride along and do what needs doing together, until they dismiss you (or you quit). Only if convinced, paid or loyal.",
		Effect: "the companion script (Settings: bodyguard - your relationship group, fights to the end - or plain follow): follows, rides along", When: "not already a bodyguard, not police",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !n.Guard && !n.Police },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			act("bodyguard", n, "", "")
			setFollowing(n.ID, true, true)
			return n.Name + " is now your companion"
		}},
	{Name: "StopFollowing", Category: "Companion", DefaultOn: true, Description: "Stop following the player / quit as their bodyguard and go back to your own life. Also when the player lets you go in any words: \"you can go home\", \"head out\", \"you're free to go\", \"I don't need you anymore\", \"that's all for today\", \"catch you later\" (not \"let's go home\", which is going together).",
		Effect: "removes the follow / bodyguard packages: leaves the group, gets their old group back, wanders off", When: "following the player",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return n.Following || p.Follower },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			was := "your companion" // (2.0.31) following always means companion
			act("stop_following", n, "", "")
			setFollowing(n.ID, false, false)
			markDismissed(n.ID)
			unregisterPackage(n.ID, TalkPackage) // (1.31) nothing keeps them walking after you
			if r := activeRide(n.Key); r != nil {
				rideMu.Lock()
				r.State = "failed" // (2.0.4) and no ride keeps them driving after you
				rideMu.Unlock()
			}
			go func(key string) { // (2.0.46) they leave by car, toward where their day has them
				time.Sleep(6 * time.Second)
				if f := npcSnapshot(key); !f.Following && !f.Guard && !f.Deceased {
					leaveByCar(f)
				}
			}(n.Key)
			return n.Name + " is no longer " + was
		}},
	{Name: "GetInPlayerVehicle", Category: "Companion", DefaultOn: true, Experimental: true, Description: "Get into the player's vehicle.",
		Effect: "TASK_ENTER_VEHICLE into the player's car", When: "player is in a vehicle, you're on foot",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return s.Player.Veh && !p.Veh },
		run:      func(s *Snapshot, n NPC, _ map[string]string) string { act("enter_vehicle", n, "", ""); return "" }},

	// --- Movement / social
	{Name: "Wait", Category: "Movement", DefaultOn: true, Description: "Stop and stand still for a moment (e.g. when asked to wait).",
		Effect: "stands still 15 s", When: "on foot", eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) },
		run: func(s *Snapshot, n NPC, _ map[string]string) string { act("wait", n, "", ""); return "" }},
	{Name: "WaitHere", Category: "Companion", DefaultOn: true, Description: "You're following the player (or guarding them) and they asked you to wait: stay right here until they come back or call you.",
		Effect: "applies ViceNet_WaitPackage: stops following and stays put (still with the player)", When: "following or guarding the player, not already waiting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			return (n.Following || n.Guard || p.Follower || p.Guard) && !n.Waiting
		},
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			act("hold_here", n, "", "")
			withNPC(n.Key, func(x *NPC) { x.Waiting = true })
			registerPackage(n.ID, WaitPackage, 35, 0, true, "none", "player", "WaitHere")
			go emitEvent("follower_waiting", map[string]any{}, n.ID, "player", EmitOpts{Text: n.Name + " waits here for " + playerName(), ShortLived: true, Importance: 2})
			return n.Name + " waits here"
		}},
	{Name: "ComeAlong", Category: "Companion", DefaultOn: true, Description: "You were waiting for the player: they called you or came back, so you follow them again.",
		Effect: "removes ViceNet_WaitPackage: follows the player again", When: "waiting for the player",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return n.Waiting },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			withNPC(n.Key, func(x *NPC) { x.Waiting = false })
			unregisterPackage(n.ID, WaitPackage)
			sendCmd("ACT", "unbusy", n.ID, noID, "") // (2.0.32) and out of the car they waited in (WaitInCar)
			act("come_along", n, "", "")
			return n.Name + " follows you again"
		}},
	{Name: "WalkAway", Category: "Movement", DefaultOn: true, Description: "End the conversation and walk away.",
		Effect: "wanders off", When: "on foot, not following", eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) && !n.Following },
		run: func(s *Snapshot, n NPC, _ map[string]string) string { act("walk_away", n, "", ""); return "" }},
	{Name: "ApproachPlayer", Category: "Movement", DefaultOn: true, Experimental: true, Params: `{"pace": "walk (default) or run (only when it's urgent: danger, anger, excitement)"}`,
		Description: "Walk over to the player (run only when it's urgent).",
		Effect:      "TASK_GO_TO_ENTITY at walking pace, or running", When: "on foot, more than 3 m away", eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) && s.distToPlayer(p) > 3 },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			pace := "walk"
			if strings.EqualFold(strings.TrimSpace(prm["pace"]), "run") || talkUrgent(n.ID) {
				pace = "run"
			}
			act("approach", n, "", pace)
			return ""
		}},
	{Name: "SwitchSeat", Category: "Movement", DefaultOn: true, Params: `{"seat": "optional: 0 front passenger, 1 and 2 the back seats; empty = the next free passenger seat"}`,
		Description: "Move to another passenger seat in the car you're in (front, back), e.g. to make room or sit next to someone.",
		Effect:      "SET_PED_INTO_VEHICLE into a free passenger seat of the same car", When: "in a vehicle",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Veh },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			act("switch_seat", n, "", strings.TrimSpace(prm["seat"]))
			return ""
		}},
	{Name: "TakeDriverSeat", Category: "Movement", DefaultOn: true,
		Description: "Slide over into the driver's seat of the car you're in (when nobody is driving), to take the wheel.",
		Effect:      "TASK_SHUFFLE_TO_NEXT_VEHICLE_SEAT from the front passenger seat, else SET_PED_INTO_VEHICLE seat -1", When: "in a vehicle, not driving",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Veh && !p.Drv },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			act("to_driver", n, "", "")
			return ""
		}},
	{Name: "LeaveVehicle", Category: "Movement", DefaultOn: true, Description: "Get out of the car (or any vehicle) you're in. If you're driving, you stop first.",
		Effect: "leaves the vehicle", When: "in a vehicle", eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Veh },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			if p, ok := s.ped(n.ID); ok && p.Inpv && (n.Following || n.Guard) {
				return followerArrives(s, n) // (2.0.15) out of your car to go somewhere: not straight back in
			}
			act("leave_vehicle", n, "", "")
			return ""
		}},
	{Name: "StopEmote", Category: "Movement", DefaultOn: true, Description: "Stop what you're doing (sitting, dancing, smoking...).",
		Effect: "clears the scenario", When: "doing a scenario/emote", eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Scen },
		run: func(s *Snapshot, n NPC, _ map[string]string) string { act("stop_emote", n, "", ""); return "" }},

	// --- Fear / fight
	{Name: "Flee", Category: "Fear & fight", DefaultOn: true, Description: "Run away from the player in fear.",
		Effect: "flees the player", When: "not a bodyguard", eligible: func(p Ped, n NPC, s *Snapshot) bool { return !n.Guard },
		run: func(s *Snapshot, n NPC, _ map[string]string) string { act("flee", n, "", ""); return "" }},
	{Name: "HandsUp", Category: "Fear & fight", DefaultOn: true, Description: "Put your hands up and surrender (e.g. at gunpoint, or a cop arresting you).",
		Effect: "hands up 10 s", When: "on foot", eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) },
		run: func(s *Snapshot, n NPC, _ map[string]string) string { act("hands_up", n, "", ""); return "" }},
	{Name: "Cower", Category: "Fear & fight", DefaultOn: true, Description: "Cower in fear where you are.",
		Effect: "cowers 10 s", When: "on foot", eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) },
		run: func(s *Snapshot, n NPC, _ map[string]string) string { act("cower", n, "", ""); return "" }},
	{Name: "AttackPlayer", Category: "Fear & fight", DefaultOn: true, Description: "Start a fight with the player. Only if truly provoked.",
		Effect: "TASK_COMBAT_PED on the player", When: "not a companion", eligible: func(p Ped, n NPC, s *Snapshot) bool { return !n.Following },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			if isCompanionNPC(n) {
				return "" // (2.1.9) a companion never turns on you
			}
			act("attack", n, "", "")
			return n.Name + " is attacking you"
		}},
	{Name: "AttackPerson", Category: "Fear & fight", DefaultOn: true, Params: `{"target": "name or description of who"}`,
		Description: "Attack another person nearby.", Effect: "TASK_COMBAT_PED on them", When: "someone else is around",
		// (2.0.84) not a companion: they fight whoever is against you on their own (the plugin's fight behaviour);
		// picking one person here sent them after someone who wasn't a threat
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return otherPeople(s, n.ID) > 0 && !isCompanionNPC(n) },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if isCompanionNPC(n) {
				return ""
			}
			t, ok := findPedByDescription(s, n.ID, strings.ToLower(prm["target"]))
			if !ok {
				return ""
			}
			act("attack", n, t.ID, "")
			return n.Name + " attacks " + npcName(t.ID)
		}},
	{Name: "FightAlongsidePlayer", Category: "Fear & fight", DefaultOn: true, Params: `{"target": "who to fight (optional)"}`,
		Description: "Fight on the player's side against whoever they're fighting (or a named enemy). Not again while you're already fighting at their side.",
		Effect:      "TASK_COMBAT_PED on the target, else on the player's enemies around", When: "the player is fighting, aiming or wanted, or someone else is around",
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			// (2.0.9) never someone who's against the player right now (fighting them, hates them, came to hurt them)
			// (2.0.76) nobody in a car takes it, and no companion while you're in one
			// (2.0.84) companions: no action, their fight behaviour takes on everyone hostile to you
			if p.Veh || isCompanionNPC(n) {
				return false
			}
			return (s.Player.Combat || s.Player.Shooting || (s.Player.Aim != "" && s.Player.Aim != noID) || otherPeople(s, n.ID) > 0) && !againstPlayerNow(p, n)
		},
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if p, ok := s.ped(n.ID); (ok && p.Veh) || isCompanionNPC(n) {
				publish("action", n.Name, "FightAlongsidePlayer: skipped (in a car, or you're in one)", nil)
				return ""
			}
			target := ""
			if w := strings.ToLower(prm["target"]); w != "" {
				if t, ok := findPedByDescription(s, n.ID, w); ok {
					target = t.ID
				}
			}
			if target == "" && s.Player.Aim != "" && s.Player.Aim != noID && s.Player.Aim != n.ID {
				target = s.Player.Aim
			}
			act("fight_alongside", n, target, "")
			// (2.0.34) said once: a companion (already on your side) or anyone who just got this gets no new
			// "fighting by your side" every time they pick a new target in the same fight
			fightNoteMu.Lock()
			last := fightNoteAt[n.Key]
			fightNoteAt[n.Key] = time.Now()
			fightNoteMu.Unlock()
			if time.Since(last) < 3*time.Minute {
				return ""
			}
			if p, ok := s.ped(n.ID); ok && (n.Following || n.Guard || p.Follower || p.Guard) && p.Combat {
				return ""
			}
			return n.Name + " is fighting by your side"
		}},
	{Name: "CalmDown", Category: "Fear & fight", DefaultOn: true, Description: "Stop fighting (or fleeing, or cowering) and calm down, because you were talked down, convinced it's not worth it, or the threat is gone. Use it when {{ player.name }} de-escalates and you believe them.",
		Effect: "clears the fight, ignores the fighting around them for 15 s, faces the player", When: "fighting, fleeing or on the ground",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Combat || p.Flee || p.Ragdoll },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			act("calm_down", n, "", "")
			id := n.ID
			time.AfterFunc(15*time.Second, func() { sendCmd("ACT", "unblock", id, noID, "") })
			return n.Name + " calmed down"
		}},

	// --- Police
	{Name: "ClearWantedLevel", Category: "Police", DefaultOn: true, Description: "As a cop: let the player go and call off the chase, because they talked you out of it, bribed you or convinced you it was a misunderstanding.",
		Effect: "CLEAR_PLAYER_WANTED_LEVEL", When: "you're police and the player is wanted",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return n.Police && wanted(s) },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			act("clear_wanted", n, "", "")
			return "Officer " + lastName(n.Name) + " let you off: wanted level cleared"
		}},
	{Name: "RaiseWantedLevel", Category: "Police", DefaultOn: true, Params: `{"stars": "1-5 (optional)"}`,
		Description: "As a cop: the player is irritating you, resisting, lying or committed a crime: call it in and make them wanted (or more wanted).",
		Effect:      "VI_RAISE_PLAYER_WANTED_LEVEL", When: "you're police",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return n.Police && !isCompanionNPC(n) },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if isCompanionNPC(n) { // (2.0.72) a cop who is your companion doesn't call it in on you
				publish("action", n.Name, n.Name+" won't call it in on you: they're with you", nil)
				return ""
			}
			stars, _ := strconv.Atoi(prm["stars"])
			act("raise_wanted", n, "", strconv.Itoa(stars))
			return "Officer " + lastName(n.Name) + " called it in: you're wanted"
		}},
	{Name: "CallPolice", Category: "Police", DefaultOn: true, Experimental: true, Description: "As a civilian: call the cops on the player. Only for real crimes.",
		Effect: "VI_RAISE_PLAYER_WANTED_LEVEL to 1", When: "not police, player not wanted",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !n.Police && !wanted(s) && !isCompanionNPC(n) },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			// (2.0.72) never your own companion (follower or bodyguard), also with an older action file's rules
			if isCompanionNPC(n) {
				publish("action", n.Name, n.Name+" won't call the police on you: they're with you", nil)
				return ""
			}
			// (1.31) a call takes time: the report (and your star) comes in 6-30 s later, unless they're dead or
			// you're already wanted by then
			delay := time.Duration(6+rand.Intn(25)) * time.Second
			id, name := n.ID, n.Name
			go func() {
				time.Sleep(delay)
				w := currentWorld()
				if w == nil {
					return
				}
				if p, ok := w.ped(id); ok && p.Dead {
					publish("action", name, name+" didn't get to finish the call to the police", nil)
					return
				}
				if wanted(w) {
					return
				}
				if cur := getNPC(id); cur != nil && isCompanionNPC(*cur) {
					publish("action", name, name+" hung up: they're with you now", nil) // (2.0.72) joined you mid-call
					return
				}
				act("call_police", npcSnapshot(id), "", "")
				publish("action", name, name+"'s call went through: the police are looking for you", nil)
				emitEvent("police_called", map[string]any{}, id, "player", EmitOpts{Text: name + " reported " + playerName() + " to the police", Importance: 3})
			}()
			return n.Name + " is calling the police on you"
		}},

	// --- Items & money
	{Name: "GiveItemToPlayer", Category: "Items & money", DefaultOn: true, Params: `{"item": "one of your items"}`,
		Description: "Hand the player one of the things you're carrying.", Effect: "ViceNet inventory: moves the item to the player", When: "you carry something",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return len(n.Items) > 0 },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if prm["item"] == "" {
				return ""
			}
			if isWeaponWord(prm["item"]) {
				// (2.1.3) a holstered gun counts too: they draw it, then drop it (ViceNet.asi's drop_weapon)
				if p, ok := s.ped(n.ID); ok && (p.Armed || hasGameWeapon(n)) {
					pendingWeapon(n.ID, "player", prm["item"])
					act("drop_weapon", n, "", "")
					return n.Name + " dropped their " + prm["item"] + " at your feet: pick it up" // (2.0.18) a real drop
				}
			}
			transferItem(n.ID, "player", prm["item"])
			return n.Name + " gave you: " + prm["item"]
		}},
	{Name: "ChangeOutfit", Category: "Social", DefaultOn: true,
		Description: "Change into different clothes on purpose (getting ready to go out, freshening up, a disguise, ditching clothes the cops saw). You come back the same person in another of your looks: the clothes change, and often the hair too. Only when it really fits the moment.",
		Effect:      "swaps them for a fresh copy of themselves at the same spot in another look the game picks (the old ped is removed); memories, car and companionship carry over; once per 10 minutes", When: "on foot, not fighting, persistent or your companion",
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			return onFoot(p) && !p.Combat && (n.Persistent || isCompanionNPC(n))
		},
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if outfitChangeCooling(n.Key) {
				publish("action", n.Name, "ChangeOutfit: once every 10 minutes (skipped)", nil)
				return ""
			}
			key := n.Key
			go func() {
				time.Sleep(1500 * time.Millisecond) // their line first
				if why := changeOutfit(key); why != "" {
					publish("action", npcName(key), "ChangeOutfit: "+why, nil)
				}
			}()
			return n.Name + " changes into a different outfit"
		}},
	{Name: "ShowWeapon", Category: "Items & money", DefaultOn: true,
		Description: "Pull out your gun and show it for a few seconds, then put it away (showing off, a warning, proving you're carrying). Only if you really have one on you.",
		Effect:      "draws their best gun for about 8 s, then holsters it", When: "on foot, not fighting, and they have a gun on them",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) && !p.Combat },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			p, ok := s.ped(n.ID)
			if !ok || !(p.Armed || hasGameWeapon(n)) {
				return "" // nothing to show
			}
			act("show_weapon", n, "", "")
			return ""
		}},
	{Name: "GiveItemToPerson", Category: "Items & money", DefaultOn: true, Params: `{"item": "one of your items", "target": "who"}`,
		Description: "Hand one of your things to someone else nearby.", Effect: "ViceNet inventory", When: "you carry something and someone else is around",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return len(n.Items) > 0 && otherPeople(s, n.ID) > 0 },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			t, ok := findPedByDescription(s, n.ID, strings.ToLower(prm["target"]))
			if !ok || prm["item"] == "" {
				return ""
			}
			transferItem(n.ID, t.ID, prm["item"])
			return n.Name + " gave " + npcName(t.ID) + ": " + prm["item"]
		}},
	{Name: "AcceptItemFromPlayer", Category: "Items & money", DefaultOn: true, Params: `{"item": "what the player hands you"}`,
		Description: "Take something the player is handing you (\"here, take my sunglasses\", \"take my gun\").", Effect: "ViceNet inventory: moves it from the player to you (a gun leaves the player's inventory for real and goes into yours: you can draw and use it once the game confirms it)", When: "always",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return true },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if prm["item"] == "" {
				return ""
			}
			if isWeaponWord(prm["item"]) && s != nil && s.Player.Armed {
				// the real gun: out of the player's loadout (the game's remove); its name comes back from the game
				pendingWeapon("player", n.ID, prm["item"])
				act("drop_weapon", n, "", "player")
				return n.Name + " took your " + prm["item"]
			}
			transferItem("player", n.ID, prm["item"])
			return n.Name + " took your " + prm["item"]
		}},
	{Name: "Brawl", Category: "Combat", DefaultOn: true, Params: `{"target": "who to fight with your fists: a name or description; empty = the player"}`,
		Description: "Throw hands: a fist fight, no weapons, that stops when one of you is down to half health. Only when it's that kind of moment (an insult, a grudge, a bet). Never with the player if you're their companion.",
		Effect:      "both fight bare-handed until one is at half health; the winner is narrated and remembered", When: "on foot, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) && !p.Combat && !n.Police },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			target := "player"
			if w := strings.TrimSpace(strings.ToLower(prm["target"])); w != "" && w != "player" && w != "me" && w != strings.ToLower(playerName()) {
				t, ok := findPedByDescription(s, n.ID, w)
				if !ok || !t.Human {
					return ""
				}
				target = t.ID
			}
			if target == "player" && isCompanionNPC(n) {
				return "" // (2.1.9) a companion doesn't square up to you
			}
			return startBrawl(n, target)
		}},
	{Name: "PerformActivity", Category: "Emotes", DefaultOn: true, Params: `{"activity": "what you do with your body right now, in plain words: drink from your cup, apply sunscreen, take a selfie, smoke, stretch, check your phone, dance, cross your arms, wave someone over", "seconds": "optional: how long (5-60)"}`,
		Description: "Actually do a physical activity or gesture on the spot (drink what you're holding, put on sunscreen, take a selfie, smoke, stretch, dance...). The game's matching animation plays. Use it whenever you say or decide you're doing something like that.",
		Effect:      "the best matching game animation (group and name) plays on you", When: "on foot",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) && !p.Combat },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			what := strings.TrimSpace(prm["activity"])
			if what == "" {
				return ""
			}
			secs, _ := strconv.Atoi(strings.TrimSpace(prm["seconds"]))
			if secs < 5 {
				secs = 15
			}
			if secs > 60 {
				secs = 60
			}
			go playEmote(n.ID, n.Name, "", what, n.Male, time.Duration(secs)*time.Second)
			return ""
		}},
	{Name: "BringFriend", Category: "Social", DefaultOn: true, Params: `{"name": "who you call: someone you already know (one of your contacts or friends, by name) - they come over; or the name you give a new friend (e.g. \"Jen\"): if you say a name for them in your line, put that same first name here - they'll be called that", "who": "for a new friend, what kind, from the conversation: e.g. 'one of my girlfriends', 'an older guy I know', 'my gym buddy'; empty = a friend like you"}`,
		Description: "Bring a friend over (asked to introduce someone, bring someone along, or you want company). It can be someone the player has NEVER met: any friend of yours (a girlfriend, a cousin, a coworker...) - give them a name and say what kind of friend, and they really come; or someone you both already know, by name. If they're around here you go get them and come back together; otherwise you call them and they come over. They stay with you and follow you around; if you're the player's companion, they join the player too. Don't just say someone's coming: use this.",
		Effect:      "a friend there: you walk over, tell them, and bring them back (they join the conversation); someone you know elsewhere: they come; else a friend of the kind asked for walks in from out of sight", When: "on foot, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			return (onFoot(p) || isCompanionNPC(n)) && !p.Combat && !n.Police && !bringFriendCooling(n.Key) // (2.1) a companion in a car too
		}, // (2.0.96) once per 5 min
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if bringFriendCooling(n.Key) {
				publish("action", n.Name, "BringFriend: once every 5 minutes (skipped)", nil)
				return ""
			}
			phoneCallEmote(n) // (2.0.96) they get their phone out and call them
			msg := fetchNamedFriend(s, n, prm["name"], prm["who"])
			if msg != "" {
				noteBringFriend(n.Key) // (2.1.11) the 5 minutes only once someone is really coming (a failed try blocked every retry)
			} else {
				uiNote("alert", "ViceNet", n.Name+" couldn't get a friend to come (see the log)")
			}
			return msg
		}},
	{Name: "StepOutOfCar", Category: "Rides", DefaultOn: true, Params: `{"minutes": "how long you'll stand outside at most (1-10, default 5)"}`,
		Description: "Get out of the car and stand next to it (fed up with waiting, need air, a smoke, a call), while staying with whoever you're with: you don't leave, you just wait outside and get back in when they're ready to go.",
		Effect:      "applies ViceNet_StepOutPackage: leaves the car and waits beside it; still with the player (gets back in when the player drives off, gets out, or asks)", When: "riding in the player's car, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Inpv && s.Player.Veh && !p.Combat },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			m := 5
			fmt.Sscanf(strings.TrimSpace(prm["minutes"]), "%d", &m)
			if m < 1 || m > 10 {
				m = 5
			}
			act("step_out", n, "", fmt.Sprint(m*60000))
			registerPackage(n.ID, StepOutPackage, 40, 0, false, "none", "player", "StepOutOfCar")
			scheduleRemoval(n.ID, StepOutPackage, time.Duration(m)*time.Minute)
			return ""
		}},
	{Name: "GiveNickname", Category: "Social", DefaultOn: true, Params: `{"who": "the player, or the name of the friend you nickname", "nickname": "the nickname", "reason": "why: what they did or what about them it comes from"}`,
		Description: "Give a friend (or {{ player.name }}) a nickname, for a reason (something they did, how they look or talk, a joke between you). Only with people you know and like, and only once in a while.",
		Effect:      "you call them that from now on; both of you remember why", When: "not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Combat },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			return giveNickname(n, prm["who"], prm["nickname"], prm["reason"])
		}},
	{Name: "ChangeDestination", Category: "Rides", DefaultOn: true, Params: `{"place": "where to go instead: a business, landmark, street or district"}`,
		Description: "Riding with the player while THEY drive: put the place on their map/GPS (\"put it in the GPS\", \"put the destination in\", \"where is it?\", \"give me directions\", or they agreed to take you there). They keep driving; you just set where to.",
		Effect:      "the player's map waypoint is set to that place", When: "riding in the player's car while they drive, after they asked or agreed",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Inpv && s.Player.Veh },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			// (2.0.65) each way it can fail says so in the activity feed (it failed without a word)
			if !playerAskedRecently(n.ID, 3*time.Minute) {
				publish("action", n.Name, "ChangeDestination: skipped (you didn't ask or agree in the last 3 minutes)", nil)
				return "" // the player has to ask or agree first
			}
			pl, ok := resolvePlace(strings.TrimSpace(prm["place"]), n.ID)
			if !ok {
				publish("action", n.Name, "ChangeDestination: no place called \""+prm["place"]+"\" on the map", nil)
				return ""
			}
			if err := setWaypoint(pl.X, pl.Y, pl.Z); err != nil {
				publish("action", n.Name, "ChangeDestination: the game didn't take the waypoint ("+err.Error()+")", nil)
				return ""
			}
			noteDestName(pl.X, pl.Y, pl.Name) // (2.0.12) everyone in the car knows it by that name
			uiNote("pin", n.Name, "Heading to "+pl.Name+". Waypoint set.")
			return ""
		}},
	{Name: "LocalInteraction", Category: "Movement", DefaultOn: true, Params: `{"id": "the ID from 'Things you can do here' (L1, L2...)", "what": "what you do or buy there (optional), e.g. an apple, a coffee", "endTime": "optional, for a follower: how long it'll take, e.g. '20 minutes', 'an hour', '9 PM' (game time); say it out loud so the player knows"}`,
		Description: "Do something around you for real: what someone near you is doing (smoke, lean on the wall, sit at the bar, get on the phone, dance), sit down, walk to a shop and buy something. Use it whenever you say you'll do one of those. If you're with the player and it will take a while, give endTime AND tell them out loud how long you'll be: you leave them meanwhile and catch up after (or text them where to meet).",
		Effect:      "the game's scenario at that spot, or walking there (a buy goes into your inventory)", When: "on foot, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) && !p.Combat && !carFollowing(n.Key) },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			r := localInteraction(s, n, prm["id"], prm["what"])
			if et := strings.TrimSpace(prm["endTime"]); et != "" && (n.Following || n.Guard) {
				localUntil(n, et)
			}
			return r
		}},
	{Name: "GoSeePerson", Category: "Movement", DefaultOn: true, Experimental: true, Params: `{"name": "who to go and see: a person near the player, by name"}`,
		Description: "Go over to someone nearby to talk to them (you walk; you drive if you're in a car and it's far).",
		Effect:      "the visit sequence: drive or walk up, call out, then talk", When: "someone else you know is around",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Combat && !p.Inpv },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			want := strings.ToLower(strings.TrimSpace(prm["name"]))
			for _, q := range s.Peds {
				if q.ID == n.ID || !q.Human || q.Dead {
					continue
				}
				if nm := strings.ToLower(npcName(q.ID)); want != "" && (nm == want || strings.HasPrefix(nm, want+" ") || strings.Contains(nm, want)) {
					if msg, err := startVisit(n, q.ID, talkUrgent(n.ID), "decided to"); err == nil {
						return msg
					}
				}
			}
			return ""
		}},
	{Name: "DriveUsThere", Category: "Movement", DefaultOn: true, Experimental: true, Params: `{"place": "a place name: a business, landmark, street or district"}`,
		Description: "You're riding in the player's car: take the wheel and drive the two of you there (when it makes sense: they asked you to, they're hurt or drunk, you know the way).",
		Effect:      "once the car has stopped: you and the player swap seats (SET_PED_INTO_VEHICLE), then you drive there", When: "riding in the player's car",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Inpv && s.Player.Veh && !p.Combat },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			pl, ok := resolvePlace(prm["place"], n.ID)
			if !ok {
				publish("action", n.Name, "DriveUsThere: no place called "+prm["place"], nil)
				return ""
			}
			z := pl.Z
			if z == 0 {
				z = s.Player.Z
			}
			if s.Player.Speed > 4 {
				notify(n.Name + " will take the wheel: stop the car")
				id := n.ID
				go func() { // waits up to 30 s for the car to stop
					for i := 0; i < 60; i++ {
						time.Sleep(500 * time.Millisecond)
						if w := currentWorld(); w != nil && w.Player.Speed <= 4 {
							act("drive_us", npcSnapshot(id), "", fmt.Sprintf("%.1f,%.1f,%.1f", pl.X, pl.Y, z))
							return
						}
					}
				}()
				return n.Name + " is taking the wheel to " + pl.Name
			}
			act("drive_us", n, "", fmt.Sprintf("%.1f,%.1f,%.1f", pl.X, pl.Y, z))
			return n.Name + " is driving you to " + pl.Name
		}},
	{Name: "TakeOffAccessory", Category: "Items & money", DefaultOn: true, Experimental: true, Params: `{"item": "e.g. sunglasses, cap"}`,
		Description: "Take off your hat, cap or glasses.", Effect: "KNOCK_OFF_PED_PROP (the game drops a worn prop)", When: "on foot",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return onFoot(p) },
		run:      func(s *Snapshot, n NPC, prm map[string]string) string { act("knock_off_prop", n, "", ""); return "" }},
	{Name: "PutOnItem", Category: "Items & money", DefaultOn: true, Params: `{"item": "one of your items"}`,
		Description: "Put on something you're carrying (sunglasses, cap, chain).", Effect: "story only: the game can't dress NPCs from a plugin yet", When: "you carry something",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return len(n.Items) > 0 },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			addMemory(n.ID, "you put on your "+prm["item"])
			return ""
		}},
	{Name: "BuckPlayer", Category: "Items & money", DefaultOn: true, Params: `{"amount": "dollars"}`,
		Description: "Send the player money on BuckMe (the phone payment app).", Effect: "ledger + your carried cash; the player's wallet isn't changed in 1.1", When: "always",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return true },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			amt, _ := strconv.Atoi(strings.Trim(prm["amount"], "$ "))
			npcBucksPlayer(n.ID, amt)
			return ""
		}},
	{Name: "AcceptBuck", Category: "Items & money", DefaultOn: true, Params: `{"amount": "dollars"}`,
		Description: "Accept money the player sends you on BuckMe when they offer it.", Effect: "ledger + your carried cash (SET_PED_MONEY)", When: "always",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return true },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			amt, _ := strconv.Atoi(strings.Trim(prm["amount"], "$ "))
			buck(n.ID, amt)
			return ""
		}},

	// --- Social & places (1.3)
	{Name: "GiveContactToPlayer", Category: "Social", DefaultOn: true,
		Description: "Give {{ player.name }} your phone number: they asked for it and you're willing, you offered and they said yes, or you two are making plans to meet up. Someone you already know and get on with gives it when asked; a stranger who just walked up might not. If you say yes out loud, pick this action too (saying the number isn't enough).",
		Effect:      "you become a persistent character (ViceNet ID, name, look, bio) in this save chain", When: "they don't have your number yet, you've talked, and numbers or plans came up",
		// (2.0.61) only offered at all after a real conversation where numbers or plans came up, never to someone
		// fighting you, against you, or who attacked you in the last 2 hours (checked again in run)
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			return !hasContact(n.ID) && !p.Combat && !againstPlayerNow(p, n) && numberTalkOK(n) && !attackedPlayerRecently(n.Key)
		},
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			// (2.0.53) checked again here (the AI can name an action that wasn't offered): random people gave their
			// number without any talk of it
			// (2.0.74) not when you run it yourself from the dashboard: then they simply give it
			if hasContact(n.ID) {
				publish("action", n.Name, "GiveContactToPlayer: you already have "+n.Name+"'s number", nil)
				return ""
			}
			if prm["_forced"] != "1" && (!numberTalkOK(n) || attackedPlayerRecently(n.Key) || contactBlockedNow(s, n)) {
				publish("action", n.Name, "GiveContactToPlayer: skipped (no real conversation yet, or nobody brought up numbers or plans)", nil)
				return ""
			}
			num := phoneOf(n.ID)
			setContact(n.ID)
			go persistNPC(n.ID, "gave "+playerName()+" their number")
			addMemory(n.ID, "You gave "+playerName()+" your number, "+num+".")
			return "📱 " + n.Name + " gave you their number: " + num + " (saved to your phone)"
		}},
	{Name: "ShareNumber", Category: "Social", DefaultOn: true, Params: `{"whose": "whose number to give the player: someone you have the number of (by name)"}`,
		Description: "Give {{ player.name }} SOMEONE ELSE's phone number (a friend's, someone you know), when they ask for it and you'd share it. Say the number out loud too.",
		Effect:      "that person is saved to the player's phone", When: "you know other people's numbers",
		// (2.0.61) only when the player has just asked for a number, and never from someone fighting or against you
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			return len(n.Numbers) > 0 && !p.Combat && !againstPlayerNow(p, n) && playerAskedForNumber(n)
		},
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			if prm["_forced"] != "1" && (!playerAskedForNumber(n) || contactBlockedNow(s, n)) {
				publish("action", n.Name, "ShareNumber: skipped (nobody asked for a number, or they're against you)", nil)
				return ""
			}
			want := strings.ToLower(strings.TrimSpace(prm["whose"]))
			for _, k := range n.Numbers {
				o, ok := personaOrNPC(k)
				if !ok || want == "" || !(strings.Contains(strings.ToLower(o.Name), want) || strings.Contains(want, strings.ToLower(strings.Fields(o.Name + " x")[0]))) {
					continue
				}
				id := firstNonEmpty(o.ID, o.Key)
				setContact(id)
				go persistNPC(id, n.Name+" gave "+playerName()+" their number")
				addMemory(n.ID, "You gave "+playerName()+" "+o.Name+"'s number.")
				return "📱 " + n.Name + " gave you " + o.Name + "'s number: " + phoneOf(k) + " (saved to your phone)"
			}
			return ""
		}},
	{Name: "SitDown", Category: "Movement", DefaultOn: true, Experimental: true, Description: "Sit down on a chair, bench or stool nearby (or take a seat when invited to).",
		Effect: "TASK_USE_NEAREST_SCENARIO_TO_COORD (8 m)", When: "on foot, not already doing something, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Scen && !p.Combat },
		run:      func(s *Snapshot, n NPC, _ map[string]string) string { act("sit", n, "", ""); return "" }},
	{Name: "FindSeat", Category: "Movement", DefaultOn: true, Experimental: true, Description: "Look for the nearest chair, bench or stool around (up to 30 m) and go sit on it.",
		Effect: "TASK_USE_NEAREST_SCENARIO_TO_COORD (30 m)", When: "on foot, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Combat },
		run:      func(s *Snapshot, n NPC, _ map[string]string) string { act("seat_near", n, "", ""); return "" }},
	{Name: "UseOwnCar", Category: "Movement", DefaultOn: true, Description: "Go to your own car (it's parked nearby) and get in at the wheel, so you can drive (with the player riding along, when they asked to take your car).",
		Effect: "your own car (model, colour, plate) is brought to the nearest road; you walk over and get in. If it can't be, you say why", When: "on foot, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Combat },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			go useOwnCar(n)
			return ""
		}},
	{Name: "GoToNearestCar", Category: "Movement", DefaultOn: true, Experimental: true, Params: `{"pace": "walk or run"}`,
		Description: "Walk to the nearest empty car that ISN'T yours and get in the driver's seat (taking it). For your own car use UseOwnCar.",
		Effect:      "TASK_ENTER_VEHICLE on the closest empty vehicle within 40 m", When: "on foot, an empty car close by",
		eligible: func(p Ped, n NPC, s *Snapshot) bool {
			_, ok := nearestCar(s, p, false, 40)
			return !p.Veh && !p.Combat && ok
		},
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			p, ok := s.ped(n.ID)
			if !ok {
				return ""
			}
			v, ok := nearestCar(s, p, false, 40)
			if !ok {
				return ""
			}
			act("take_car", n, v.ID, prm["pace"])
			return ""
		}},
	{Name: "HijackNearestCar", Category: "Crime", DefaultOn: true, Experimental: true,
		Description: "Carjack: run to the nearest car someone is driving, pull them out and take it.",
		Effect:      "TASK_ENTER_VEHICLE with jacking on the closest occupied vehicle within 30 m", When: "on foot, someone driving close by",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { _, ok := nearestCar(s, p, true, 30); return !p.Veh && ok },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			p, ok := s.ped(n.ID)
			if !ok {
				return ""
			}
			v, ok := nearestCar(s, p, true, 30)
			if !ok {
				return ""
			}
			act("jack_car", n, v.ID, "")
			go emitEvent("carjacking", map[string]any{"driver": npcName(v.Driver)}, n.ID, v.Driver, EmitOpts{Text: n.Name + " is carjacking " + npcName(v.Driver), ShortLived: true, Importance: 4})
			return ""
		}},
	{Name: "StandUp", Category: "Movement", DefaultOn: true, Description: "Get up from where you're sitting, or stop what you're doing, and turn to face who you're talking to (only when you want to give them your attention: otherwise you talk from where you are, as you are).",
		Effect: "clears what they're doing and turns them to the person", When: "on foot or sitting, not a companion",
		// (2.0.80) anyone not in a car and not a companion: without it, someone standing still or sitting talks
		// from where they are (turning only their head)
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !isCompanionNPC(n) },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			sendCmd("ACT", "stand_face", n.ID, noID, "") // to you
			return ""
		}},
	{Name: "GoToLocation", Category: "Movement", DefaultOn: true, Experimental: true, Params: `{"place": "a place name: a business, landmark, street or district"}`,
		Description: "Go to a place (when you decide or agree to go somewhere): you walk there, or get your own car if it's far.", Effect: "walks; over 250 m their own car is spawned next to them and they drive", When: "on foot, not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Combat },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			pl, ok := resolvePlace(prm["place"], n.ID)
			if !ok {
				publish("action", n.Name, "GoToLocation: no place called "+prm["place"], nil)
				return ""
			}
			z := pl.Z
			if z == 0 {
				z = s.Player.Z
			}
			if travel(n, pl.X, pl.Y, z, false) == "getting their car" { // (1.20) far: their own car
				return n.Name + " gets their car to go to " + pl.Name
			}
			return n.Name + " is heading to " + pl.Name
		}},
	{Name: "DriveToLocation", Category: "Movement", DefaultOn: true, Experimental: true, Params: `{"place": "a place name: a business, landmark, street or district"}`,
		Description: "Drive yourself to a place, in the car you're in or your own car (it's brought to the road next to you). NOT when you're riding in the player's car: then the player drives (use ChangeDestination to put it on their GPS).", Effect: "their own car (spawned) or the one they're in, then drives", When: "not fighting, not riding in the player's car",
		// (2.0.10) never from the player's passenger seat: "put it in the GPS" isn't "take the wheel"
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Combat && !p.Inpv },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			pl, ok := resolvePlace(prm["place"], n.ID)
			if !ok {
				publish("action", n.Name, "DriveToLocation: no place called "+prm["place"], nil)
				return ""
			}
			z := pl.Z
			if z == 0 {
				z = s.Player.Z
			}
			if p, ok := s.ped(n.ID); ok && !p.Veh {
				travelMu.Lock()
				busy := travelPending[n.Key]
				travelPending[n.Key] = true
				travelMu.Unlock()
				if !busy {
					go fetchOwnCarAndDrive(n, pl.X, pl.Y, z) // (1.20) their own car, even for a short drive
				}
				return n.Name + " gets their car to drive to " + pl.Name
			}
			driveParkWalk(n, pl.X, pl.Y, z, pl.Name, true) // (2.0.9) park nearby and walk in, not into the building
			return n.Name + " is driving to " + pl.Name
		}},
	{Name: "LeaveInOwnCar", Category: "Movement", DefaultOn: true, Params: `{"place": "where you're going: a business, landmark, street or district", "with": "optional: who here goes with you (names, comma-separated); they ride in your car"}`,
		Description: "Leave for a place in your own car: you walk to your car (brought to the road next to you), get in at the wheel and drive off there. For when you decide or agree to go somewhere, e.g. people here talking about heading out somewhere together. Anyone named in 'with' rides along.",
		Effect:      "their own car (model, colour, plate) on the nearest road; they get in and drive to the place, park and walk in; the people named get in as passengers and walk in with them", When: "on foot, not fighting, not the player's companion",
		// (2.0.66) not for companions: they stay with the player (StopFollowing first)
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !p.Veh && !p.Combat && !n.Following && !n.Guard },
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			pl, ok := resolvePlace(prm["place"], n.ID)
			if !ok {
				publish("action", n.Name, "LeaveInOwnCar: no place called "+prm["place"], nil)
				return ""
			}
			if p, ok := s.ped(n.ID); ok && (p.Follower || p.Guard || carFollowing(n.Key) || inRide(n.ID)) {
				publish("action", n.Name, "LeaveInOwnCar: "+n.Name+" is with you (a companion or a ride), stays", nil)
				return ""
			}
			z := pl.Z
			if z == 0 {
				z = s.Player.Z
			}
			var with []string
			var names []string
			for _, w := range strings.Split(prm["with"], ",") {
				w = strings.ToLower(strings.TrimSpace(w))
				if w == "" || w == "me" || w == "player" || w == "you" {
					continue
				}
				t, ok := findPedByDescription(s, n.ID, w)
				if !ok || t.ID == n.ID || t.Veh || t.Combat || t.Dead || t.Follower || t.Guard || len(with) >= 3 {
					continue
				}
				if m := npcSnapshot(t.ID); m.Following || m.Guard {
					continue // the player's companion stays with the player
				}
				getNPC(t.ID)
				with = append(with, t.ID)
				names = append(names, npcName(t.ID))
			}
			travelMu.Lock()
			busy := travelPending[n.Key]
			travelPending[n.Key] = true
			travelMu.Unlock()
			if busy {
				return ""
			}
			go leaveInOwnCar(n, pl, z, with)
			if len(names) > 0 {
				return n.Name + " heads to their car with " + strings.Join(names, ", ") + " to go to " + pl.Name
			}
			return n.Name + " heads to their car to go to " + pl.Name
		}},
	{Name: "FollowPlayerInCar", Category: "Companion", DefaultOn: true, Experimental: true,
		Description: "Get in a car (yours, or one nearby) and follow {{ player.name }}'s car.", Effect: "TASK_ENTER_VEHICLE, then TASK_VEHICLE_ESCORT behind the player's car",
		When:     "the player is in a vehicle, you're not fighting",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return s.Player.Veh && !p.Combat },
		run: func(s *Snapshot, n NPC, _ map[string]string) string {
			// (2.0.2) their own car first (spawned now if it isn't nearby), so one ask is enough; else the closest
			if p, ok := s.ped(n.ID); ok && !p.Veh {
				if veh, how := ownCarNear(n); veh != "" {
					releaseForAction(n.ID, 120*time.Second)
					act("car_follow", n, veh, "")
					return n.Name + " gets in " + how + " to follow you"
				}
			}
			act("car_follow", n, "", "")
			return n.Name + " is following you in their car"
		}},
}

func lastName(n string) string {
	f := strings.Fields(n)
	if len(f) == 0 {
		return n
	}
	return f[len(f)-1]
}

func otherPeople(s *Snapshot, self string) int {
	c := 0
	for _, p := range s.Peds {
		if p.ID != self && p.Human && !p.Dead {
			c++
		}
	}
	return c
}

func actionByName(name string) *ActionDef {
	regMu.RLock()
	defer regMu.RUnlock()
	return registry[strings.ToLower(strings.TrimSpace(name))]
}

func actionEnabled(name string) bool {
	cfgMu.RLock()
	on := cfg.ActionsEnabled
	st, ok := cfg.Actions[name]
	cfgMu.RUnlock()
	if !on {
		return false
	}
	if ok {
		return st.Enabled
	}
	if a := actionByName(name); a != nil {
		return a.File.Enabled
	}
	return false
}

func eligibleActions(s *Snapshot, n NPC) []*ActionDef {
	if s == nil {
		return nil
	}
	return eligibleFor(n.ID)
}

func actionListText(list []*ActionDef, actor ...string) string {
	who := ""
	if len(actor) > 0 {
		who = actor[0]
	}
	var b strings.Builder
	for _, a := range list {
		fmt.Fprintf(&b, "- `%s`", a.Name)
		if a.Params != "" {
			fmt.Fprintf(&b, " PARAMS: %s", a.Params)
		}
		fmt.Fprintf(&b, " — %s\n", renderDescription(a, who))
	}
	return strings.TrimSpace(b.String())
}

var actionLineRe = regexp.MustCompile("(?mi)^\\s*[*_`]*ACTION[*_`]*:[*_`]*\\s*`?([A-Za-z_]+)`?[*_`]*(?:\\s+PARAMS:\\s*(\\{.*\\}))?\\s*$")

// splitAction separates the spoken text from an "ACTION: Name PARAMS: {...}" line.
func splitAction(reply string) (speech, action string, params map[string]string) {
	m := actionLineRe.FindStringSubmatchIndex(reply)
	if m == nil {
		return cleanSpeech(reply), "", nil
	}
	action = reply[m[2]:m[3]]
	if m[4] >= 0 {
		var raw map[string]any
		if json.Unmarshal([]byte(reply[m[4]:m[5]]), &raw) == nil {
			params = map[string]string{}
			for k, v := range raw {
				if l, ok := v.([]any); ok { // (1.27) arrays (GroupMeet members): comma-separated
					var parts []string
					for _, x := range l {
						parts = append(parts, strings.TrimSpace(fmt.Sprint(x)))
					}
					params[k] = strings.Join(parts, ",")
					continue
				}
				params[k] = fmt.Sprint(v)
			}
		}
	}
	speech = reply[:m[0]] + reply[m[1]:]
	if i := actionLineRe.FindStringIndex(speech); i != nil {
		speech = speech[:i[0]]
	}
	return cleanSpeech(speech), action, params
}

var stageRe = regexp.MustCompile(`\([^)]{1,60}\)|\[[^\]]{1,40}\]`) // (1.30) *roleplay* stays: it's shown, not spoken

// cleanSpeech: one spoken line without quotes, name prefixes or stage directions.
func cleanSpeech(s string) string {
	s = strings.TrimSpace(s)
	s = stageRe.ReplaceAllString(s, "")
	lines := strings.Split(s, "\n")
	var keep []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if ll := strings.ToLower(strings.TrimLeft(l, "* ")); strings.HasPrefix(ll, "tone:") || strings.HasPrefix(ll, "tone :") || strings.HasPrefix(ll, "emote:") || strings.HasPrefix(ll, "action:") {
			continue
		}
		if i := strings.Index(l, ":"); i > 0 && i < 30 && !strings.Contains(l[:i], " ") {
			l = strings.TrimSpace(l[i+1:])
		}
		keep = append(keep, l)
	}
	s = strings.Join(keep, " ")
	s = strings.Trim(s, "\"“” ")
	return noConspiracy(strings.Join(strings.Fields(s), " "))
}

// noConspiracy (1.16.2): sentences about conspiracy theories are dropped, whatever the model writes.
var conspiracyRe = regexp.MustCompile(`(?i)\b(5g|conspirac\w*|chemtrail\w*|illuminati|lizard people|reptilian\w*|flat earth|new world order|deep state|microchip\w*|false flag|sheeple|wake up people|they don'?t want you to know|the matrix|simulation theory|qanon|bill gates)\b`)
var sentenceRe = regexp.MustCompile(`[^.!?]+[.!?]*`)

func noConspiracy(s string) string {
	if !conspiracyRe.MatchString(s) {
		return s
	}
	var keep []string
	for _, sen := range sentenceRe.FindAllString(s, -1) {
		if !conspiracyRe.MatchString(sen) {
			keep = append(keep, strings.TrimSpace(sen))
		}
	}
	return strings.Join(keep, " ")
}

// runAction carries out an action an NPC chose, with an on-screen notification for the big ones.
func runAction(s *Snapshot, n NPC, name string, params map[string]string) {
	a := actionByName(name)
	if a == nil || !actionEnabled(a.Name) {
		publish("action", n.Name, fmt.Sprintf("%s chose %q, which isn't an enabled action", n.Name, name), nil)
		return
	}
	if params == nil {
		params = map[string]string{}
	}
	// (2.0.74) "Companions join your fights": in the middle of a fight a companion doesn't cower, flee, put their
	// hands up or quit on you (the game's combat AI has them fighting; these would pull them out of it)
	switch a.Name {
	case "Cower", "Flee", "HandsUp", "StopFollowing":
		if C().CompanionsFight && isCompanionNPC(n) && combatActive(n.ID) && params["_forced"] != "1" {
			publish("action", n.Name, n.Name+" chose "+a.Name+" mid-fight: skipped (they're with you, Companions join your fights)", nil)
			return
		}
	}
	// (1.27) the same action with the same details for the same person right after the last one: skipped
	sig := actionSig(n.Key, a.Name, params)
	phoneActMu.Lock()
	if t, ok := phoneActLast["act|"+sig]; ok && time.Since(t) < 45*time.Second {
		phoneActMu.Unlock()
		publish("action", n.Name, a.Name+": the same action a moment ago (duplicate skipped)", nil)
		return
	}
	phoneActLast["act|"+sig] = time.Now()
	phoneActMu.Unlock()
	t0 := time.Now()
	msg := a.run(s, n, params)
	delete(params, "_forced")
	noteDone(n.Key, a.Name, params)
	vars := map[string]any{"actor": actorInfo(n.ID), "player": playerInfo(), "params": params, "npc": actorInfo(n.ID)}
	if a.File.Notification != "" {
		if t, err := renderString(a.Name+".notification", a.File.Notification, vars); err == nil {
			msg = strings.TrimSpace(t)
		}
	}
	if msg != "" && !noticeShownSince(t0) { // (2.0.89) the action already put up its own notice: not a second one
		notify(msg)
	}
	addMemory(n.ID, "you decided to: "+strings.ToLower(strings.TrimSuffix(renderDescription(a, n.ID), ".")))
	pj, _ := json.Marshal(params)
	publish("action", n.Name, n.Name+" → "+a.Name+" "+string(pj), nil)
	docDialogue(fmt.Sprintf("[action] %s → %s %s", n.Name, a.Name, pj))
	text := n.Name + " " + actionPast(a.Name)
	if a.File.EventString != "" {
		if t, err := renderString(a.Name+".eventString", a.File.EventString, vars); err == nil && strings.TrimSpace(t) != "" {
			text = strings.TrimSpace(t)
		}
	}
	data := map[string]any{"action": a.Name, "params": params}
	emitEvent("action", data, n.ID, "", EmitOpts{Text: text, Importance: 2, ShortLived: a.File.IsShortLived || a.Source == "file"})
}

func actionPast(name string) string {
	switch name {
	case "FollowPlayer":
		return "started following the player"
	case "BecomeCompanion":
		return "became the player's companion (bodyguard)"
	case "StopFollowing":
		return "stopped following the player"
	case "WalkAway":
		return "walked away"
	case "Flee":
		return "ran away from the player"
	case "HandsUp":
		return "put their hands up"
	case "Cower":
		return "cowered in fear"
	case "AttackPlayer":
		return "attacked the player"
	case "AttackPerson":
		return "attacked someone"
	case "FightAlongsidePlayer":
		return "joined the fight on the player's side"
	case "CallPolice":
		return "called the police on the player"
	case "ClearWantedLevel":
		return "let the player off and called off the police"
	case "RaiseWantedLevel":
		return "reported the player to the police"
	}
	return "did: " + name
}

func findPedByDescription(s *Snapshot, self, want string) (Ped, bool) {
	if s == nil {
		return Ped{}, false
	}
	for _, p := range s.Peds {
		if p.ID == self || p.Dead {
			continue
		}
		n := getNPC(p.ID)
		if n != nil && want != "" && (strings.Contains(strings.ToLower(n.Name), want) || strings.Contains(want, strings.ToLower(lastName(n.Name)))) {
			return p, true
		}
	}
	best, bd := Ped{}, 1e9
	for _, p := range s.Peds {
		if p.ID == self || p.Dead || !p.Human {
			continue
		}
		if strings.Contains(want, "woman") && p.Male || (strings.Contains(want, "man") && !strings.Contains(want, "woman") && !p.Male) {
			continue
		}
		if strings.Contains(want, "cop") || strings.Contains(want, "police") || strings.Contains(want, "officer") {
			if !isCopGroup(p.Grp) {
				continue
			}
		}
		if d := s.distToPlayer(p); d < bd {
			best, bd = p, d
		}
	}
	return best, bd < 1e9
}

func onCompanionLost(id string) {
	n := npcSnapshot(id)
	if companionDropped(id) {
		return // (1.29) a persistent follower the game dropped: brought back
	}
	setFollowing(id, false, false)
	if n.Name != "someone" {
		uiToast(n.Name + " is no longer with you")
		publish("action", n.Name, n.Name+" is gone (dead or despawned)", nil)
	}
}

// useOwnCar (1.31): their own car near them, or a line saying why not (never a random car or a bike).
func useOwnCar(n NPC) {
	veh, how := ownCarNear(n)
	if veh == "" {
		why := map[string]string{
			"no road close to them": "there's no road anywhere near here to get the car to",
			"no car on record":      "your car isn't around (it's in the shop)",
			"indoors":               "you're inside a building: your car can only be brought round once you're out on the street", // (2.0.91)
		}[how]
		if why == "" {
			why = "your car is parked too far off to get to from here"
		}
		trig := fmt.Sprintf("(You went to get your car but %s. Tell %s, short, and suggest what to do instead.)", why, playerName())
		requestSpeak(P1Directed, "own-car", trig, 0, func(ts *SpeechTurn) { npcRespondT(n.ID, "player", trig, 1, ts) })
		publish("action", n.Name, n.Name+" couldn't get their car ("+how+")", nil)
		return
	}
	releaseForAction(n.ID, 90*time.Second)
	act("take_car", n, veh, "")
	publish("action", n.Name, n.Name+" goes to their car ("+how+")", nil)
}

// familiarWithPlayer (2.0.2): a friend, a close friend, a partner, or an acquaintance they like.
func familiarWithPlayer(n NPC) bool {
	r := getRelation(n.Key, "player")
	switch relationLevel(r) {
	case "friend", "close friend", "confidant", "partner":
		return true
	case "acquaintance":
		return r.Affinity >= 20
	}
	return false
}

// Recent actions (2.0.2): what each NPC did lately, so they know it (in their prompt) and don't do it again.
type doneAct struct {
	Name, Detail string
	At           time.Time
}

var (
	doneMu   sync.Mutex
	doneActs = map[string][]doneAct{}
)

func noteDone(key, name string, params map[string]string) {
	var d []string
	for k, v := range params {
		if v != "" && !strings.HasPrefix(k, "_") {
			d = append(d, k+": "+truncate(v, 40))
		}
	}
	sort.Strings(d)
	doneMu.Lock()
	l := append(doneActs[key], doneAct{name, strings.Join(d, ", "), time.Now()})
	if len(l) > 8 {
		l = l[len(l)-8:]
	}
	doneActs[key] = l
	doneMu.Unlock()
}

// recentActsNote: "Things you did lately: FollowPlayer (3 min ago); GetInCar (car: C2, 1 min ago)."
func recentActsNote(key string) []string {
	doneMu.Lock()
	l := append([]doneAct(nil), doneActs[key]...)
	doneMu.Unlock()
	var parts []string
	for i := len(l) - 1; i >= 0 && len(parts) < 5; i-- {
		a := l[i]
		if time.Since(a.At) > 45*time.Minute {
			break
		}
		d := humanAgo(a.At) + " ago"
		if a.Detail != "" {
			d = a.Detail + "; " + d
		}
		parts = append(parts, a.Name+" ("+d+")")
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{"Actions you took lately (they happened; don't repeat one unless it's really needed again): " + strings.Join(parts, ", ")}
}

var (
	fightNoteMu sync.Mutex
	fightNoteAt = map[string]time.Time{}
)

var (
	numberTalkRe = regexp.MustCompile(`(?i)\b(numbers?|digits|phone|cell|contact|text me|text you|hit me up|call me|call you|hmu|reach you|reach me|whatsapp|insta|snap)\b`)
	plansTalkRe  = regexp.MustCompile(`(?i)\b(meet up|meet you|meet me|link up|hang out|get together|tomorrow|tonight|this weekend|next week|later today|some time|sometime|grab (a )?(drink|food|coffee|dinner|lunch|bite)|dinner|drinks|date|plans?)\b`)
)

// numberTalkOK (2.0.53): someone gives the player their number only after a real conversation (at least 3 lines
// from each of them in the last 30 minutes) in which numbers came up or they were making plans.
func numberTalkOK(n NPC) bool {
	pn := playerName()
	mine, theirs, topic := 0, 0, false
	for i := len(n.History) - 1; i >= 0 && i >= len(n.History)-16; i-- {
		l := n.History[i]
		if time.Since(l.Time) > 30*time.Minute {
			break
		}
		switch l.Speaker {
		case n.Name:
			mine++
		case pn, "player":
			theirs++
		default:
			continue
		}
		if numberTalkRe.MatchString(l.Text) || plansTalkRe.MatchString(l.Text) {
			topic = true
		}
	}
	if mine >= 3 && theirs >= 3 && topic {
		return true
	}
	// (2.0.77) you asked them for it: offered, and they decide in character. Before, it wasn't offered at all
	// until three lines each, so they could only turn you down out loud, even someone you already know
	return playerAskedForNumber(n)
}

// leaveInOwnCar (2.0.66): LeaveInOwnCar. Their own car on the road by them; they get in at the wheel, the people
// going with them get in as passengers (up to 15 s more), and they drive there, park and walk in; the passengers
// get out and walk in after them.
func leaveInOwnCar(n NPC, pl Place, z float64, with []string) {
	defer func() { travelMu.Lock(); delete(travelPending, n.Key); travelMu.Unlock() }()
	arg := fmt.Sprintf("%.1f,%.1f,%.1f", pl.X, pl.Y, z)
	veh, how := ownCarNear(n)
	if veh == "" {
		time.Sleep(1500 * time.Millisecond)
		veh, how = ownCarNear(n)
	}
	if veh == "" {
		docWrite("travel", n.Name+": couldn't get their own car ("+how+"); walking to "+pl.Name)
		publish("action", n.Name, n.Name+" couldn't get their car ("+how+") and walks to "+pl.Name, nil)
		act("goto", n, "", arg)
		for _, id := range with {
			sendCmd("ACT", "goto", id, noID, arg)
		}
		return
	}
	releaseForAction(n.ID, 2*time.Minute)
	act("take_car", n, veh, "")
	for _, id := range with {
		releaseForAction(id, 2*time.Minute)
		sendCmd("ACT", "ride_in", id, veh, "")
	}
	publish("action", n.Name, n.Name+" goes to their car ("+how+") to leave for "+pl.Name, nil)
	in := false
	var inAt time.Time
	for t0 := time.Now(); time.Since(t0) < 50*time.Second; time.Sleep(time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(n.ID)
		if !ok || p.Dead || p.Combat {
			return // gone, or a fight: the fight comes first
		}
		if p.Veh && !in {
			in, inAt = true, time.Now()
		}
		if !in {
			if time.Since(t0) > 35*time.Second {
				break
			}
			continue
		}
		all := true
		for _, id := range with {
			if q, ok := s.ped(id); ok && !q.Dead && !q.Combat && !q.Veh {
				all = false
			}
		}
		if all || time.Since(inAt) > 15*time.Second {
			break
		}
	}
	if !in {
		docWrite("travel", n.Name+" didn't get into their car in time; walking to "+pl.Name)
		act("goto", n, "", arg)
		for _, id := range with {
			sendCmd("ACT", "goto", id, noID, arg)
		}
		return
	}
	var riders []string
	if s := currentWorld(); s != nil {
		for _, id := range with {
			if q, ok := s.ped(id); ok && q.Veh && !q.Dead {
				riders = append(riders, id)
			}
		}
	}
	driveParkWalk(n, pl.X, pl.Y, z, pl.Name, true)
	docWrite("travel", fmt.Sprintf("%s drives off to %s in their own car (%d riding along)", n.Name, pl.Name, len(riders)))
	if len(riders) == 0 {
		return
	}
	// the passengers: out when the driver is out at the other end, then in after them
	time.Sleep(5 * time.Second)
	for t0 := time.Now(); time.Since(t0) < 12*time.Minute; time.Sleep(2 * time.Second) {
		s := currentWorld()
		if s == nil {
			continue
		}
		p, ok := s.ped(n.ID)
		if ok && (p.Dead || !p.Veh) {
			for _, id := range riders {
				if q, ok := s.ped(id); ok && q.Veh && !q.Dead {
					sendCmd("ACT", "leave_vehicle", id, noID, "")
				}
			}
			time.Sleep(3 * time.Second)
			for _, id := range riders {
				sendCmd("ACT", "goto", id, noID, arg)
			}
			return
		}
	}
}
