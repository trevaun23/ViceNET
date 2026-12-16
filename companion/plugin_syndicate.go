package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Crime Syndicate support (2.0.21), for the VIper mod "Crime Syndicate" (github.com/viper-mods/mod-crime-syndicate).
//
// Works only while that mod runs in the game (its slot on the VIper bus). What ViceNet gets from it:
//   - the mod's saved state, <game>\mods\viper-crime-syndicate\store.txt (re-read when it changes): Rep, criminal
//     alignment, the Syndicate Safe, the soldier roster (codenames, stats, who's in jail or away on a job), the
//     managers, running jobs and the Ops Log (the crew's group chat). New recruits, losses, finished jobs and new
//     Ops Log lines become events; the numbers go into the context of crew members and of the player's people;
//   - in the world: a soldier with you is a ped in the player's relationship group (the mod puts its crew there)
//     whose model matches a roster entry: ViceNet names them by their codename and they know who they are.
//   - actions, by pressing the mod's own hotkeys for the player (the mod reads the keyboard): a crew member can call
//     for backup (I) and send the backup home (U); anyone can be recruited (the scan key twice: O O).
// Honest limit: the mod's recruit key takes the best prospect it scans within 12 m (it ranks them itself), not a
// person ViceNet picks; ViceNet checks afterwards who actually joined and says so.

const syndicatePkg = "viper-crime-syndicate"
const playerGroupHash = 0x6F0783F5 // joaat("PLAYER"): the mod's crew is put in the player's relationship group

type synSoldier struct {
	ID                     int
	Codename               string
	Elite                  bool
	Combat, Stealth, Drive int
	Cut                    int
	Model                  uint64
	Missions               int
	Status                 int // 0 available, 1 jail, 2 on a job
}

type synState struct {
	mu        sync.Mutex
	path      string
	mod       time.Time
	loaded    bool
	rep       int
	alignment int
	safe      int64
	earned    int64
	ops       int
	soldiers  []synSoldier
	managers  []string
	active    []string
	log       []string
	crewPeds  map[string]int // ped id -> soldier id
	lastRecr  time.Time
}

var syn = synState{crewPeds: map[string]int{}}

func init() {
	registerPlugin(&Plugin{
		ID: "syndicate", Name: "Crime Syndicate (VIper mod)", Inspired: "Crime Syndicate by viper-mods",
		Description: "Support for the Crime Syndicate mod: works only when that mod is installed and running. Your soldiers are known by their codenames and know the crew's Rep, money and jobs; the crew's news (recruits, losses, finished jobs, the Ops Log) becomes events; ask a crew member to call for backup or send the backup home, or recruit people, by talking to them.",
		Settings: []PluginSetting{
			{Key: "key_scan", Label: "The mod's Scan / Recruit key", Help: "Same as in the mod's key bindings (default O; pressed twice recruits).", Type: "text", Default: "O"},
			{Key: "key_backup", Label: "The mod's Call Backup key", Type: "text", Default: "I"},
			{Key: "key_dismiss", Label: "The mod's Send Backup Home key", Type: "text", Default: "U"},
			{Key: "store_path", Label: "The mod's store.txt (only if ViceNet can't find it)", Help: "Normally <game folder>\\mods\\viper-crime-syndicate\\store.txt, found on its own.", Type: "text", Default: ""},
			{Key: "events", Label: "Crew news as events (recruits, losses, jobs, Ops Log)", Type: "bool", Default: true},
		},
		Actions: syndicateActions, Tick: syndicateTick, Context: syndicateContext, Status: syndicateStatus,
	})
}

func syndicateOn() bool { return pluginEnabled("syndicate") && viperModInstalled(syndicatePkg) }

func synUnescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func synSplit(raw string) []string {
	var out []string
	for _, x := range strings.Split(raw, ";") {
		if strings.TrimSpace(x) != "" {
			out = append(out, x)
		}
	}
	return out
}

