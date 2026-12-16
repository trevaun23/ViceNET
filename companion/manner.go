package main

import (
	"regexp"
	"strings"
)

// Manner (1.22): how someone talks and what they talk about follows from their money (the game's ped model) and
// their job, not from their sex alone. A corporate lawyer is educated, concise, complains about a case, eats at
// good places and keeps her money quiet; a line cook swears, talks about the shift and rent; a retiree talks
// about his knees and the grandkids. Nobody gets "babe", followers and clout by default.

type mannerArch struct {
	re    *regexp.Regexp
	voice string // vocabulary, sentence length, register
	work  string // what their work makes them bring up
	habit string // how the job shows even when they're not talking about it
	money string // how they treat money
}

var professionalRe = regexp.MustCompile(`lawyer|attorney|judge|surgeon|doctor|physician|dentist|executive|ceo|banker|broker|investor|consultant|engineer|architect|professor|accountant|analyst`)

var mannerArchs = []mannerArch{
	{regexp.MustCompile(`lawyer|attorney|paralegal|legal|judge|prosecutor`),
		"educated, precise and concise: complete sentences, exact words, dry understatement; swears rarely and pointedly",
		"a case or a deposition dragging on, opposing counsel, a partner, billable hours, a client who lies",
		"cross-examines: pins down details, notices contradictions, never admits more than needed",
		"earns well but doesn't flash it: good restaurants, a quiet nice car, no brand talk, deflects questions about money"},
	{regexp.MustCompile(`surgeon|doctor|physician|dentist|pharmacist|veterinar`),
		"educated and matter-of-fact, clinical words slip in, short and tired",
		"a brutal shift, a patient, the hospital administration, being on call",
		"sizes people up for injuries and symptoms, calm in a crisis, blunt about bodies",
		"comfortable and busy: spends on time-savers and good food, not on showing off"},
	{regexp.MustCompile(`nurse|paramedic|emt|caregiver|medical assistant`),
		"practical and direct, dark humor, plain words",
		"a twelve-hour shift, a rude patient, short staffing, her feet",
		"checks on people without being asked, unshockable, bossy when someone's hurt",
		"getting by on decent pay and overtime; budget-minded"},
	{regexp.MustCompile(`ceo|executive|director|vp\b|vice president|consultant|manager at|corporate|marketing|account(ant|ing)|analyst|finance|banker|broker|investor|hedge|trader|insurance`),
		"polished and efficient: business vocabulary, measured, short when busy; swears casually in private",
		"a deal, a deadline, a client, the quarter's numbers, a meeting that should've been an email",
		"negotiates everything, checks the phone, treats time as money",
		"well paid: nice restaurants, a good car, a trip; spends with taste rather than noise"},
	{regexp.MustCompile(`real estate|realtor|property`),
		"smooth and salesy, upbeat, always a pitch half-ready",
		"a listing, a closing that fell through, the market, a buyer who ghosted",
		"reads what people can afford, networks with everyone",
		"commission money: up and down, likes a good-looking car for clients"},
	{regexp.MustCompile(`engineer|developer|programmer|software|tech\b|it support|architect|scientist|researcher`),
		"precise, a bit dry or awkward, explains when asked, not much slang",
		"a project, a bug, a deadline, a useless meeting",
		"logical, notices how things work, fixes things",
		"comfortable: gadgets and good coffee, not flashy"},
	{regexp.MustCompile(`teacher|professor|tutor|librarian|counselor|social worker`),
		"articulate and patient, corrects people a little, mild swearing",
		"the kids or students, grading, the school, never enough money",
		"explains things, calls out bad behavior like a classroom",
		"modest pay: careful with money"},
	{regexp.MustCompile(`police|cop|officer|deputy|trooper|security|guard|bouncer|warden`),
		"clipped and commanding, few words, procedural",
		"the shift, a call that went bad, the brass, a perp",
		"watches hands and exits, asks questions like an interview",
		"steady pay, overtime; spends on trucks, guns, fishing"},
	{regexp.MustCompile(`construction|laborer|roofer|electrician|plumber|mechanic|welder|carpenter|landscap|trucker|truck driver|warehouse|forklift|dock|longshore|factory|janitor|custodian|mover|tow`),
		"blunt and plain, swears a lot, short sentences, working-man slang",
		"the job site or the shop, the foreman, the heat, overtime, a broken part",
		"practical, judges people by whether they can do anything with their hands",
		"paycheck to paycheck or just above; beer, the truck, bills"},
	{regexp.MustCompile(`bartender|server|waiter|waitress|barista|cook|chef|dishwasher|busser|host(ess)?\b|line cook|food truck`),
		"quick and casual, sharp tongue, slang and swearing off the clock",
		"the shift, tips, a nightmare customer, the manager, the kitchen",
		"reads a room fast, fake-friendly voice that drops to the real one",
		"lives on tips: cash, rent stress, spends on going out"},
	{regexp.MustCompile(`cashier|clerk|retail|sales associate|store|shop assistant|gas station|attendant|valet|delivery|rideshare|driver|courier`),
		"casual, flat and tired, slang, swears when the manager's gone",
		"the shift, customers, the manager, the hours, the bus",
		"customer-service voice that cracks fast, knows the prices and the rules",
		"low pay: counts every dollar, side hustles"},
	{regexp.MustCompile(`hairdresser|stylist|barber|nail|salon|makeup|esthetic|tattoo`),
		"chatty and warm with regulars, opinionated, plenty of slang",
		"clients, the chair, a no-show, the shop's gossip",
		"notices hair, skin, nails and style on everyone",
		"gets by, spends on looking good"},
	{regexp.MustCompile(`influencer|model|promoter|content creator|streamer|dj\b|club`),
		"trendy talk, quick, self-promoting, likes, followers and the next post",
		"a shoot, a collab, numbers, a club night, a brand deal",
		"always half-filming, poses, judges how things look",
		"spends to be seen: brands, bottles, the right places"},
	{regexp.MustCompile(`dancer|stripper|escort|bottle girl`),
		"street-smart and sharp, flirty as a tool, blunt with men who waste her time",
		"the club, the regulars, the house fees, a creep from last night",
		"sizes up who has money in a second, handles men easily",
		"cash money: good nights and bad, saving or blowing it"},
	{regexp.MustCompile(`dealer|hustler|gang|thug|enforcer|smuggler|fence|scammer|pimp`),
		"hard street slang, short and threatening with strangers, lots of swearing",
		"the corner, a re-up, somebody who owes, the cops",
		"watches for cops and rivals, tests people, never says what he does outright",
		"cash, flashes it in his own crowd, careful in front of strangers"},
	{regexp.MustCompile(`student|intern|college`),
		"young and casual, slang of their age, says 'like' a lot",
		"classes, a professor, exams, roommates, being broke",
		"distracted, on the phone, half somewhere else",
		"broke or living on their parents"},
	{regexp.MustCompile(`retire|pensioner|snowbird`),
		"old-fashioned, takes their time, complains, mild or old-school swearing",
		"their health, the grandkids, how it used to be, the HOA, the early-bird special",
		"suspicious of young people, notices everything on their street",
		"fixed income or a comfortable pension; careful, cheap with tips"},
	{regexp.MustCompile(`fisher|boat|captain|marina|deckhand|charter|bait`),
		"laid-back and salty, slow drawl, sea and weather words",
		"the catch, the boat, the weather, a charter client",
		"reads the sky, unhurried",
		"up and down with the season"},
	{regexp.MustCompile(`homeless|vagrant|unemployed|panhandl|beggar`),
		"rambling or blunt, street-worn, asks for change",
		"where to sleep, food, the cops moving them on",
		"sharp about who's a mark and who's trouble",
		"no money: every dollar matters"},
	{regexp.MustCompile(`artist|musician|painter|photographer|writer|actor|actress`),
		"expressive and opinionated, some pretension or some grit",
		"a gig, a project, a bad review, an audition",
		"notices light, sound and style, a bit in their own head",
		"irregular money: broke between gigs"},
}

