package main

// Weapon actions (2.0.20), through the game's own script commands VIper documents:
//   - FireWarningShots: a few shots into the air (SET_PED_SHOOTS_AT_COORD) to scare people off;
//   - DropYourGun: drop the gun in your hands (DROP_PED_WEAPON): surrendering, backing down, "put it down!";
//   - the player handing an NPC their gun now really takes it out of the player's inventory
//     (REMOVE_WEAPON_FROM_PED, after the player's hands are emptied).

func weaponActions() []*ActionDef {
	return []*ActionDef{
		{Name: "FireWarningShots", Category: "Fear & fight", DefaultOn: true,
			Description: "Fire a few warning shots into the air to scare someone off or break something up (only with a gun in your hands).",
			Effect:      "shoots into the air above them for ~2 s", When: "holding a gun, on foot",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Armed && p.Wpn != 0 && !p.Veh && !n.Police },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				act("shoot_air", n, "", "")
				return n.Name + " fired warning shots into the air"
			}},
		{Name: "DropYourGun", Category: "Fear & fight", DefaultOn: true,
			Description: "Drop the gun in your hands: you're surrendering, backing down, or were told to put it down at gunpoint.",
			Effect:      "drops the held gun on the ground", When: "holding a gun",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return p.Armed && p.Wpn != 0 },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				act("drop_gun", n, "", "")
				forgetGivenAll(n.Key) // (2.1.3) not theirs to get back on the next spawn
				return n.Name + " dropped their gun"
			}},
	}
}

func init() { actionDefs = append(actionDefs, weaponActions()...) }
