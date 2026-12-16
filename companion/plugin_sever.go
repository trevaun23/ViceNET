package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sever (after SeverActions): an action pack with money that means something, fists, and follower rapport.
//   Debts & tabs   LendMoneyToPlayer, PutOnTab, DemandPayment, ForgiveDebt, Extort, BorrowFromPlayer, RepayPlayer.
//                  The player pays by sending BuckMe; whatever they send someone they owe comes off the debt.
//                  (The player's real wallet can't be read or changed safely, so it's ViceNet's ledger plus the
//                  NPC's carried cash, the same as BuckMe.)
//   Fists          StartBrawl (both put weapons away and fight), SetCombatStyle (aggressive / cautious / normal).
//   Rapport        followers' rapport, trust and loyalty move with what happens (paid, ignored, put in danger,
//                  fought for) and show up in their prompt; very low loyalty makes leaving an option.
//   Fatigue        optional and ViceNet-only (the game has no NPC needs): long days on the move make followers
//                  tired; Rest sits them down.

type svDebt struct {
	Key      string    `json:"key"` // NPC key
	Name     string    `json:"name"`
	Owes     string    `json:"owes"` // "player" (player owes them) | "npc" (they owe the player)
	Amount   int       `json:"amount"`
	Why      string    `json:"why"`
	Demanded time.Time `json:"demanded,omitempty"`
	Due      time.Time `json:"due,omitempty"`
	Since    time.Time `json:"since"`
}

type svBond struct {
	Rapport, Trust, Loyalty float64 // -100..100
	Fatigue                 float64 // 0..100
	LastSeen                time.Time
}

var (
	svMu      sync.Mutex
	svDebts   = map[string]*svDebt{} // key + "|" + owes
	svBonds   = map[string]*svBond{}
	svBucked  = map[string]int{} // last seen NPC.Bucked per key
	svLog     []string
	svLoaded  bool
	svLastSav time.Time
)

func svFile() string { return filepath.Join(chainDir(), "plugin_sever.json") }

func svLoad() {
	if svLoaded {
		return
	}
	svLoaded = true
	b, err := os.ReadFile(svFile())
	if err != nil {
		return
	}
	var st struct {
		Debts map[string]*svDebt
		Bonds map[string]*svBond
	}
	if json.Unmarshal(b, &st) == nil {
		if st.Debts != nil {
			svDebts = st.Debts
		}
		if st.Bonds != nil {
			svBonds = st.Bonds
		}
	}
}

func svSave() {
	b, _ := json.MarshalIndent(map[string]any{"Debts": svDebts, "Bonds": svBonds}, "", " ")
	_ = os.WriteFile(svFile(), b, 0644)
	svLastSav = time.Now()
}

func svNote(s string) {
	svLog = append(svLog, time.Now().Format("15:04:05")+"  "+s)
	if len(svLog) > 30 {
		svLog = svLog[len(svLog)-30:]
	}
	publish("action", "Sever", s, nil)
}

func svAmount(s string) int {
	v, _ := strconv.Atoi(strings.NewReplacer("$", "", ",", "", " ", "").Replace(s))
	if v < 0 {
		v = -v
	}
	return v
}

func svDebtOf(key, owes string) *svDebt { return svDebts[key+"|"+owes] }

func svAdd(n NPC, owes string, amt int, why string) *svDebt {
	d := svDebtOf(n.Key, owes)
	if d == nil {
		d = &svDebt{Key: n.Key, Name: n.Name, Owes: owes, Since: time.Now()}
		svDebts[n.Key+"|"+owes] = d
	}
	d.Amount += amt
	if why != "" {
		d.Why = why
	}
	svSave()
	return d
}

