package main

// MeetPlayer in person (1.14): the same meeting as the phone's MeetPlayer (phone.go): the NPC heads there,
// the map gets a waypoint, a despawned persistent NPC is respawned there when the player gets close.
func init() {
	actionDefs = append(actionDefs, &ActionDef{Name: "MeetPlayer", Category: "Social", DefaultOn: true,
		Params:      `{"place": "a place name: a business, landmark, street or district"}`,
		Description: "Agree to meet the player somewhere later: you go there and wait; they get a map waypoint.",
		Effect:      "a meeting (Phone & Texts page): walks or drives there, waits; the player's map waypoint is set", When: "not police",
		eligible: func(p Ped, n NPC, s *Snapshot) bool { return !n.Police && !(n.Following || p.Follower) }, // (2.0.42) not your companions: they're with you
		run: func(s *Snapshot, n NPC, prm map[string]string) string {
			m, err := scheduleMeeting(n, prm["place"])
			if err != nil {
				publish("action", n.Name, "MeetPlayer: "+err.Error(), nil)
				return ""
			}
			return n.Name + " will meet you at " + m.Place
		}})
}
