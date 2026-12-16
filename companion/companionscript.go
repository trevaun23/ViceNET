package main

import (
	"sync"
	"time"
)

// (2.0.57) Which in-game script a companion runs, from Settings (companion_script):
//   - "bodyguard" (the default since 2.0.16): ViceNet_BodyguardPackage - your relationship group, fights to the
//     end, events blocked, steps into your fights;
//   - "follow": the plain follower script (as before 2.0.16) - follows you and rides along, keeps their own
//     relationship group and reactions, no bodyguard combat settings.
// Both run the same follow and car-follow code in ViceNet.asi. Changing the setting switches the companions you
// already have, live (switchCompanionScripts). Someone held at gunpoint (ForcedToFollow) always gets the plain one.

func companionGuard() bool { return C().CompanionScript != "follow" }

func companionCmd() string {
	if companionGuard() {
		return "bodyguard"
	}
	return "follow"
}

var (
	scriptSwitchMu sync.Mutex
	scriptSwitchAt = map[string]time.Time{}
)

// switchCompanionScripts: called with every world update (companionpkgs): a companion whose game-side script
// doesn't match the setting is switched over (at most once every 10 s each).
func switchCompanionScripts(s *Snapshot) {
	want := companionGuard()
	for _, p := range s.Peds {
		if p.Dead || !(p.Follower || p.Guard) || p.Guard == want {
			continue
		}
		n := npcSnapshot(p.ID)
		if !n.Following || n.Captive || n.Deceased {
			continue
		}
		scriptSwitchMu.Lock()
		if time.Since(scriptSwitchAt[p.ID]) < 10*time.Second {
			scriptSwitchMu.Unlock()
			continue
		}
		scriptSwitchAt[p.ID] = time.Now()
		scriptSwitchMu.Unlock()
		if want {
			sendCmd("ACT", "bodyguard", p.ID, noID, "")
		} else {
			sendCmd("ACT", "unguard", p.ID, noID, "")
		}
		withNPC(p.ID, func(x *NPC) { x.Guard = want })
		followMu.Lock()
		followChanged[p.ID] = time.Now()
		followMu.Unlock()
		go companionPackages(p.ID, true, want)
		docWrite("companion", n.Name+": companion script switched to "+map[bool]string{true: "bodyguard", false: "plain follow"}[want]+" (Settings)")
	}
}