func init() {
	registerPlugin(&Plugin{
		ID: "sever", Name: "Sever", Inspired: "SeverActions",
		Description: "Debts, tabs and extortion that NPCs remember and collect on; fist fights and fighting styles; followers whose rapport, trust and loyalty move with how you treat them.",
		Settings: []PluginSetting{
			{Key: "debts", Label: "Debts, tabs & extortion", Type: "bool", Default: true},
			{Key: "max_loan", Label: "Largest loan an NPC will give ($)", Type: "number", Default: 5000.0, Min: 50, Max: 1000000, Step: 50},
			{Key: "due_min", Label: "After a demand, they expect payment within (real minutes)", Type: "number", Default: 20.0, Min: 2, Max: 240, Step: 1},
			{Key: "collectors", Label: "Unpaid demands can turn violent", Help: "Past the deadline, people you owe may come at you (their call in conversation; the Attack actions are offered).", Type: "bool", Default: true},
			{Key: "fists", Label: "Brawls & combat styles", Type: "bool", Default: true},
			{Key: "rapport", Label: "Follower rapport, trust & loyalty", Type: "bool", Default: true},
			{Key: "leave_below", Label: "Followers may quit when loyalty drops below", Type: "number", Default: -40.0, Min: -100, Max: 0, Step: 5},
			{Key: "fatigue", Label: "Follower fatigue (ViceNet-only; the game has no NPC needs)", Type: "bool", Default: false},
			{Key: "fatigue_h", Label: "Real hours on the move until exhausted", Type: "number", Default: 2.0, Min: 0.25, Max: 12, Step: 0.25},
		},
		Actions: svActions, Tick: svTick, Context: svContext, Status: svStatus,
		Command: func(p *Plugin, cmd string, args map[string]string) (any, error) {
			svMu.Lock()
			defer svMu.Unlock()
			svLoad()
			switch cmd {
			case "clear_debt":
				delete(svDebts, args["id"])
				svSave()
				return "cleared", nil
			case "reset_bonds":
				svBonds = map[string]*svBond{}
				svSave()
				return "rapport reset", nil
			}
			return nil, fmt.Errorf("unknown command %q", cmd)
		},
	})
}