// syndicateRead: re-reads store.txt when it changed; returns what changed, as event lines.
func syndicateRead(p *Plugin) []string {
	path := viperModFile(p.str("store_path"), syndicatePkg, "store.txt")
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	syn.mu.Lock()
	same := syn.path == path && st.ModTime().Equal(syn.mod)
	syn.mu.Unlock()
	if same {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	kv := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "\t"); ok {
			kv[synUnescape(k)] = synUnescape(v)
		}
	}
	num := func(k string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(kv[k]), 10, 64); return n }
	var sold []synSoldier
	for _, e := range synSplit(kv["syndicate.soldiers"]) {
		f := strings.Split(e, "|")
		if len(f) < 11 {
			continue
		}
		at := func(i int) int { n, _ := strconv.Atoi(f[i]); return n }
		m, _ := strconv.ParseUint(f[7], 16, 64)
		sold = append(sold, synSoldier{ID: at(0), Codename: f[1], Elite: f[2] == "1", Combat: at(3), Stealth: at(4), Drive: at(5), Cut: at(6), Model: m, Missions: at(8), Status: at(9)})
	}
	var mgr []string
	for _, e := range synSplit(kv["syndicate.managers"]) {
		if f := strings.Split(e, "|"); len(f) >= 2 {
			mgr = append(mgr, f[1])
		}
	}
	var act []string
	for _, e := range synSplit(kv["syndicate.active_ops"]) {
		if f := strings.Split(e, "|"); len(f) >= 3 {
			act = append(act, fmt.Sprintf("a job at %s (%d soldier(s))", strings.TrimSpace(f[1]), len(strings.Split(f[2], ","))))
		}
	}
	logl := synSplit(kv["syndicate.ops_log"])

	syn.mu.Lock()
	defer syn.mu.Unlock()
	var news []string
	if syn.loaded {
		old := map[int]synSoldier{}
		for _, s := range syn.soldiers {
			old[s.ID] = s
		}
		now := map[int]bool{}
		for _, s := range sold {
			now[s.ID] = true
			o, had := old[s.ID]
			switch {
			case !had:
				news = append(news, fmt.Sprintf("%s joined the crew as a soldier.", s.Codename))
			case o.Status != 1 && s.Status == 1:
				news = append(news, fmt.Sprintf("%s got locked up: in jail, bail to be paid.", s.Codename))
			case o.Status == 1 && s.Status != 1:
				news = append(news, fmt.Sprintf("%s is out of jail.", s.Codename))
			case o.Status == 2 && s.Status == 0:
				news = append(news, fmt.Sprintf("%s is back from a job.", s.Codename))
			}
		}
		for id, s := range old {
			if !now[id] {
				news = append(news, fmt.Sprintf("%s is no longer in the crew (killed, or gone).", s.Codename))
			}
		}
		seen := map[string]bool{}
		for _, l := range syn.log {
			seen[l] = true
		}
		for _, l := range logl {
			if !seen[l] {
				news = append(news, "Ops Log: "+l)
			}
		}
		if r := int(num("syndicate.rep")); r != syn.rep && r-syn.rep >= 10 {
			news = append(news, fmt.Sprintf("The crew's Rep went up to %d.", r))
		}
	}
	syn.path, syn.mod, syn.loaded = path, st.ModTime(), true
	syn.rep, syn.alignment, syn.safe, syn.earned, syn.ops = int(num("syndicate.rep")), int(num("syndicate.alignment")), num("syndicate.safe"), num("syndicate.total_earned"), int(num("syndicate.total_ops"))
	syn.soldiers, syn.managers, syn.active, syn.log = sold, mgr, act, logl
	if len(news) > 8 {
		news = news[:8]
	}
	return news
}

func synAlignmentWord(a int) string {
	switch {
	case a <= -60:
		return "ruthless"
	case a <= -20:
		return "leaning ruthless"
	case a >= 60:
		return "professional"
	case a >= 20:
		return "leaning professional"
	}
	return "somewhere between ruthless and professional"
}

func syndicateTick(p *Plugin) {
	refreshModKeys()
	if !viperModInstalled(syndicatePkg) {
		return
	}
	if news := syndicateRead(p); len(news) > 0 && p.on("events") {
		for _, n := range news {
			emitEvent("syndicate", map[string]any{"news": n}, "player", "", EmitOpts{Text: "Crime syndicate: " + n, Importance: 3, ShortLived: true, TTL: 30 * time.Minute, Source: "plugin:syndicate"})
			docWrite("syndicate", n)
		}
	}
	// soldiers around the player: the mod's crew is in the player's relationship group; the model says who
	s := currentWorld()
	if s == nil {
		return
	}
	syn.mu.Lock()
	used := map[int]bool{}
	for pid, sid := range syn.crewPeds {
		if _, ok := s.ped(pid); ok {
			used[sid] = true
		} else {
			delete(syn.crewPeds, pid)
		}
	}
	var named []struct {
		id string
		s  synSoldier
	}
	for _, q := range s.Peds {
		if !q.Human || q.Dead || q.Follower || uint32(q.Grp) != playerGroupHash || q.ID == s.Player.ID {
			continue
		}
		if _, ok := syn.crewPeds[q.ID]; ok {
			continue
		}
		mk, _ := strconv.ParseUint(q.MK, 16, 64)
		for _, so := range syn.soldiers {
			if so.Model == mk && !used[so.ID] && so.Status == 0 {
				syn.crewPeds[q.ID] = so.ID
				used[so.ID] = true
				named = append(named, struct {
					id string
					s  synSoldier
				}{q.ID, so})
				break
			}
		}
	}
	syn.mu.Unlock()
	for _, x := range named {
		so := x.s
		withNPC(x.id, func(n *NPC) {
			if n.Name != so.Codename {
				n.Name, n.First = so.Codename, so.Codename
			}
			rank := "soldier"
			if so.Elite {
				rank = "elite soldier"
			}
			n.Occupation = rank + " in " + playerName() + "'s crime syndicate (goes by " + so.Codename + ")"
		})
		docWrite("syndicate", fmt.Sprintf("crew member with you: %s (%s)", so.Codename, x.id))
	}
}

