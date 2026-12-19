package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// (2.1.60) Employees. You hire people (HireNPC, anyone you're talking to, plus others nearby), with a role, a
// description, a daily wage, hours (or all day), a gun held or not, an outfit and a workplace, through a form in the
// text box's look (form.go). Then:
//   - payroll: when the game's day changes, the day's wages come out of your money (BuckMe) and go onto each
//     employee's balance in ViceNet; a notice says how much. The dead come off the payroll.
//   - on your side, like companions (ViceNet.asi's STAFF): your shots don't hurt them, theirs don't hurt you, they
//     join a fight you're in near them, and at work they keep to their workplace (the game's wander-in-area).
//   - in the world: during their hours, when you're near their workplace and they aren't around, they're brought
//     there; after hours they head home. Made a companion, the companion code runs them; let go, they go back to
//     work or home by their hours.
//   - FireNPC, UpdateNPCRole, GiveRaise: each with its own form. SetRoleOutfit / FixRoleOutfit: the role's outfit.
//   - their contact is shared with you (and they become persistent) when they're hired.
//   - they know their job; your companions know your staff; the SeverActions plugin page lists everyone.
// Outfits: GTA VI dresses a person from an outfit key that belongs to their body model; nothing known swaps clothes
// between different models. So a role outfit (or "like that person") goes on employees of the SAME model as the one
// wearing it (the person is swapped for a copy of themselves in it, as ChangeOutfit does); others keep their own.