func svActions() []*ActionDef {
	p := pluginByID("sever")
	debts := func() bool { return p.on("debts") }
	owedBy := func(n NPC, owes string) int {
		svMu.Lock()
		defer svMu.Unlock()
		svLoad()
		if d := svDebtOf(n.Key, owes); d != nil {
			return d.Amount
		}
		return 0
	}
	return []*ActionDef{
		{Name: "LendMoneyToPlayer", Params: `{"amount": "dollars", "why": "what it's for"}`, Category: "Debts",
			Description: "Lend the player money; they owe it back. Only if you trust them and can afford it.",
			Effect:      "sends it on BuckMe and writes it down as a debt", When: "debts on",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() && !n.Police },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				amt := svAmount(prm["amount"])
				if amt <= 0 || float64(amt) > p.num("max_loan") {
					return ""
				}
				npcBucksPlayer(n.ID, amt)
				svMu.Lock()
				svLoad()
				d := svAdd(n, "player", amt, prm["why"])
				svNote(fmt.Sprintf("%s lent you $%d (you owe $%d)", n.Name, amt, d.Amount))
				svMu.Unlock()
				addMemory(n.ID, fmt.Sprintf("You lent %s $%d. They owe you $%d.", playerName(), amt, d.Amount))
				return fmt.Sprintf("You owe %s $%s", n.Name, commas(d.Amount))
			}},
		{Name: "PutOnTab", Params: `{"amount": "dollars", "for": "what"}`, Category: "Debts",
			Description: "Let the player owe you for something instead of paying now.",
			Effect:      "adds to what the player owes you", When: "debts on",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				amt := svAmount(prm["amount"])
				if amt <= 0 {
					return ""
				}
				svMu.Lock()
				svLoad()
				d := svAdd(n, "player", amt, prm["for"])
				svNote(fmt.Sprintf("%s put $%d on your tab for %s", n.Name, amt, prm["for"]))
				svMu.Unlock()
				return fmt.Sprintf("On %s's tab: $%s", n.Name, commas(d.Amount))
			}},
		{Name: "DemandPayment", Params: `{"deadline_min": "real minutes the player gets to pay (empty = the plugin's default)"}`, Category: "Debts", Description: "Tell the player it's time to pay what they owe you, with a deadline.",
			Effect: "starts the clock on the debt", When: "the player owes you",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() && owedBy(n, "player") > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				mins := p.num("due_min")
				if v := svAmount(prm["deadline_min"]); v > 0 && v <= 600 {
					mins = float64(v)
				}
				msg := ""
				svMu.Lock()
				svLoad()
				d := svDebtOf(n.Key, "player")
				if d != nil {
					d.Demanded = time.Now()
					d.Due = time.Now().Add(time.Duration(mins * float64(time.Minute)))
					svSave()
					svNote(fmt.Sprintf("%s wants their $%d", n.Name, d.Amount))
					msg = fmt.Sprintf("%s wants their $%s within %d minutes", n.Name, commas(d.Amount), int(mins))
				}
				svMu.Unlock()
				return msg
			}},
		{Name: "Extort", Params: `{"amount": "dollars"}`, Category: "Debts",
			Description: "Shake the player down: they pay you or there'll be trouble. Only if you're the type and have the upper hand.",
			Effect:      "the player now owes you, payment demanded", When: "debts on, not police",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() && !n.Police && !n.Following },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				amt := svAmount(prm["amount"])
				if amt <= 0 {
					return ""
				}
				svMu.Lock()
				svLoad()
				d := svAdd(n, "player", amt, "protection")
				d.Demanded = time.Now()
				d.Due = time.Now().Add(time.Duration(p.num("due_min") * float64(time.Minute)))
				svSave()
				svNote(fmt.Sprintf("%s is shaking you down for $%d", n.Name, amt))
				svMu.Unlock()
				return fmt.Sprintf("%s wants $%s", n.Name, commas(amt))
			}},
		{Name: "ForgiveDebt", Params: `{"amount": "dollars to let go (empty = all of it)"}`, Category: "Debts", Description: "Let the player off (some of) what they owe you.",
			Effect: "takes it off the debt (all of it when no amount)", When: "the player owes you",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() && owedBy(n, "player") > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				amt := svAmount(prm["amount"])
				svMu.Lock()
				svLoad()
				d := svDebtOf(n.Key, "player")
				msg := n.Name + " let your debt go"
				if d != nil && amt > 0 && amt < d.Amount {
					d.Amount -= amt
					msg = fmt.Sprintf("%s let $%s of your debt go ($%s left)", n.Name, commas(amt), commas(d.Amount))
				} else {
					delete(svDebts, n.Key+"|player")
				}
				svSave()
				svNote(msg)
				svMu.Unlock()
				return msg
			}},
		{Name: "BorrowFromPlayer", Params: `{"amount": "dollars"}`, Category: "Debts",
			Description: "Take money the player just sent you as a loan you'll pay back (not a gift).",
			Effect:      "you owe the player", When: "the player has sent you money on BuckMe",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() && n.Bucked > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				amt := svAmount(prm["amount"])
				if amt <= 0 {
					return ""
				}
				svMu.Lock()
				svLoad()
				d := svAdd(n, "npc", amt, "a loan")
				svNote(fmt.Sprintf("%s owes you $%d", n.Name, d.Amount))
				svMu.Unlock()
				return ""
			}},
		{Name: "RepayPlayer", Params: `{"amount": "dollars"}`, Category: "Debts",
			Description: "Pay back (some of) what you owe the player.",
			Effect:      "sends it on BuckMe and takes it off your debt", When: "you owe the player",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return debts() && owedBy(n, "npc") > 0 },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				amt := svAmount(prm["amount"])
				svMu.Lock()
				svLoad()
				d := svDebtOf(n.Key, "npc")
				if d == nil || amt <= 0 {
					svMu.Unlock()
					return ""
				}
				if amt > d.Amount {
					amt = d.Amount
				}
				d.Amount -= amt
				if d.Amount <= 0 {
					delete(svDebts, n.Key+"|npc")
				}
				svSave()
				svMu.Unlock()
				npcBucksPlayer(n.ID, amt)
				return ""
			}},
		{Name: "StartBrawl", Params: `{"target": "who to fight; empty = the player"}`, Category: "Fists",
			Description: "Start a fist fight (no weapons). Only when it's that kind of moment: an insult, a bet, a grudge.",
			Effect:      "both put their weapons away and fight bare-handed; the other side fights back", When: "fists on, on foot",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return p.on("fists") && !pd.Veh && !pd.Combat },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				target := ""
				if w := strings.TrimSpace(strings.ToLower(prm["target"])); w != "" && w != "player" && w != strings.ToLower(playerName()) {
					t, ok := findPedByDescription(s, n.ID, w)
					if !ok {
						return ""
					}
					target = t.ID
				}
				act("brawl", n, target, "")
				if target == "" {
					return n.Name + " squares up to you"
				}
				return n.Name + " starts a fist fight with " + npcName(target)
			}},
		{Name: "SetCombatStyle", Params: `{"style": "aggressive | cautious | normal"}`, Category: "Fists",
			Description: "Change how you fight from now on: aggressive (never back down), cautious (get out when it goes bad) or normal.",
			Effect:      "the game's combat attributes (always fight / no flee / always flee)", When: "fists on",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool { return p.on("fists") },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				st := strings.ToLower(strings.TrimSpace(prm["style"]))
				if st != "aggressive" && st != "cautious" {
					st = "normal"
				}
				act("combat_style", n, "", st)
				return ""
			}},
		{Name: "Rest", Category: "Rapport", Description: "Take a breather: sit down somewhere nearby when you're worn out.",
			Effect: "sits on the nearest seat; fatigue drops", When: "fatigue on, on foot, tired",
			eligible: func(pd Ped, n NPC, s *Snapshot) bool {
				if !p.on("fatigue") || pd.Veh || pd.Combat || pd.Scen {
					return false
				}
				svMu.Lock()
				defer svMu.Unlock()
				b := svBonds[n.Key]
				return b != nil && b.Fatigue > 50
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				act("sit", n, "", "")
				svMu.Lock()
				if b := svBonds[n.Key]; b != nil {
					b.Fatigue = 10
				}
				svMu.Unlock()
				return ""
			}},
	}
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func svBondOf(key string) *svBond {
	b := svBonds[key]
	if b == nil {
		b = &svBond{Rapport: 10, Trust: 0, Loyalty: 20}
		svBonds[key] = b
	}
	return b
}

