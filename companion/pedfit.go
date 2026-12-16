package main

import (
	"fmt"
	"strings"
)

// Fitting people to their ped model (1.15.2). The game's model name says sex, age band, style and wealth
// (a_f_y_aa_touristgeneral_mixed_mixed_mid_00: a young woman, a tourist, middle class). Everything generated
// about a person stays inside that: their age, the job ViceNet guesses before anyone writes a bio, the quick
// bio, the full bio, the date of birth, the name, the voice.

// modelAgeBand: the age range the model's age letter means (ok=false: the model doesn't say).
func modelAgeBand(model string) (lo, hi int, label string, ok bool) {
	switch parseModelName(model).Age {
	case "young":
		return 18, 29, "young adult (18-29)", true
	case "middle-aged":
		return 30, 54, "middle-aged (30-54)", true
	case "older":
		return 55, 82, "older (55-82)", true
	}
	return 0, 0, "", false
}

// ageBand (2.0.13): the model's age band, else the one the game's population group means (OLDER_POP is older
// people; an "x" model, any age, in that group was coming out 21). ok=false: neither says.
func ageBand(n NPC) (lo, hi int, label string, ok bool) {
	if lo, hi, l, ok := modelAgeBand(n.ModelName); ok {
		return lo, hi, l, ok
	}
	switch strings.ToUpper(n.Group) {
	case "OLDER_POP":
		return 50, 80, "older (50-80, the game's OLDER_POP group)", true
	case "TOURIST_MID_OLD":
		return 40, 75, "middle-aged to older (40-75, the game's TOURIST_MID_OLD group)", true
	case "TOURIST_YOUNG":
		return 18, 30, "young adult (18-30, the game's TOURIST_YOUNG group)", true
	case "OLD_MONEY":
		return 40, 80, "40-80 (the game's OLD_MONEY group)", true
	}
	return 0, 0, "", false
}

// clampAge: an age inside the model's band (a seeded one when the given age is out of it or unknown).
func clampAge(n NPC, age int) int {
	lo, hi, _, ok := ageBand(n)
	if !ok {
		return age
	}
	if age >= lo && age <= hi {
		return age
	}
	if age > 0 && age < lo && lo-age <= 2 {
		return lo
	}
	if age > hi && age-hi <= 2 {
		return hi
	}
	return lo + int(seeded(n.Key, "age")%uint32(hi-lo+1))
}

var (
	occLow  = []string{"works retail", "fast-food cashier", "line cook", "drives for a rideshare app", "hotel housekeeper", "warehouse picker", "construction laborer", "security guard", "dishwasher", "between jobs", "car wash attendant", "landscaping crew"}
	occMid  = []string{"office worker", "nurse", "schoolteacher", "electrician", "store manager", "real estate agent", "insurance adjuster", "dental hygienist", "paralegal", "HVAC technician", "accountant", "IT support tech", "pharmacy tech", "bank teller"}
	occHigh = []string{"corporate lawyer", "surgeon", "investment banker", "real estate developer", "owns a few businesses", "marketing director", "plastic surgeon", "yacht broker", "tech founder", "private wealth manager"}
)

// modelOccupation: a job that fits the model ("" = the model says nothing useful).
func modelOccupation(n NPC) string {
	pp := parseModelName(n.ModelName)
	st := strings.ToLower(pp.Style)
	r := seeded(n.Key, "occ")
	pick := func(l []string) string { return l[r%uint32(len(l))] }
	switch {
	case strings.Contains(st, "snowbird"):
		return "retired, wintering in Vice City"
	case strings.Contains(st, "tourist"):
		return "tourist on vacation"
	case strings.Contains(st, "vagrant"), strings.Contains(st, "homeless"), strings.Contains(st, "unstable"), strings.Contains(st, "tweaker"):
		return "homeless"
	case strings.Contains(st, "retiree"):
		return "retired"
	case strings.Contains(st, "corporate"), strings.Contains(st, "bigshot"):
		if pp.Wealth == "high" {
			return pick(occHigh)
		}
		return pick([]string{"office worker", "accountant", "sales rep", "HR coordinator", "account manager"})
	case strings.Contains(st, "sugardaddy"), strings.Contains(st, "wealthy"), strings.Contains(st, "yacht"):
		return pick(occHigh)
	}
	if pp.Age == "older" && r%3 == 0 {
		return "retired"
	}
	if pp.Age == "young" && r%4 == 0 && pp.Wealth != "high" {
		return "college student"
	}
	switch pp.Wealth {
	case "low":
		return pick(occLow)
	case "mid":
		return pick(occMid)
	case "high":
		return pick(occHigh)
	}
	return ""
}

// fitToModel: once the model is known, age and the guessed job follow it (written bios are left alone,
// apart from the age).
func fitToModel(n *NPC) {
	if n.ModelName == "" && n.Group == "" {
		return
	}
	if a := clampAge(*n, n.Age); a > 0 {
		n.Age = a
	}
	if enforceModelJob(n) { // (2.0.25) the model's own job, always
		return
	}
	if modelJob(n.ModelName) != "" {
		return
	}
	if n.Bio == nil && n.Quick == nil && !n.OccFitted {
		if o := modelOccupation(*n); o != "" {
			n.Occupation = o
		}
		n.OccFitted = true
	}
}

// modelTruth: the lines every generator gets, saying what the game made this person. It outranks guesses.
func modelTruth(n NPC) string {
	var b []string
	if n.GameName != "" {
		b = append(b, "The game names them: "+n.GameName+". That is their real name; don't give them another.")
	}
	if at := archetypeTruth(n); at != "" {
		b = append(b, at) // (2.0.14) gang members, addicts, street people: traits to match
	}
	if n.PedType != "" {
		b = append(b, "What the game made them (its ped model; this outranks everything else): "+n.PedType)
	}
	if j := modelJob(n.ModelName); j != "" {
		b = append(b, "Their job, fixed by the game's model: "+j+". This IS their occupation: write it exactly so and never give them a different job.")
	}
	if _, _, l, ok := ageBand(n); ok {
		b = append(b, fmt.Sprintf("Age band from the model: %s. Their age must be inside it.", l))
	}
	if pp := parseModelName(n.ModelName); pp.Wealth != "" {
		b = append(b, "Money from the model: "+wealthBand(pp.Wealth))
	}
	switch visitorKind(n) {
	case "tourist", "international":
		b = append(b, "They're a tourist: from out of town, staying at a hotel.")
	case "snowbird":
		b = append(b, "They're a snowbird: a retiree from up north, here for the winter.")
	}
	return strings.Join(b, "\n")
}