func synSoldierOf(id string) (synSoldier, bool) {
	syn.mu.Lock()
	defer syn.mu.Unlock()
	sid, ok := syn.crewPeds[id]
	if !ok {
		return synSoldier{}, false
	}
	for _, s := range syn.soldiers {
		if s.ID == sid {
			return s, true
		}
	}
	return synSoldier{}, false
}

func syndicateContext(p *Plugin, id string) []string {
	if !viperModInstalled(syndicatePkg) {
		return nil
	}
	so, crew := synSoldierOf(id)
	if !crew {
		return nil
	}
	syn.mu.Lock()
	defer syn.mu.Unlock()
	me := playerName()
	out := []string{fmt.Sprintf("[CREW] You're %s, a soldier in %s's crime syndicate (combat %d/10, stealth %d/10, driving %d/10, %d job(s) done, your cut %d%%). %s is your boss: you're loyal, you follow and you fight for them.",
		so.Codename, me, so.Combat, so.Stealth, so.Drive, so.Missions, so.Cut, me)}
	line := fmt.Sprintf("The crew: %d soldier(s)", len(syn.soldiers))
	if len(syn.managers) > 0 {
		line += ", managers " + strings.Join(syn.managers, ", ")
	}
	line += fmt.Sprintf("; Rep %d; the boss's style is %s; $%d in the Syndicate Safe, $%d earned over %d job(s).", syn.rep, synAlignmentWord(syn.alignment), syn.safe, syn.earned, syn.ops)
	out = append(out, line)
	if len(syn.active) > 0 {
		out = append(out, "Running right now: "+strings.Join(syn.active, "; ")+".")
	}
	if len(syn.log) > 0 {
		n := min(3, len(syn.log))
		out = append(out, "Latest in the crew chat (Ops Log): "+strings.Join(syn.log[:n], " / "))
	}
	return out
}

func syndicateStatus(p *Plugin) map[string]any {
	syn.mu.Lock()
	defer syn.mu.Unlock()
	return map[string]any{"mod_installed": viperModInstalled(syndicatePkg), "mod_running": viperModRunning(syndicatePkg), "store": syn.path,
		"soldiers": len(syn.soldiers), "rep": syn.rep, "safe": syn.safe, "crew_with_you": len(syn.crewPeds)}
}

func syndicateActions() []*ActionDef {
	key := func(k string) string {
		if p := pluginByID("syndicate"); p != nil {
			return p.str(k)
		}
		return ""
	}
	crewHere := func(n NPC) bool { _, ok := synSoldierOf(n.ID); return ok }
	return []*ActionDef{
		{Name: "SyndicateCallBackup", Category: "Crime syndicate", DefaultOn: true,
			Description: "As one of the boss's crew: call in backup from the syndicate (up to 3 armed soldiers come and follow the boss). Use when the boss asks for backup or trouble's coming.",
			Effect:      "the Crime Syndicate mod sends armed soldiers to the player", When: "you're in the player's crime syndicate",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return syndicateOn() && viperModRunning(syndicatePkg) && crewHere(n)
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				if !pressModKey(key("key_backup"), 300) {
					return "no backup key set"
				}
				return n.Name + " called the crew for backup"
			}},
		{Name: "SyndicateSendBackupHome", Category: "Crime syndicate", DefaultOn: true,
			Description: "As one of the boss's crew: send the backup soldiers home (all of them, yourself included). Use when the boss says to go home, stand down or that they're done.",
			Effect:      "the Crime Syndicate mod sends the backup home", When: "you're in the player's crime syndicate",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return syndicateOn() && viperModRunning(syndicatePkg) && crewHere(n)
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				if !pressModKey(key("key_dismiss"), 300) {
					return "no send-home key set"
				}
				return n.Name + " and the backup head home"
			}},
		{Name: "JoinSyndicate", Category: "Crime syndicate", DefaultOn: true,
			Description: "Join the player's crime syndicate as a soldier: only when they ask you to join their crew (or you ask them) and you say yes.",
			Effect:      "the Crime Syndicate mod recruits (its own pick among the people within 12 m; ViceNet checks it was you)", When: "the player runs a crime syndicate, you're close and not a cop",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return syndicateOn() && viperModRunning(syndicatePkg) && !crewHere(n) && !n.Police && p.Human && !p.Dead && s.distToPlayer(p) < 8
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				k := key("key_scan")
				if !pressModKey(k, 200) || !pressModKey(k, 900) {
					return "no recruit key set"
				}
				id, name := n.ID, n.Name
				go func() {
					time.Sleep(3 * time.Second)
					w := currentWorld()
					if w == nil {
						return
					}
					q, ok := w.ped(id)
					var text string
					if ok && uint32(q.Grp) == playerGroupHash {
						text = name + " is in the crew now."
					} else {
						text = name + " agreed, but the syndicate's recruiter took someone else nearby (or nobody): " + name + " isn't in the crew yet."
					}
					emitEvent("syndicate", map[string]any{"news": text}, "player", id, EmitOpts{Text: "Crime syndicate: " + text, Importance: 3, ShortLived: true, Source: "plugin:syndicate"})
					docWrite("syndicate", text)
				}()
				return name + " joins the crew"
			}},
	}
}