// svTick: BuckMe payments against debts, deadlines, follower rapport and fatigue.
func svTick(p *Plugin) {
	s := currentWorld()
	if s == nil {
		return
	}
	svMu.Lock()
	defer svMu.Unlock()
	svLoad()
	dirty := false
	for _, n := range allNPCs() {
		last, seen := svBucked[n.Key]
		svBucked[n.Key] = n.Bucked
		if !seen || n.Bucked <= last {
			continue
		}
		paid := n.Bucked - last
		if d := svDebtOf(n.Key, "player"); d != nil && p.on("debts") {
			take := paid
			if take > d.Amount {
				take = d.Amount
			}
			d.Amount -= take
			if d.Amount <= 0 {
				delete(svDebts, n.Key+"|player")
				svNote(fmt.Sprintf("You paid %s off", n.Name))
				addMemory(n.ID, playerName()+" paid off what they owed you.")
			} else {
				svNote(fmt.Sprintf("You paid %s $%d ($%d left)", n.Name, take, d.Amount))
			}
			dirty = true
		}
		if p.on("rapport") && (n.Following || n.Guard) {
			b := svBondOf(n.Key)
			b.Rapport = clampF(b.Rapport+float64(paid)/200, -100, 100)
			b.Loyalty = clampF(b.Loyalty+float64(paid)/400, -100, 100)
			dirty = true
		}
	}
	if p.on("rapport") || p.on("fatigue") {
		for _, pd := range s.Peds {
			if !pd.Follower && !pd.Guard {
				continue
			}
			n := npcSnapshot(pd.ID)
			if n.Key == "" {
				continue
			}
			b := svBondOf(n.Key)
			if p.on("rapport") {
				// danger they're dragged into without it being their fight costs trust slowly; fighting side by side builds loyalty
				if pd.Combat && s.Player.Combat {
					b.Loyalty = clampF(b.Loyalty+0.05, -100, 100)
					b.Trust = clampF(b.Trust+0.03, -100, 100)
				}
				if s.Player.Wanted >= 3 {
					b.Trust = clampF(b.Trust-0.02, -100, 100)
				}
				if pd.Dmg {
					b.Rapport = clampF(b.Rapport-0.2, -100, 100)
				}
				if time.Since(n.LastTalk) > 20*time.Minute {
					b.Rapport = clampF(b.Rapport-0.005, -100, 100) // ignored
				}
			}
			if p.on("fatigue") && !pd.Scen {
				b.Fatigue = clampF(b.Fatigue+100/(p.num("fatigue_h")*3600), 0, 100)
			} else if pd.Scen {
				b.Fatigue = clampF(b.Fatigue-0.5, 0, 100)
			}
			b.LastSeen = time.Now()
		}
		if time.Since(svLastSav) > time.Minute {
			dirty = true
		}
	}
	if dirty {
		svSave()
	}
}