type Employee struct {
	Key       string    `json:"key"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Desc      string    `json:"desc"`
	Pay       int       `json:"pay"`
	Start     float64   `json:"start"`
	End       float64   `json:"end"`
	AllDay    bool      `json:"all_day"`
	Armed     bool      `json:"armed"`
	Outfit    string    `json:"outfit"` // none | role | like:<npc key>
	WorkName  string    `json:"work_name"`
	WorkX     float64   `json:"work_x"`
	WorkY     float64   `json:"work_y"`
	WorkZ     float64   `json:"work_z"`
	HiredAt   time.Time `json:"hired_at"`
	Status    string    `json:"status"` // active | fired | dead
	PaidTotal int       `json:"paid_total"`
	LastPaid  string    `json:"last_paid,omitempty"`
	// (2.1.60) terms: employed (the daily pay; they make money), partner (a cut of what they make, no daily pay),
	// sworn (the daily pay; they make nothing: butlers, maids, janitors)
	Terms   string `json:"terms"`
	Cut     int    `json:"cut,omitempty"`    // partner: their % of what they make
	Output  int    `json:"output,omitempty"` // what they make a day at level 1 (0: worked out from the pay)
	Level   int    `json:"level,omitempty"`  // training: 1..5
	Manager bool   `json:"manager,omitempty"`
	// what they were before (put back when they're let go)
	PrevJob      string `json:"prev_job,omitempty"`
	PrevOutfit   string `json:"prev_outfit,omitempty"`
	PrevOutfitMK string `json:"prev_outfit_mk,omitempty"`
	HomeByJob    bool   `json:"home_by_job,omitempty"`
	EndedAt      string `json:"ended_at,omitempty"`
}

type StaffRole struct {
	Name       string `json:"name"`
	Desc       string `json:"desc"`
	OutfitKey  string `json:"outfit_key,omitempty"`
	OutfitMK   string `json:"outfit_mk,omitempty"`
	OutfitFrom string `json:"outfit_from,omitempty"`
}

type staffStore struct {
	Employees  map[string]*Employee  `json:"employees"`
	Roles      map[string]*StaffRole `json:"roles"`
	BizDay     string                `json:"biz_day,omitempty"` // (2.1.64) the game day the daily business visit was rolled for (kept across restarts)
	LastPayDay string                `json:"last_pay_day"`
	Ledgers    map[string]*Ledger    `json:"ledgers"`  // (2.1.60) place (lower case) -> what its manager keeps
	WorkLog    []WorkEntry           `json:"work_log"` // (2.1.60) what happened at work (the bad days)
}

var (
	staffMu sync.Mutex
	staff   = staffStore{Employees: map[string]*Employee{}, Roles: map[string]*StaffRole{}, Ledgers: map[string]*Ledger{}}
	staffOK bool
)

func staffPath() string { return filepath.Join(chainDir(), "employees.json") }

func loadStaff() {
	staffMu.Lock()
	defer staffMu.Unlock()
	if staffOK {
		return
	}
	staffOK = true
	if b, err := os.ReadFile(staffPath()); err == nil {
		var st staffStore
		if json.Unmarshal(b, &st) == nil {
			if st.Employees == nil {
				st.Employees = map[string]*Employee{}
			}
			if st.Roles == nil {
				st.Roles = map[string]*StaffRole{}
			}
			if st.Ledgers == nil {
				st.Ledgers = map[string]*Ledger{}
			}
			staff = st
		}
	}
	// (2.1.64) preset roles, there from the start (Left/Right on the Role field): never overwrites one you edited
	for _, r := range presetRoles {
		if _, ok := staff.Roles[strings.ToLower(r.Name)]; !ok {
			c := r
			staff.Roles[strings.ToLower(r.Name)] = &c
		}
	}
}

// presetRoles (2.1.64). A Guard gets a pistol when hired if they have no gun of their own.
var presetRoles = []StaffRole{
	{Name: "Guard", Desc: "Keeps the place safe: watches the door, checks who comes and goes, steps in when there's trouble and protects the staff, the takings and the boss"},
}

func saveStaffLocked() {
	b, err := json.MarshalIndent(staff, "", " ")
	if err != nil {
		return
	}
	tmp := staffPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, staffPath())
	}
}

func saveStaff() {
	staffMu.Lock()
	saveStaffLocked()
	staffMu.Unlock()
}

// employeeOf: the active employee record for an NPC (id or key).
func employeeOf(id string) (Employee, bool) {
	loadStaff()
	k := npcKeyFor(id)
	if k == "" {
		k = id
	}
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[k]
	if !ok || e.Status != "active" {
		return Employee{}, false
	}
	return *e, true
}

func isEmployee(id string) bool { _, ok := employeeOf(id); return ok }

func activeEmployees() []Employee {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	var out []Employee
	for _, e := range staff.Employees {
		if e.Status == "active" {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func roleNames() []string {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	var out []string
	for _, r := range staff.Roles {
		out = append(out, r.Name)
	}
	sort.Strings(out)
	return out
}

func staffRoleOf(name string) (StaffRole, bool) {
	staffMu.Lock()
	defer staffMu.Unlock()
	r, ok := staff.Roles[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return StaffRole{}, false
	}
	return *r, true
}

// ---------------------------------------------------------------- times

// parseClock: "9", "9:30", "21:00", "9am", "9:30 pm" -> hours (9.5); ok false when it isn't a time.
func parseClock(s string) (float64, bool) {
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	if s == "" {
		return 0, false
	}
	pm, am := strings.HasSuffix(s, "pm"), strings.HasSuffix(s, "am")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "pm"), "am")
	h, m := 0, 0
	parts := strings.SplitN(s, ":", 2)
	var err error
	if h, err = strconv.Atoi(parts[0]); err != nil {
		return 0, false
	}
	if len(parts) == 2 {
		if m, err = strconv.Atoi(parts[1]); err != nil || m < 0 || m > 59 {
			return 0, false
		}
	}
	if pm && h < 12 {
		h += 12
	}
	if am && h == 12 {
		h = 0
	}
	if h < 0 || h > 24 {
		return 0, false
	}
	return float64(h) + float64(m)/60, true
}

func staffClock(h float64) string {
	hh := int(h) % 24
	mm := int(math.Round((h - math.Floor(h)) * 60))
	if mm == 60 {
		hh, mm = (hh+1)%24, 0
	}
	return fmt.Sprintf("%d:%02d", hh, mm)
}

func (e Employee) hours() string {
	if e.AllDay {
		return "all day, every day"
	}
	return staffClock(e.Start) + " to " + staffClock(e.End)
}

// onDuty: their hours include the game's time now.
func (e Employee) onDuty(s *Snapshot) bool {
	if e.AllDay {
		return true
	}
	if s == nil {
		return false
	}
	t := float64(s.Clock.H) + float64(s.Clock.M)/60
	if e.Start <= e.End {
		return t >= e.Start && t < e.End
	}
	return t >= e.Start || t < e.End // overnight
}

// ---------------------------------------------------------------- places

// workplaces: where employees are already stationed, with how many are there.
func workplaces() []struct {
	Name    string
	X, Y, Z float64
	N       int
} {
	m := map[string]*struct {
		Name    string
		X, Y, Z float64
		N       int
	}{}
	for _, e := range activeEmployees() {
		k := strings.ToLower(e.WorkName)
		if m[k] == nil {
			m[k] = &struct {
				Name    string
				X, Y, Z float64
				N       int
			}{e.WorkName, e.WorkX, e.WorkY, e.WorkZ, 0}
		}
		m[k].N++
	}
	var out []struct {
		Name    string
		X, Y, Z float64
		N       int
	}
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N > out[j].N })
	return out
}

const placeHere = "Here (where you are)"

// placeOptions: Here, the workplaces in use (with how many are stationed), then places matching the search.
func placeOptions(q string) []string {
	out := []string{placeHere}
	for _, w := range workplaces() {
		out = append(out, fmt.Sprintf("%s (%d stationed)", w.Name, w.N))
	}
	q = strings.ToLower(strings.TrimSpace(q))
	if q != "" {
		n := 0
		for _, p := range places {
			if strings.Contains(strings.ToLower(p.Name), q) || strings.Contains(strings.ToLower(p.District), q) {
				lbl := p.Name
				if p.District != "" {
					lbl += ", " + p.District
				}
				out = append(out, lbl)
				if n++; n >= 12 {
					break
				}
			}
		}
		// the search's matches first
		if len(out) > 1 {
			var match, rest []string
			for _, o := range out {
				if strings.Contains(strings.ToLower(o), q) {
					match = append(match, o)
				} else {
					rest = append(rest, o)
				}
			}
			out = append(match, rest...)
		}
	}
	return out
}

// resolveWork: a place option back to a name and coordinates.
func resolveWork(opt string) (string, float64, float64, float64, bool) {
	if opt == "" || opt == placeHere {
		x, y, z, label, ok := hereSpot()
		return label, x, y, z, ok
	}
	for _, w := range workplaces() {
		if strings.HasPrefix(opt, w.Name+" (") {
			return w.Name, w.X, w.Y, w.Z, true
		}
	}
	name := opt
	if i := strings.Index(opt, ", "); i >= 0 {
		name = opt[:i]
	}
	for _, p := range places {
		if strings.EqualFold(p.Name, name) {
			return opt, p.X, p.Y, p.Z, true
		}
	}
	if pl, ok := resolvePlace(opt, ""); ok {
		return pl.Name, pl.X, pl.Y, pl.Z, true
	}
	return "", 0, 0, 0, false
}

// nearbyPeopleOpts: the people within 15 m who could be hired: "id|Name".
func nearbyPeopleOpts() []string {
	s := currentWorld()
	if s == nil {
		return nil
	}
	type pd struct {
		e string
		d float64
	}
	var l []pd
	for _, p := range s.Peds {
		if !p.Human || p.Dead || p.Grp == 0xA49E591C || pedProtected(p.ID) {
			continue
		}
		d := s.distToPlayer(p)
		if d > 15 {
			continue
		}
		name := npcName(p.ID)
		if name == "someone" || name == "" {
			name = pedLabel(p)
		}
		l = append(l, pd{p.ID + "|" + name, d})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].d < l[j].d })
	var out []string
	for _, x := range l {
		out = append(out, x.e)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

// ---------------------------------------------------------------- the forms

func hireForm(subject NPC, role, desc string, pay int) {
	loadStaff()
	who := ""
	if subject.ID != "" {
		who = subject.ID + "|" + subject.Name
	}
	payTxt := ""
	if pay > 0 {
		payTxt = strconv.Itoa(pay)
	}
	outfits := []string{"None", "Role outfit"}
	for _, p := range nearbyPeopleOpts() {
		outfits = append(outfits, "Like "+personName(p))
	}
	f := &formDef{
		Title: "Hire",
		Fields: []formField{
			{Key: "who", Label: "Who", Kind: "people", Value: who},
			{Key: "role", Label: "Role", Kind: "text", Value: role, Options: roleNames()},
			{Key: "desc", Label: "Description", Kind: "text", Value: desc},
			{Key: "terms", Label: "Terms", Kind: "choice", Value: "Employed", Options: []string{"Employed", "Partnership", "Sworn"}},
			{Key: "pay", Label: "Pay ($ a day)", Kind: "number", Value: payTxt, When: notPartner},
			{Key: "cut", Label: "Worker's cut (%)", Kind: "number", Max: 100, Help: "of what they make, theirs to keep (up to 100)", When: isPartnerForm},
			{Key: "manager", Label: "Manager of the place?", Kind: "toggle", Value: "no"},
			{Key: "start", Label: "Start time", Kind: "text", Value: "9:00"},
			{Key: "end", Label: "End time", Kind: "text", Value: "17:00"},
			{Key: "allday", Label: "24 hours?", Kind: "toggle", Value: "no"},
			{Key: "armed", Label: "Hold weapon", Kind: "toggle", Value: "no"},
			{Key: "outfit", Label: "Outfit", Kind: "choice", Value: "None", Options: outfits},
			{Key: "work", Label: "Work location", Kind: "place", Value: placeHere},
		},
		People: nearbyPeopleOpts,
		Places: placeOptions,
	}
	f.OnPick = func(ff *formDef, i int) { // a past role: its description too
		if ff.Fields[i].Key == "role" {
			if r, ok := staffRoleOf(ff.Fields[i].Value); ok && r.Desc != "" {
				ff.set("desc", r.Desc)
			}
		}
	}
	f.OnDone = func(btn int, ff *formDef) { hireDone(btn, ff) }
	if !openForm(f) {
		noticeInfo("", "ViceNet", "Another form is open: answer it first.")
	}
}

func hireDone(btn int, f *formDef) {
	people := peopleIn(f.val("who"))
	if btn == 2 || len(people) == 0 {
		return
	}
	if btn == 1 {
		for _, p := range people {
			id := strings.SplitN(p, "|", 2)[0]
			addMemory(id, playerName()+" thought about hiring you, then decided not to after all.")
		}
		return
	}
	role := strings.TrimSpace(f.val("role"))
	if role == "" {
		role = "employee"
	}
	desc := f.val("desc")
	pay, _ := strconv.Atoi(strings.TrimPrefix(f.val("pay"), "$"))
	terms := termsKey(f.val("terms"))
	cut, _ := strconv.Atoi(strings.TrimSuffix(f.val("cut"), "%"))
	if cut < 0 {
		cut = 0
	}
	if cut > 100 {
		cut = 100
	}
	if terms == "partner" {
		pay = 0
	}
	manager := f.val("manager") == "yes"
	start, ok1 := parseClock(f.val("start"))
	end, ok2 := parseClock(f.val("end"))
	if !ok1 {
		start = 9
	}
	if !ok2 {
		end = 17
	}
	allDay := f.val("allday") == "yes"
	armed := f.val("armed") == "yes"
	wn, wx, wy, wz, ok := resolveWork(f.val("work"))
	if !ok {
		noticeInfo("", "Hire", "That work location couldn't be found: nobody was hired.")
		return
	}
	outfit := "none"
	switch o := f.val("outfit"); {
	case o == "Role outfit":
		outfit = "role"
	case strings.HasPrefix(o, "Like "):
		nm := strings.TrimPrefix(o, "Like ")
		for _, p := range nearbyPeopleOpts() {
			if personName(p) == nm {
				outfit = "like:" + strings.SplitN(p, "|", 2)[0]
			}
		}
	}
	staffMu.Lock()
	rk := strings.ToLower(role)
	if staff.Roles[rk] == nil {
		staff.Roles[rk] = &StaffRole{Name: role}
	}
	if desc != "" {
		staff.Roles[rk].Desc = desc
	} else {
		desc = staff.Roles[rk].Desc
	}
	staffMu.Unlock()
	var names []string
	for _, p := range people {
		id := strings.SplitN(p, "|", 2)[0]
		n := npcSnapshot(id)
		if n.Key == "" {
			getNPC(id)
			n = npcSnapshot(id)
		}
		if n.Key == "" {
			continue
		}
		// their number, and a lasting record (an employee must come back)
		if !hasContact(id) {
			setContact(id)
		}
		if n.VNID == "" {
			if _, err := persistNPC(id, "hired by "+playerName()); err == nil {
				n = npcSnapshot(id)
			}
		}
		e := &Employee{Key: n.Key, Name: n.Name, Role: role, Desc: desc, Pay: pay, Start: start, End: end, AllDay: allDay,
			Armed: armed, Outfit: outfit, WorkName: wn, WorkX: wx, WorkY: wy, WorkZ: wz, HiredAt: time.Now(), Status: "active",
			Terms: terms, Cut: cut, Level: 1, PrevJob: jobOf(n), PrevOutfit: n.Outfit, PrevOutfitMK: n.OutfitMK}
		if old, had := employeeRecord(n.Key); had && old.Status != "active" && old.PrevJob != "" {
			e.PrevJob = old.PrevJob // hired again: what they did before the first time
		}
		staffMu.Lock()
		staff.Employees[n.Key] = e
		if manager {
			setManagerLocked(n.Key)
		}
		saveStaffLocked()
		staffMu.Unlock()
		setJob(n.Key, fmt.Sprintf("%s for %s (at %s)", role, playerName(), wn))
		weapon := "You don't carry a gun on the job."
		if armed {
			weapon = "You hold your gun out on the job, at all times."
		}
		payTerms := fmt.Sprintf("Pay: $%d a day, paid when the day turns.", pay)
		switch terms {
		case "partner":
			payTerms = fmt.Sprintf("You're a partner: no daily pay, you take %d%% of what you bring in.", cut)
		case "sworn":
			payTerms = fmt.Sprintf("You're sworn to them: $%d a day, and your job is service, not bringing money in.", pay)
		}
		mgr := ""
		if manager {
			mgr = " You manage the place: you keep the takings until " + playerName() + " comes for them."
		}
		mem := fmt.Sprintf("%s hired you as their %s. %s %s Hours: %s. Your workplace: %s. %s%s Before this you were: %s.",
			playerName(), role, strings.TrimSpace(desc+"."), payTerms, e.hours(), wn, weapon, mgr, firstNonEmpty(e.PrevJob, "not working for anyone"))
		if desc == "" {
			mem = strings.Replace(mem, " . ", " ", 1)
		}
		addMemory(n.Key, mem)
		employmentMeta(n.Key)
		emitEvent("employee_hired", map[string]any{"role": role, "pay": pay, "work": wn}, n.ID, "player", EmitOpts{Text: n.Name + " was hired by " + playerName() + " as " + role + " at " + wn, Importance: 3})
		names = append(names, n.Name)
		if strings.EqualFold(role, "Guard") { // (2.1.64) a guard without a gun of their own gets a pistol
			sendCmd("ACT", "arm_if_unarmed", n.ID, noID, "")
			addMemory(n.Key, "As your boss's guard, you carry a gun on the job ("+playerName()+" made sure you have one).")
		}
		if outfit != "none" {
			go applyEmployeeOutfit(n.Key)
		}
	}
	if len(names) > 0 {
		noticeInfo("", "Hired", fmt.Sprintf("%s: %s, $%d a day, %s, at %s.", strings.Join(names, ", "), role, pay, hoursText(allDay, start, end), wn))
		docWrite("staff", fmt.Sprintf("hired %s as %s ($%d/day) at %s", strings.Join(names, ", "), role, pay, wn))
		staffNudge()
	}
}

func hoursText(all bool, s, e float64) string {
	return Employee{AllDay: all, Start: s, End: e}.hours()
}

func fireForm(n NPC) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	f := &formDef{
		Title: "Fire " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("%s, $%d a day, at %s", e.Role, e.Pay, e.WorkName)},
			{Key: "why", Label: "Reason (optional)", Kind: "text"},
		},
		OnDone: func(btn int, ff *formDef) {
			if btn != 0 {
				if btn == 1 {
					addMemory(e.Key, playerName()+" almost fired you, then changed their mind.")
				}
				return
			}
			fireEmployee(e.Key, ff.val("why"))
		},
	}
	openForm(f)
}

func fireEmployee(key, why string) bool {
	staffMu.Lock()
	e, ok := staff.Employees[key]
	if !ok || e.Status != "active" {
		staffMu.Unlock()
		return false
	}
	e.Status = "fired"
	if s := currentWorld(); s != nil {
		e.EndedAt = fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
	}
	e.Manager = false
	saveStaffLocked()
	name, role := e.Name, e.Role
	cp := *e
	staffMu.Unlock()
	go afterJob(cp) // (2.1.60) their own clothes, their old job (and home) back
	m := playerName() + " fired you from your job as their " + role + "."
	if strings.TrimSpace(why) != "" {
		m += " Why: " + strings.TrimSpace(why) + "."
	}
	addMemory(key, m)
	employmentMeta(key)
	if n := npcSnapshot(key); n.ID != "" {
		sendCmd("STAFF", n.ID, "0", "0", "0,0,0", "0")
	}
	noticeInfo("", "Fired", name+" no longer works for you.")
	emitEvent("employee_fired", map[string]any{"role": role}, npcSnapshot(key).ID, "player", EmitOpts{Text: name + " was fired by " + playerName(), Importance: 3})
	return true
}

func roleForm(n NPC) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	f := &formDef{
		Title: "Change " + e.Name + "'s job",
		Fields: []formField{
			{Key: "role", Label: "Role", Kind: "text", Value: e.Role, Options: roleNames()},
			{Key: "desc", Label: "Description", Kind: "text", Value: e.Desc},
			{Key: "terms", Label: "Terms", Kind: "choice", Value: termsLabel(e.Terms), Options: []string{"Employed", "Partnership", "Sworn"}},
			{Key: "pay", Label: "Pay ($ a day)", Kind: "number", Value: map[bool]string{true: strconv.Itoa(e.Pay), false: ""}[e.Pay > 0], When: notPartner},
			{Key: "cut", Label: "Worker's cut (%)", Kind: "number", Max: 100, Help: "of what they make, theirs to keep (up to 100)", Value: map[bool]string{true: strconv.Itoa(e.Cut), false: ""}[e.Cut > 0], When: isPartnerForm},
			{Key: "manager", Label: "Manager of the place?", Kind: "toggle", Value: map[bool]string{true: "yes", false: "no"}[e.Manager]},
			{Key: "start", Label: "Start time", Kind: "text", Value: staffClock(e.Start)},
			{Key: "end", Label: "End time", Kind: "text", Value: staffClock(e.End)},
			{Key: "allday", Label: "24 hours?", Kind: "toggle", Value: map[bool]string{true: "yes", false: "no"}[e.AllDay]},
			{Key: "armed", Label: "Hold weapon", Kind: "toggle", Value: map[bool]string{true: "yes", false: "no"}[e.Armed]},
			{Key: "work", Label: "Work location", Kind: "place", Value: fmt.Sprintf("%s (%d stationed)", e.WorkName, countAt(e.WorkName))},
		},
		Places: placeOptions,
	}
	f.OnPick = func(ff *formDef, i int) {
		if ff.Fields[i].Key == "role" {
			if r, ok := staffRoleOf(ff.Fields[i].Value); ok && r.Desc != "" {
				ff.set("desc", r.Desc)
			}
		}
	}
	f.OnDone = func(btn int, ff *formDef) {
		if btn != 0 {
			return
		}
		role := firstNonEmpty(strings.TrimSpace(ff.val("role")), e.Role)
		start, ok1 := parseClock(ff.val("start"))
		end, ok2 := parseClock(ff.val("end"))
		wn, wx, wy, wz, okW := resolveWork(ff.val("work"))
		staffMu.Lock()
		x := staff.Employees[e.Key]
		if x == nil {
			staffMu.Unlock()
			return
		}
		x.Role, x.Desc = role, ff.val("desc")
		if ok1 {
			x.Start = start
		}
		if ok2 {
			x.End = end
		}
		x.AllDay, x.Armed = ff.val("allday") == "yes", ff.val("armed") == "yes"
		x.Terms = termsKey(ff.val("terms"))
		if c, err := strconv.Atoi(strings.TrimSuffix(ff.val("cut"), "%")); err == nil && c >= 0 && c <= 100 {
			x.Cut = c
		}
		if p, err := strconv.Atoi(strings.TrimPrefix(ff.val("pay"), "$")); err == nil && p >= 0 {
			x.Pay = p
		}
		if x.Terms == "partner" {
			x.Pay = 0
		}
		if okW {
			x.WorkName, x.WorkX, x.WorkY, x.WorkZ = wn, wx, wy, wz
		}
		if ff.val("manager") == "yes" {
			setManagerLocked(x.Key)
		} else {
			x.Manager = false
		}
		rk := strings.ToLower(role)
		if staff.Roles[rk] == nil {
			staff.Roles[rk] = &StaffRole{Name: role}
		}
		if x.Desc != "" {
			staff.Roles[rk].Desc = x.Desc
		}
		cp := *x
		saveStaffLocked()
		staffMu.Unlock()
		employmentMeta(e.Key)
		setJob(e.Key, fmt.Sprintf("%s for %s (at %s)", cp.Role, playerName(), cp.WorkName))
		addMemory(e.Key, fmt.Sprintf("%s changed your job: you're their %s now. %s Hours: %s. Workplace: %s.", playerName(), cp.Role, cp.Desc, cp.hours(), cp.WorkName))
		noticeInfo("", "Job changed", fmt.Sprintf("%s: %s, %s, at %s.", cp.Name, cp.Role, cp.hours(), cp.WorkName))
		staffNudge()
	}
	openForm(f)
}

// what the terms field says: which of the pay / cut / makes fields go with it
func isPartnerForm(f *formDef) bool { return termsKey(f.val("terms")) == "partner" }
func notPartner(f *formDef) bool    { return !isPartnerForm(f) }
func notSworn(f *formDef) bool      { return termsKey(f.val("terms")) != "sworn" }

func countAt(work string) int {
	n := 0
	for _, e := range activeEmployees() {
		if strings.EqualFold(e.WorkName, work) {
			n++
		}
	}
	return n
}

func raiseForm(n NPC, said int) {
	e, ok := employeeOf(n.ID)
	if !ok {
		return
	}
	v := ""
	if said > 0 {
		v = strconv.Itoa(said)
	}
	if e.Terms == "partner" {
		raiseCutForm(e, said)
		return
	}
	f := &formDef{
		Title: "Raise for " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("$%d a day (%s)", e.Pay, e.Role)},
			{Key: "pay", Label: "New pay ($ a day)", Kind: "number", Value: v},
		},
		OnDone: func(btn int, ff *formDef) {
			if btn == 2 {
				return
			}
			if btn == 1 {
				addMemory(e.Key, playerName()+" turned down giving you a raise.")
				return
			}
			np, err := strconv.Atoi(strings.TrimPrefix(ff.val("pay"), "$"))
			if err != nil || np <= 0 {
				noticeInfo("", "Raise", "No new pay was filled in: nothing changed.")
				return
			}
			staffMu.Lock()
			if x := staff.Employees[e.Key]; x != nil {
				x.Pay = np
				saveStaffLocked()
			}
			staffMu.Unlock()
			word := "a raise"
			if np < e.Pay {
				word = "a pay cut"
			}
			employmentMeta(e.Key)
			addMemory(e.Key, fmt.Sprintf("%s gave you %s: $%d a day now (it was $%d).", playerName(), word, np, e.Pay))
			noticeInfo("", "Pay", fmt.Sprintf("%s now makes $%d a day (was $%d).", e.Name, np, e.Pay))
		},
	}
	openForm(f)
}

// raiseCutForm: a partner's raise is a bigger cut.
func raiseCutForm(e Employee, said int) {
	v := ""
	if said > 0 && said <= 100 {
		v = strconv.Itoa(said)
	}
	openForm(&formDef{
		Title: "Bigger cut for " + e.Name,
		Fields: []formField{
			{Key: "info", Label: "Now", Kind: "info", Value: fmt.Sprintf("%d%% of what they make (partner, %s)", e.Cut, e.Role)},
			{Key: "cut", Label: "New cut (%)", Kind: "number", Max: 100, Help: "of what they make, theirs to keep (up to 100)", Value: v},
		},
		OnDone: func(btn int, ff *formDef) {
			if btn == 2 {
				return
			}
			if btn == 1 {
				addMemory(e.Key, playerName()+" turned down giving you a bigger cut.")
				return
			}
			nc, err := strconv.Atoi(strings.TrimSuffix(ff.val("cut"), "%"))
			if err != nil || nc < 0 || nc > 100 {
				noticeInfo("", "Cut", "No new cut (0 to 100%) was filled in: nothing changed.")
				return
			}
			staffMu.Lock()
			if x := staff.Employees[e.Key]; x != nil {
				x.Cut = nc
				saveStaffLocked()
			}
			staffMu.Unlock()
			employmentMeta(e.Key)
			addMemory(e.Key, fmt.Sprintf("%s changed your partner's cut: %d%% now (it was %d%%).", playerName(), nc, e.Cut))
			noticeInfo("", "Cut", fmt.Sprintf("%s's cut is %d%% now (was %d%%).", e.Name, nc, e.Cut))
		},
	})
}

// ---------------------------------------------------------------- outfits

// applyEmployeeOutfit: the employee's outfit (the role's, or someone's they were told to look like) when it fits
// their model; "" or why not.
func applyEmployeeOutfit(key string) string {
	e, ok := employeeOf(key)
	if !ok {
		return "not an employee"
	}
	n := npcSnapshot(key)
	var ok2 bool
	var okey, omk string
	switch {
	case e.Outfit == "role":
		r, have := staffRoleOf(e.Role)
		if !have || r.OutfitKey == "" {
			return "the role has no outfit yet"
		}
		okey, omk, ok2 = r.OutfitKey, r.OutfitMK, true
	case strings.HasPrefix(e.Outfit, "like:"):
		src := strings.TrimPrefix(e.Outfit, "like:")
		k, good := readOutfit(src)
		if !good {
			return "that person's outfit couldn't be read"
		}
		okey, ok2 = k, true
		if w := currentWorld(); w != nil {
			if p, have := w.ped(src); have {
				omk = p.MK
			}
		}
	}
	if !ok2 {
		return ""
	}
	if !sameModel(omk, n.ModelKey) || omk == "" {
		return "a different body model: outfits can't move between models in this game"
	}
	return wearOutfit(key, okey, omk)
}

// wearOutfit: they're swapped for a copy of themselves dressed in that outfit key (same model only).
func wearOutfit(key, okey, omk string) string {
	withNPC(key, func(x *NPC) { x.Outfit, x.OutfitMK = okey, omk })
	saveNPCStore()
	n := npcSnapshot(key)
	s := currentWorld()
	if s == nil {
		return ""
	}
	p, ok := s.ped(n.ID)
	if !ok || p.Dead || p.Veh {
		return "" // they come back in it next time they're brought in
	}
	old := n.ID
	id, err := spawnAt("SPAWN", n.ModelKey, p.X, p.Y, p.Z, p.H, okey)
	if err != nil {
		return "the outfit couldn't be put on (" + err.Error() + ")"
	}
	for t0 := time.Now(); time.Since(t0) < 3*time.Second; time.Sleep(200 * time.Millisecond) {
		if w := currentWorld(); w != nil {
			if _, seen := w.ped(id); seen {
				break
			}
		}
	}
	comp := isCompanionNPC(n)
	sendCmd("ACT", "despawn", old, noID, "")
	linkEntity(n.Key, id)
	keepAlive(id)
	if comp {
		sendCmd("ACT", companionCmd(), id, noID, "")
	}
	staffForget(n.Key)
	return ""
}

// setRoleOutfit: the outfit this employee wears becomes their role's; the others of that role with the same model put it on.
func setRoleOutfit(key string) string {
	e, ok := employeeOf(key)
	if !ok {
		return ""
	}
	n := npcSnapshot(key)
	k, good := readOutfit(n.ID)
	if !good {
		return "their outfit couldn't be read in this game build"
	}
	mk := n.ModelKey
	if w := currentWorld(); w != nil {
		if p, have := w.ped(n.ID); have {
			mk = p.MK
		}
	}
	staffMu.Lock()
	rk := strings.ToLower(e.Role)
	if staff.Roles[rk] == nil {
		staff.Roles[rk] = &StaffRole{Name: e.Role}
	}
	staff.Roles[rk].OutfitKey, staff.Roles[rk].OutfitMK, staff.Roles[rk].OutfitFrom = k, mk, e.Name
	var keys []string
	for _, x := range staff.Employees {
		if x.Status != "active" || !strings.EqualFold(x.Role, e.Role) || x.Key == key {
			continue
		}
		x.Outfit = "role"
		keys = append(keys, x.Key)
	}
	saveStaffLocked()
	staffMu.Unlock()
	var same []string
	others := 0
	for _, k2 := range keys { // (no NPC lookups under the staff lock)
		if sameModel(npcSnapshot(k2).ModelKey, mk) {
			same = append(same, k2)
		} else {
			others++
		}
	}
	for _, k2 := range same {
		go applyEmployeeOutfit(k2)
	}
	msg := fmt.Sprintf("%s's outfit is now the %s outfit.", e.Name, e.Role)
	if len(same) > 0 {
		msg += fmt.Sprintf(" %d other %s(s) of the same build put it on.", len(same), e.Role)
	}
	if others > 0 {
		msg += fmt.Sprintf(" %d of a different build keep their own (outfits can't move between body models).", others)
	}
	noticeInfo("", "Role outfit", msg)
	return msg
}

// ---------------------------------------------------------------- payroll

func payrollTick(s *Snapshot) {
	if s == nil || s.Clock.Yr == 0 {
		return
	}
	day := fmt.Sprintf("%04d-%02d-%02d", s.Clock.Yr, s.Clock.Mon, s.Clock.Day)
	staffMu.Lock()
	if staff.LastPayDay == "" {
		staff.LastPayDay = day
		saveStaffLocked()
		staffMu.Unlock()
		return
	}
	if staff.LastPayDay == day {
		staffMu.Unlock()
		return
	}
	staff.LastPayDay = day
	var due []*Employee
	total := 0
	for _, e := range staff.Employees {
		if e.Status == "active" && e.Pay > 0 && e.LastPaid != day && e.Terms != "partner" { // partners: a cut, no wage
			due = append(due, e)
			total += e.Pay
		}
	}
	saveStaffLocked()
	staffMu.Unlock()
	go businessDay(day) // (2.1.60) what each place made today
	if total == 0 {
		return
	}
	go func() {
		r := takeFromPlayer(total)
		switch r {
		case payDone, payLedger:
			staffMu.Lock()
			for _, e := range due {
				e.LastPaid, e.PaidTotal = day, e.PaidTotal+e.Pay
			}
			saveStaffLocked()
			staffMu.Unlock()
			for _, e := range due {
				pay := e.Pay
				withNPC(e.Key, func(x *NPC) { x.Bucked += pay })
				addMemory(e.Key, fmt.Sprintf("Payday: %s paid you $%d for the day.", playerName(), pay))
			}
			saveNPCStore()
			noticeInfo("", "Payroll", fmt.Sprintf("$%d paid in wages to %d employee%s.", total, len(due), plural(len(due))))
			docWrite("staff", fmt.Sprintf("payroll %s: $%d to %d", day, total, len(due)))
		default:
			why := "the payment didn't go through"
			if r == payShort {
				why = "you don't have that much"
			}
			for _, e := range due {
				addMemory(e.Key, fmt.Sprintf("Payday came and %s didn't pay you your $%d.", playerName(), e.Pay))
			}
			noticeInfo("", "Payroll", fmt.Sprintf("Wages of $%d weren't paid: %s.", total, why))
			docWrite("staff", fmt.Sprintf("payroll %s failed: $%d (%s)", day, total, why))
		}
	}()
}

// ---------------------------------------------------------------- in the world

var (
	staffSent     = map[string]string{} // key -> the last STAFF line sent
	staffSentAt   = map[string]time.Time{}
	staffFollow   = map[string]bool{}
	staffSpawnAt  = map[string]time.Time{}
	staffKeptAt   = map[string]time.Time{}
	staffHomeSent = map[string]bool{}
	staffKick     = make(chan struct{}, 1)
)

func staffNudge() {
	select {
	case staffKick <- struct{}{}:
	default:
	}
}

func staffForget(key string) {
	staffMu.Lock()
	delete(staffSent, key)
	staffMu.Unlock()
}

func runStaff() {
	t := time.NewTicker(4 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-staffKick:
		}
		if !gameActive() {
			continue
		}
		s := currentWorld()
		if s == nil {
			continue
		}
		payrollTick(s)
		staffWorld(s)
		bizTick(s) // (2.1.60) IntelEngine events at your workplaces
	}
}

func staffWorld(s *Snapshot) {
	for _, e := range activeEmployees() {
		n := npcSnapshot(e.Key)
		if n.Key == "" {
			continue
		}
		if n.Deceased {
			employeeDied(e, "dead")
			continue
		}
		p, here := s.ped(n.ID)
		if here && p.Dead {
			employeeDied(e, "killed")
			continue
		}
		// (2.1.61) on a visit (IntelEngine, or coming to you): the visit has them. Bringing them "back to work"
		// while their body was out driving over made a second copy, and the first went on as a nameless stranger
		// ("Vy Wu" sitting in her car, saying nothing).
		if v := visitOf(e.Key); v != nil && v.State != "arrived" && v.State != "failed" {
			continue
		}
		duty := e.onDuty(s)
		comp := isCompanionNPC(n)
		staffMu.Lock()
		wasComp := staffFollow[e.Key]
		staffFollow[e.Key] = comp
		staffMu.Unlock()
		if !here {
			// (2.1.61) kept in the world: an employee the game removed (or never brought in) is made again where
			// they should be: at work on their hours, at home off them. Only once you're close enough for the game
			// to have that spot loaded (200 m), so nobody is dropped into an empty map; one at a time, not too often.
			gone := n.ID == "" || n.Despawned
			if gone && !comp {
				sx, sy, sz, ok := e.WorkX, e.WorkY, e.WorkZ, duty
				if !duty {
					if h := homeOf(n); h != nil && h.X != 0 && !h.Homeless {
						sx, sy, sz, ok = h.X, h.Y, h.Z, true
					}
				}
				if ok && math.Hypot(s.Player.X-sx, s.Player.Y-sy) < 200 {
					staffMu.Lock()
					last := staffSpawnAt[e.Key]
					go1 := time.Since(last) > 30*time.Second
					if go1 {
						staffSpawnAt[e.Key] = time.Now()
					}
					staffMu.Unlock()
					if go1 {
						go bringBack(e, sx, sy, sz, duty)
					}
				}
			}
			continue
		}
		// (2.1.61) still theirs to keep: the game's hold on them is renewed every minute
		staffMu.Lock()
		renew := time.Since(staffKeptAt[e.Key]) > time.Minute
		if renew {
			staffKeptAt[e.Key] = time.Now()
		}
		staffMu.Unlock()
		if renew {
			sendCmd("ACT", "keep", n.ID, noID, "")
		}
		mode := "2"
		if duty && !comp {
			mode = "1"
		}
		armed := "0"
		if e.Armed {
			armed = "1"
		}
		line := fmt.Sprintf("%s %s %s %.1f,%.1f,%.1f 15", n.ID, mode, armed, e.WorkX, e.WorkY, e.WorkZ)
		staffMu.Lock()
		resend := staffSent[e.Key] != line || time.Since(staffSentAt[e.Key]) > 30*time.Second
		if resend {
			staffSent[e.Key], staffSentAt[e.Key] = line, time.Now()
		}
		homeSent := staffHomeSent[e.Key]
		staffMu.Unlock()
		if resend {
			sendCmd("STAFF", n.ID, mode, armed, fmt.Sprintf("%.1f,%.1f,%.1f", e.WorkX, e.WorkY, e.WorkZ), "15")
		}
		// let go as a companion: back to work or home by their hours
		if wasComp && !comp {
			if duty {
				travel(n, e.WorkX, e.WorkY, e.WorkZ, false) // (2.1.62) on foot when it's close, their car when it's far
				docWrite("staff", n.Name+": no longer with you: back to work at "+e.WorkName)
			} else if h := homeOf(n); h != nil && h.X != 0 {
				travel(n, h.X, h.Y, h.Z, false)
				docWrite("staff", n.Name+": no longer with you: off duty, heading home")
			}
		}
		// off duty (not with you): they head home once
		if !duty && !comp && !homeSent {
			if h := homeOf(n); h != nil && h.X != 0 && math.Hypot(p.X-e.WorkX, p.Y-e.WorkY) < 40 {
				travel(n, h.X, h.Y, h.Z, false) // (2.1.62) their car when home is far
			}
			staffMu.Lock()
			staffHomeSent[e.Key] = true
			staffMu.Unlock()
		}
		if duty {
			staffMu.Lock()
			staffHomeSent[e.Key] = false
			staffMu.Unlock()
		}
	}
}

// bringBack: an employee the game removed, made again at work (on their hours) or at home (off them), a little off
// the spot.
func bringBack(e Employee, x, y, z float64, atWork bool) {
	n := npcSnapshot(e.Key)
	if n.ModelKey == "" {
		return
	}
	where := "home"
	if atWork {
		where = "work at " + e.WorkName
	}
	id, err := spawnPersonAt(n, x+2, y+2, z+0.5, 0)
	if err != nil {
		docWrite("staff", n.Name+": couldn't be brought back to "+where+" ("+err.Error()+")")
		return
	}
	linkEntity(n.Key, id)
	keepAlive(id)
	withNPC(n.Key, func(x *NPC) { x.Despawned = false })
	staffForget(n.Key)
	docWrite("staff", n.Name+": back in the world, at "+where)
	staffNudge()
}

func employeeDied(e Employee, how string) {
	staffMu.Lock()
	x := staff.Employees[e.Key]
	if x == nil || x.Status != "active" {
		staffMu.Unlock()
		return
	}
	x.Status = "dead"
	saveStaffLocked()
	staffMu.Unlock()
	employmentMeta(e.Key)
	noticeInfo("", "Payroll", fmt.Sprintf("%s (%s) was %s: off the payroll.", e.Name, e.Role, how))
	docWrite("staff", e.Name+" died: off the payroll")
}

// ---------------------------------------------------------------- what people know

// employeeNote: an employee's job, for their own prompt.
func employeeNote(id string) []string {
	return employeeNoteKey(npcKeyFor(id))
}

// employeeNoteKey: the same by NPC key, with no NPC-store lock (it goes into every bio).
func employeeNoteKey(key string) []string {
	if key == "" {
		return nil
	}
	e, ok := employeeByKey(key)
	if !ok {
		if old, had := employeeRecordByKey(key); had && old.Status == "fired" {
			return []string{fmt.Sprintf("You USED to work for %s as their %s at %s, until they let you go%s. That job is over. What you do now: %s.",
				playerName(), old.Role, old.WorkName, map[bool]string{true: " (" + old.EndedAt + ")", false: ""}[old.EndedAt != ""], firstNonEmpty(old.PrevJob, "you're between jobs"))}
		}
		return nil
	}
	s := currentWorld()
	duty := "off duty right now"
	if e.onDuty(s) {
		duty = "on duty right now"
	}
	gun := ""
	if e.Armed {
		gun = " You hold your gun out on the job."
	}
	d := ""
	if e.Desc != "" {
		d = " (" + e.Desc + ")"
	}
	terms := fmt.Sprintf("$%d a day", e.Pay)
	switch e.Terms {
	case "partner":
		terms = fmt.Sprintf("a partner, taking %d%% of what you bring in", e.Cut)
	case "sworn":
		terms = fmt.Sprintf("sworn to them, $%d a day", e.Pay)
	}
	mgr := ""
	m, hasM := placeManager(e.WorkName)
	if hasM && m.Key != e.Key { // (2.1.61) who they answer to there
		mgr = fmt.Sprintf(" Your manager at %s is %s (%s).", e.WorkName, m.Name, m.Role)
	}
	var mates []string // (2.1.61) who they work with
	for _, o := range activeEmployees() {
		if o.Key != e.Key && strings.EqualFold(o.WorkName, e.WorkName) {
			x := o.Name + " (" + o.Role
			if hasM && o.Key == m.Key {
				x += ", the manager"
			}
			mates = append(mates, x+")")
		}
	}
	if len(mates) > 0 {
		mgr += " You work there with " + strings.Join(mates, ", ") + "."
	} else {
		mgr += " Nobody else of " + playerName() + "'s works there with you."
	}
	if hasM && m.Key == e.Key {
		staffMu.Lock()
		bal := 0
		if l := staff.Ledgers[strings.ToLower(e.WorkName)]; l != nil {
			bal = l.Balance
		}
		staffMu.Unlock()
		mgr += fmt.Sprintf(" You manage %s and you're holding $%d in takings for %s.", e.WorkName, bal, playerName())
	}
	before := ""
	if e.PrevJob != "" {
		before = " Before this job you were " + e.PrevJob + "; that's what you used to do."
	}
	return []string{fmt.Sprintf("[JOB] What you do NOW: you work for %s as their %s%s (%s), %s, at %s; %s.%s%s%s You're on %s's side: you'd never hurt them, and you back them up in a fight.",
		playerName(), e.Role, d, terms, e.hours(), e.WorkName, duty, gun, mgr, before, playerName())}
}

// staffNote: what the player's companions know about the staff (a short roster), and what anyone at a workplace
// sees going on there.
func staffNote(n NPC) []string {
	es := activeEmployees()
	if len(es) == 0 {
		return nil
	}
	if isCompanionNPC(n) {
		by := map[string][]string{}
		var order []string
		for _, e := range es {
			if by[e.WorkName] == nil {
				order = append(order, e.WorkName)
			}
			by[e.WorkName] = append(by[e.WorkName], e.Name+" ("+e.Role+")")
		}
		var parts []string
		for _, w := range order {
			l := by[w]
			if len(l) > 6 {
				l = append(l[:6], fmt.Sprintf("%d more", len(by[w])-6))
			}
			parts = append(parts, w+": "+strings.Join(l, ", "))
		}
		return []string{playerName() + "'s people on the payroll: " + strings.Join(parts, "; ") + "."}
	}
	return nil
}

// ---------------------------------------------------------------- actions

func init() {
	actionDefs = append(actionDefs,
		&ActionDef{Name: "HireNPC", Category: "Work", DefaultOn: true, Params: `{"role": "optional: the job the player offered", "pay": "optional: dollars a day the player said", "description": "optional: what the job is"}`,
			Description: "The player offers you a job (\"come work for me\", \"I've got a job for you\", \"I need you on my crew at the club\"). Use it right away, on the line where you answer the offer, EVEN IF you still have questions (pay, hours, what the work is): ask them in your line and choose this anyway. It opens a form for the player to fill in the role, pay, hours and where you work; nothing is settled until they accept it.",
			Effect:      "the player gets the hiring form, filled in with you (and anything they already said)", When: "not already working for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				return !isEmployee(n.ID) && p.Human && !p.Dead && !p.Combat // anyone
			},
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				pay := amountParam(prm["pay"])
				if pay == 0 {
					pay = lastPlayerAmount(n)
				}
				go hireForm(n, prm["role"], prm["description"], pay)
				return n.Name + " is up for the job: the hiring form is open"
			}},
		&ActionDef{Name: "FireNPC", Category: "Work", DefaultOn: true,
			Description: "The player fires you (\"you're fired\", \"you don't work for me anymore\", \"clear out your stuff\"): a form opens for them to confirm.",
			Effect:      "the player gets the firing form", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				go fireForm(n)
				return "the form to fire " + n.Name + " is open"
			}},
		&ActionDef{Name: "UpdateNPCRole", Category: "Work", DefaultOn: true,
			Description: "The player changes your job: a new role, hours, workplace or duties (\"I'm moving you to security\", \"you'll work nights now\").",
			Effect:      "the player gets the form to change your job", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				go roleForm(n)
				return "the form to change " + n.Name + "'s job is open"
			}},
		&ActionDef{Name: "GiveRaise", Category: "Work", DefaultOn: true, Params: `{"pay": "optional: the new daily pay the player said, in dollars"}`,
			Description: "The player gives you a raise (or changes your pay): \"I'm bumping you to 300 a day\".",
			Effect:      "the player gets the raise form, with the new pay they said filled in", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) },
			run: func(s *Snapshot, n NPC, prm map[string]string) string {
				said := amountParam(prm["pay"])
				if said == 0 {
					said = lastPlayerAmount(n)
				}
				go raiseForm(n, said)
				return "the raise form for " + n.Name + " is open"
			}},
		&ActionDef{Name: "SetRoleOutfit", Category: "Work", DefaultOn: true,
			Description: "The player tells you the outfit you're wearing is the uniform for your role (\"make this the outfit for everyone on the door\").",
			Effect:      "your outfit becomes your role's: the others in your role with the same build put it on", When: "you work for the player (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool { return isEmployee(n.ID) && !p.Veh },
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				return setRoleOutfit(n.Key)
			}},
		&ActionDef{Name: "FixRoleOutfit", Category: "Work", DefaultOn: true,
			Description: "The player tells you to put your role's outfit back on (\"fix your uniform\", \"get back in your work clothes\").",
			Effect:      "you change back into your role's outfit (same build only)", When: "you work for the player and your role has an outfit (2.1.60)",
			eligible: func(p Ped, n NPC, s *Snapshot) bool {
				e, ok := employeeOf(n.ID)
				if !ok || p.Veh {
					return false
				}
				r, have := staffRoleOf(e.Role)
				return have && r.OutfitKey != ""
			},
			run: func(s *Snapshot, n NPC, _ map[string]string) string {
				staffMu.Lock()
				if x := staff.Employees[n.Key]; x != nil {
					x.Outfit = "role"
					saveStaffLocked()
				}
				staffMu.Unlock()
				if why := applyEmployeeOutfit(n.Key); why != "" {
					noticeInfo("", "Role outfit", n.Name+": "+why)
					return ""
				}
				return n.Name + " is back in the role's outfit"
			}},
	)
	for _, d := range []MetaDef{
		{Plugin: "employment", Key: "employer", Type: "text", Default: "", Description: "Who they work for (2.1.60)"},
		{Plugin: "employment", Key: "role", Type: "text", Default: "", Description: "Their job for the player"},
		{Plugin: "employment", Key: "pay", Type: "number", Default: 0.0, Min: 0, Max: 1000000, Description: "Dollars a day"},
		{Plugin: "employment", Key: "workplace", Type: "text", Default: "", Description: "Where they work"},
		{Plugin: "employment", Key: "status", Type: "text", Default: "", Description: "active, fired or dead"},
		{Plugin: "employment", Key: "terms", Type: "text", Default: "", Description: "employed, partner or sworn"},
		{Plugin: "employment", Key: "previous_job", Type: "text", Default: "", Description: "The job they had for the player before they were let go"},
	} {
		_ = metaDefine(d)
	}
	go func() {
		for !isConnected() {
			time.Sleep(2 * time.Second)
		}
		loadStaff()
		runStaff()
	}()
}

// ---------------------------------------------------------------- the dashboard (SeverActions plugin page)

func staffAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/employees", func(w http.ResponseWriter, r *http.Request) {
		loadStaff()
		s := currentWorld()
		type row struct {
			Employee
			Where  string `json:"where"`
			Home   string `json:"home"`
			OnDuty bool   `json:"on_duty"`
			Model  string `json:"model"`
			Makes  int    `json:"makes"`
			IsMgr  bool   `json:"is_manager"`
		}
		var rows []row
		staffMu.Lock()
		all := make([]Employee, 0, len(staff.Employees))
		for _, e := range staff.Employees {
			all = append(all, *e)
		}
		var roles []StaffRole
		lpd := staff.LastPayDay
		for _, x := range staff.Roles {
			roles = append(roles, *x)
		}
		staffMu.Unlock()
		sort.Slice(all, func(i, j int) bool {
			if all[i].Status != all[j].Status {
				return all[i].Status == "active"
			}
			return all[i].Name < all[j].Name
		})
		sort.Slice(roles, func(i, j int) bool { return roles[i].Name < roles[j].Name })
		for _, e := range all {
			n := npcSnapshot(e.Key)
			rw := row{Employee: e, Where: "not around", Model: n.ModelName, Makes: e.makesADay()}
			if e.Status == "active" {
				if m, ok := placeManager(e.WorkName); ok && m.Key == e.Key {
					rw.IsMgr = true
				}
			}
			if h := homeOf(n); h != nil {
				rw.Home = h.Text
			}
			if s != nil {
				rw.OnDuty = e.onDuty(s)
				if p, ok := s.ped(n.ID); ok {
					d := math.Hypot(p.X-e.WorkX, p.Y-e.WorkY)
					switch {
					case p.Dead:
						rw.Where = "dead"
					case d < 25:
						rw.Where = "at work"
					default:
						rw.Where = fmt.Sprintf("%.0f m from you", s.distToPlayer(p))
					}
				}
			}
			rows = append(rows, rw)
		}
		type place struct {
			Ledger
			Manager string `json:"manager"`
			Staff   int    `json:"staff"`
			Makes   int    `json:"makes"`
		}
		var placesOut []place
		seen := map[string]bool{}
		for _, l := range ledgerRows() {
			pl := place{Ledger: l}
			if m, ok := placeManager(l.Place); ok {
				pl.Manager = m.Name
			}
			for _, e := range activeEmployees() {
				if strings.EqualFold(e.WorkName, l.Place) {
					pl.Staff++
					pl.Makes += e.makesADay()
				}
			}
			seen[strings.ToLower(l.Place)] = true
			placesOut = append(placesOut, pl)
		}
		for _, wp := range workplaces() { // places with staff but nothing in the books yet
			if seen[strings.ToLower(wp.Name)] {
				continue
			}
			pl := place{Ledger: Ledger{Place: wp.Name}, Staff: wp.N}
			if m, ok := placeManager(wp.Name); ok {
				pl.Manager = m.Name
			}
			for _, e := range activeEmployees() {
				if strings.EqualFold(e.WorkName, wp.Name) {
					pl.Makes += e.makesADay()
				}
			}
			placesOut = append(placesOut, pl)
		}
		writeJSON(w, map[string]any{"employees": rows, "roles": roles, "last_pay_day": lpd, "places": placesOut, "work_log": workLogRows()})
	})
	mux.HandleFunc("POST /api/fw/employees/{key}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Do  string `json:"do"`
			Pay *int   `json:"pay"`
			Cut *int   `json:"cut"`
		}
		_ = readJSON(r, &in)
		key := r.PathValue("key")
		var msg string
		switch in.Do {
		case "directions": // (2.1.61) their location on your map, GPS to it, following them
			m, err := startLivePin(key)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			msg = m
		case "set": // (2.1.61) pay, cut (what they make is never set by hand: 2.1.63)
			staffMu.Lock()
			x := staff.Employees[key]
			if x == nil || x.Status != "active" {
				staffMu.Unlock()
				fail(w, 400, "not an employee")
				return
			}
			if in.Pay != nil && *in.Pay >= 0 && x.Terms != "partner" {
				x.Pay = *in.Pay
			}
			if in.Cut != nil && *in.Cut >= 0 && *in.Cut <= 100 {
				x.Cut = *in.Cut
			}
			cp := *x
			saveStaffLocked()
			staffMu.Unlock()
			employmentMeta(key)
			msg = fmt.Sprintf("%s: makes $%d on an average day, pay $%d, cut %d%%", cp.Name, cp.makesADay(), cp.Pay, cp.Cut)
		case "fire":
			if !fireEmployee(key, "") {
				fail(w, 400, "not an employee")
				return
			}
			msg = "fired"
		case "set_role_outfit":
			msg = setRoleOutfit(key)
		case "fix_outfit":
			staffMu.Lock()
			if x := staff.Employees[key]; x != nil {
				x.Outfit = "role"
				saveStaffLocked()
			}
			staffMu.Unlock()
			msg = firstNonEmpty(applyEmployeeOutfit(key), "done")
		default:
			fail(w, 400, "unknown")
			return
		}
		writeJSON(w, map[string]any{"ok": true, "message": msg})
	})
	mux.HandleFunc("POST /api/fw/roles", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Role string `json:"role"`
			Do   string `json:"do"`
		}
		_ = readJSON(r, &in)
		staffMu.Lock()
		rk := strings.ToLower(strings.TrimSpace(in.Role))
		x := staff.Roles[rk]
		if x == nil {
			staffMu.Unlock()
			fail(w, 404, "no such role")
			return
		}
		if in.Do == "clear_outfit" {
			x.OutfitKey, x.OutfitMK, x.OutfitFrom = "", "", ""
		}
		saveStaffLocked()
		staffMu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})
}

// employmentMeta: the employment fields on their record (the dashboard's "Plugin data"), from the employee record.
func employmentMeta(key string) {
	staffMu.Lock()
	e, ok := staff.Employees[key]
	var cp Employee
	if ok {
		cp = *e
	}
	staffMu.Unlock()
	if !ok {
		return
	}
	_, _ = metaSet(key, "employment.employer", playerName(), true)
	_, _ = metaSet(key, "employment.role", cp.Role, true)
	_, _ = metaSet(key, "employment.pay", float64(cp.Pay), true)
	_, _ = metaSet(key, "employment.workplace", cp.WorkName, true)
	_, _ = metaSet(key, "employment.status", cp.Status, true)
	_, _ = metaSet(key, "employment.terms", cp.Terms, true)
}

// employeeRecord: their record, whatever its status.
func employeeRecord(id string) (Employee, bool) {
	loadStaff()
	k := npcKeyFor(id)
	if k == "" {
		k = id
	}
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[k]
	if !ok {
		return Employee{}, false
	}
	return *e, true
}

// jobOf / setJob: the occupation in their bio (and quick bio), what they say they do.
func jobOf(n NPC) string {
	if n.Bio != nil && n.Bio.Occupation != "" {
		return n.Bio.Occupation
	}
	if n.Quick != nil && n.Quick.Occupation != "" {
		return n.Quick.Occupation
	}
	return n.Occupation
}

func setJob(key, job string) {
	withNPC(key, func(x *NPC) {
		x.Occupation = job
		if x.Bio != nil {
			x.Bio.Occupation = job
		}
		if x.Quick != nil {
			x.Quick.Occupation = job
		}
	})
	saveNPCStore()
}

// afterJob: let go: their own clothes back on (or a fresh look of their own when theirs isn't known), their old job
// back in their bio (with what they used to do for the player noted), a home the job gave them put back, and the
// previous job in their employment data.
func afterJob(e Employee) {
	if e.Outfit != "none" && e.Outfit != "" {
		n := npcSnapshot(e.Key)
		if e.PrevOutfit != "" && sameModel(e.PrevOutfitMK, n.ModelKey) {
			_ = wearOutfit(e.Key, e.PrevOutfit, e.PrevOutfitMK)
		} else if s := currentWorld(); s != nil {
			if _, here := s.ped(n.ID); here {
				_ = changeOutfit(e.Key) // the game dresses them in one of their model's own looks
			} else {
				withNPC(e.Key, func(x *NPC) { x.Outfit, x.OutfitMK = "", "" })
			}
		}
	}
	prev := firstNonEmpty(e.PrevJob, "between jobs")
	setJob(e.Key, fmt.Sprintf("%s (used to work for %s as their %s at %s)", prev, playerName(), e.Role, e.WorkName))
	if e.HomeByJob {
		_, _ = resetHome(e.Key)
	}
	_, _ = metaSet(e.Key, "employment.previous_job", fmt.Sprintf("%s for %s at %s", e.Role, playerName(), e.WorkName), true)
	_, _ = metaSet(e.Key, "employment.role", "", true)
	_, _ = metaSet(e.Key, "employment.workplace", "", true)
}

// employeeStays (2.1.62): an employee on their hours, not your companion and not out on a visit: their workplace
// comes first. Their usual day, leaving by car after being let go, a meet-up: none of it takes them off it (they
// kept walking to their car and back to their spot instead of settling in).
func employeeStays(n NPC) (Employee, bool) {
	e, ok := employeeOf(n.Key)
	if !ok || e.WorkX == 0 && e.WorkY == 0 {
		return Employee{}, false
	}
	s := currentWorld()
	if s == nil || !e.onDuty(s) || n.Following || n.Guard || isCompanionNPC(n) {
		return Employee{}, false
	}
	if v := visitOf(e.Key); v != nil && v.State != "arrived" && v.State != "failed" {
		return Employee{}, false
	}
	return e, true
}

// occupationNow (2.1.62): what they do, for the bio in every prompt (texts, reactions, visits, memories): an
// employee's job for the player first (with what they did before); a former employee's says they used to.
func occupationNow(n NPC) string {
	occ := ""
	if n.Bio != nil {
		occ = n.Bio.Occupation
	}
	if e, ok := employeeByKey(n.Key); ok {
		now := fmt.Sprintf("%s for %s at %s", e.Role, playerName(), e.WorkName)
		if e.Desc != "" {
			now += " (" + e.Desc + ")"
		}
		if strings.Contains(strings.ToLower(occ), strings.ToLower(e.Role)) {
			return occ + ". Right now: " + now + "."
		}
		before := firstNonEmpty(e.PrevJob, occ)
		if before != "" {
			return now + ". Before this job: " + before + "."
		}
		return now + "."
	}
	return occ
}

// employeeByKey: the active record by NPC key alone (no NPC-store lock: safe from inside prompt building).
func employeeByKey(key string) (Employee, bool) {
	if key == "" {
		return Employee{}, false
	}
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[key]
	if !ok || e.Status != "active" {
		return Employee{}, false
	}
	return *e, true
}

func employeeRecordByKey(key string) (Employee, bool) {
	loadStaff()
	staffMu.Lock()
	defer staffMu.Unlock()
	e, ok := staff.Employees[key]
	if !ok {
		return Employee{}, false
	}
	return *e, true
}

// jobSection (2.1.64): their job for the player, as its own section of the bio, so it's in EVERY prompt that
// carries the bio (talking, texting, reactions, visits, the Game Master, memories): they kept forgetting.
func jobSection(n NPC) string {
	lines := employeeNoteKey(n.Key)
	if len(lines) == 0 {
		return ""
	}
	h := "### Your job (this is true now: you already work for " + playerName() + "; never act as if you're still waiting to be hired)\n"
	if _, ok := employeeByKey(n.Key); !ok {
		h = "### Your old job\n"
	}
	out := h + strings.TrimPrefix(strings.Join(lines, "\n"), "[JOB] ") + "\n"
	if e, ok := employeeByKey(n.Key); ok {
		if b := bizNoteStaff(n.Key, e.WorkName); b != "" { // (2.1.64) what's going on at work right now
			out += b + "\n"
		}
	}
	return out
}