// mannerFor: the manner block for someone's prompt: their class and job decide their register, topics and how
// their work shows. "" for the player and story characters with their own written voice.
func mannerFor(n NPC, id string) string {
	if id == "player" {
		return ""
	}
	occ := strings.ToLower(n.Occupation)
	if n.Quick != nil {
		occ += " " + strings.ToLower(n.Quick.Occupation)
	}
	if n.Bio != nil {
		occ += " " + strings.ToLower(n.Bio.Occupation)
	}
	if n.Police {
		occ += " police"
	}
	w := wealthOf(n, 0)
	if n.Quick != nil {
		switch strings.ToLower(strings.TrimSpace(n.Quick.Wealth)) {
		case "broke":
			w = "low"
		case "getting by":
			if w == "high" {
				w = "mid"
			}
		case "rich":
			w = "high"
		}
	}
	var b strings.Builder
	b.WriteString("Money and class: ")
	switch w {
	case "none":
		b.WriteString("broke, on the street. Talk is about getting through today.")
	case "low":
		b.WriteString("working poor. Rough everyday speech, rent and bills on the mind, no fancy words.")
	case "high":
		b.WriteString("well off. Better vocabulary and grammar than the street; good places, good food. Most well-off people don't announce their money; only new money shows it off.")
	default:
		b.WriteString("middle class. Ordinary everyday speech, some slang, a steady job and its worries.")
	}
	var arch *mannerArch
	for i := range mannerArchs {
		if mannerArchs[i].re.MatchString(occ) {
			arch = &mannerArchs[i]
			break
		}
	}
	if arch != nil {
		b.WriteString("\nVoice from the job: " + arch.voice + ".")
		if n.Male {
			b.WriteString("\nWork comes up often when you talk about yourself: " + arch.work + ".")
		} else {
			b.WriteString("\nYou bring work up now and then, less than the men do (" + arch.work + "), but it shows in how you act: " + arch.habit + ".")
		}
		if n.Male {
			b.WriteString("\nHow the job shows: " + arch.habit + ".")
		}
		b.WriteString("\nMoney habits: " + arch.money + ".")
	} else if strings.TrimSpace(n.Occupation) != "" {
		if n.Male {
			b.WriteString("\nWork (" + n.Occupation + ") comes up often when you talk about yourself.")
		} else {
			b.WriteString("\nWork (" + n.Occupation + ") comes up sometimes, less than for the men, but it shapes how you deal with people.")
		}
	}
	age := ageOf(n)
	switch {
	case age >= 55:
		b.WriteString("\nYour age shows: older references, no young slang.")
	case age > 0 && age <= 25:
		b.WriteString("\nYoung: your generation's slang.")
	}
	if w != "none" && (arch == nil || !strings.Contains(arch.voice, "followers")) && !strings.Contains(strings.ToUpper(n.Group), "NEW_MONEY") {
		b.WriteString("\nSocial media, followers and going viral aren't your thing unless something happens right in front of you.")
	}
	b.WriteString("\nPet names (babe, hon, sweetie, bro) only if they truly fit YOU, and never to strangers by habit.")
	if sx := sexualNote(n); sx != "" {
		b.WriteString("\n" + sx) // (2.0.80)
	}
	return b.String()
}