func svContext(p *Plugin, id string) []string {
	n := npcSnapshot(id)
	if n.Key == "" {
		return nil
	}
	svMu.Lock()
	defer svMu.Unlock()
	svLoad()
	var out []string
	if p.on("debts") {
		if d := svDebtOf(n.Key, "player"); d != nil && d.Amount > 0 {
			l := fmt.Sprintf("%s owes you $%s", playerName(), commas(d.Amount))
			if d.Why != "" {
				l += " (" + d.Why + ")"
			}
			if !d.Due.IsZero() {
				if time.Now().After(d.Due) {
					l += ". You asked for it and the deadline has passed. They're stalling."
					if p.on("collectors") {
						l += " You can make them regret it."
					}
				} else {
					l += fmt.Sprintf(". You told them to pay up; they've got %s.", time.Until(d.Due).Round(time.Minute))
				}
			}
			out = append(out, l+". They pay by sending BuckMe.")
		}
		if d := svDebtOf(n.Key, "npc"); d != nil && d.Amount > 0 {
			out = append(out, fmt.Sprintf("You owe %s $%s (%s).", playerName(), commas(d.Amount), d.Why))
		}
	}
	if b := svBonds[n.Key]; b != nil && (n.Following || n.Guard) {
		if p.on("rapport") {
			out = append(out, fmt.Sprintf("How you feel about %s right now: %s, %s, %s.", playerName(), bondWord(b.Rapport, "you like them", "they're fine", "they're getting on your nerves"),
				bondWord(b.Trust, "you trust them", "you're not sure you trust them", "you don't trust them"), bondWord(b.Loyalty, "you'd go to the wall for them", "you're sticking around for now", "you're thinking about walking")))
			if b.Loyalty < p.num("leave_below") {
				out = append(out, "You've had enough. If nothing changes, you'll stop following them (StopFollowing).")
			}
		}
		if p.on("fatigue") && b.Fatigue > 60 {
			out = append(out, "You're worn out and want to sit down for a bit.")
		}
	}
	return out
}

func bondWord(v float64, hi, mid, lo string) string {
	switch {
	case v > 30:
		return hi
	case v < -20:
		return lo
	}
	return mid
}

func svStatus(p *Plugin) map[string]any {
	svMu.Lock()
	defer svMu.Unlock()
	svLoad()
	var debts []map[string]any
	for id, d := range svDebts {
		who := "you owe " + d.Name
		if d.Owes == "npc" {
			who = d.Name + " owes you"
		}
		row := map[string]any{"id": id, "who": who, "amount": d.Amount, "why": d.Why, "since": ago(d.Since)}
		if !d.Due.IsZero() {
			if time.Now().After(d.Due) {
				row["due"] = "overdue"
			} else {
				row["due"] = time.Until(d.Due).Round(time.Minute).String()
			}
		}
		debts = append(debts, row)
	}
	sort.Slice(debts, func(i, j int) bool { return debts[i]["amount"].(int) > debts[j]["amount"].(int) })
	var bonds []map[string]any
	for k, b := range svBonds {
		name := k
		for _, n := range allNPCs() {
			if n.Key == k {
				name = n.Name
				break
			}
		}
		bonds = append(bonds, map[string]any{"name": name, "rapport": int(b.Rapport), "trust": int(b.Trust), "loyalty": int(b.Loyalty), "fatigue": int(b.Fatigue)})
	}
	return map[string]any{"debts": debts, "followers": bonds, "log": append([]string(nil), svLog...)}
}
