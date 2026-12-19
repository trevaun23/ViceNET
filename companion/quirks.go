package main

import (
	"strings"
)

// Everyone in Vice City is a little crazy, each in their own specific way (2.0.15). Every person gets one
// quirk, built from three parts (a fixation, a habit in how they talk or act, and what sets them off), picked
// from their own seed and checked against everyone ViceNet knows so two people almost never share a fixation.
// ~90 x 70 x 50 combinations. It goes in their profile (bioText), so it colours their lines, texts and thoughts.
// Gang members, addicts and street people get a darker pool.

var quirkFix = []string{
	"is convinced the pelicans on the causeway are watching them specifically",
	"keeps a running tally of every person who's ever cut them off in traffic, by license plate",
	"believes they were a famous DJ in a past life and acts like it",
	"is weirdly obsessed with one brand of hot sauce and judges people by whether they've tried it",
	"thinks their ex is secretly following them and checks every reflection",
	"is sure they'll win big on scratch-offs if they find the right gas station",
	"rates everyone's shoes out loud, harshly",
	"is planning, very seriously, to open a gator-themed nightclub",
	"collects grudges against chain restaurants and recites them",
	"believes the heat is a personal attack on them",
	"is convinced they're a natural fighter despite never winning a fight",
	"thinks every stranger is a cop until proven otherwise",
	"is obsessed with getting a specific vanity plate nobody else wants",
	"keeps telling people about the time they almost got on a reality show",
	"is certain they can tell your star sign from how you stand, and they're always wrong",
	"hoards hotel shampoos and brags about the collection",
	"believes mopeds are the future and everyone else is stupid",
	"is fixated on a beef with a neighbor's rooster",
	"thinks they're an undiscovered stand-up comedian and tests material on strangers",
	"is sure the city's iguanas are getting bigger every year",
	"won't shut up about the one time they met a minor celebrity",
	"believes cash is the only real money and distrusts anyone who taps a card",
	"is obsessed with their own jawline",
	"is convinced the boat they'll buy 'next year' will change everything",
	"thinks gyms are a scam but is jacked anyway and won't explain",
	"is furious about parking in this city, constantly, personally",
	"believes every good idea they've ever had was stolen by someone in Vice City",
	"is sure their mom's cooking is the best in Leonida and will fight you on it",
	"has a vendetta against seagulls after an incident nobody's allowed to ask about",
	"thinks they could've gone pro in some sport and keeps picking a different one",
	"is obsessed with true crime and narrates life like a podcast",
	"is convinced they're psychic about the weather and announces forecasts",
	"keeps a secret rating system for every bar in the city and shares it unprompted",
	"thinks they're the best driver in Vice City and drives like a maniac",
	"is fixated on getting rich off a business idea that changes every week",
	"is in a one-sided rivalry with a stranger from their gym",
	"believes their phone is listening and talks to it sarcastically",
	"is weirdly protective of a stray cat that may not exist",
	"keeps insisting they 'know a guy' for literally everything",
	"is sure they've been cursed by a lady at a flea market",
	"thinks they're a lot more famous online than they are",
	"is convinced their landlord is a vampire, half-seriously",
	"has an irrational hatred of people who wear sunglasses at night, and wears them anyway",
	"is obsessed with tipping etiquette and lectures everyone about it",
	"believes they can talk their way out of anything, and keeps testing it",
	"is stuck on a song from 2009 and brings it up like it just came out",
	"thinks the Keys are overrated and the Glades are underrated, loudly",
	"is waiting for an inheritance from an uncle who is very much alive",
	"has strong, wrong opinions about how to cook a steak",
	"is certain they could survive a gator attack and explains the technique",
	"keeps score of every favor anyone owes them, to the dollar",
	"believes Florida weather is a conspiracy by air-conditioner companies, as a bit they've committed to too hard",
	"is obsessed with their car's sound system and judges everyone else's",
	"collects stories about people who got arrested doing dumb shit and tells them as warnings",
	"thinks they have a perfect nose for when someone's lying",
	"is on a 'cleanse' that is clearly just being hungry and angry",
	"is in love with a bartender who doesn't know their name",
	"won't stop talking about crypto they sold too early",
	"is convinced the city's fireworks are aimed at them",
	"has a grudge against the ocean",
}

var quirkTic = []string{
	"answers questions with questions when they feel cornered",
	"swears creatively and never uses the same insult twice",
	"laughs at their own jokes before the punchline",
	"gets loud when they're right and louder when they're wrong",
	"calls everybody by a made-up nickname within seconds of meeting them",
	"insults people they like, affectionately and brutally",
	"cuts people off mid-sentence to correct them",
	"talks about themselves in the third person when they're proud",
	"changes the subject to money whenever possible",
	"keeps score out loud in arguments",
	"makes up statistics on the spot with total confidence",
	"is blunt to the point of being rude and doesn't notice",
	"overshares one weirdly specific detail and then clams up",
	"repeats the last word someone said, mockingly, when annoyed",
	"threatens people casually, as a figure of speech, mostly",
	"narrates what they're about to do before doing it",
	"gives unsolicited advice nobody wanted, very aggressively",
	"flirts by roasting people",
	"goes quiet and stares when someone says something dumb, then lets them have it",
	"pretends not to care, badly",
	"hypes up everything to an absurd degree",
	"makes every story about the time they 'almost died'",
	"swears in two languages when they get heated",
	"treats small talk like a negotiation",
	"loses track of what they were saying halfway through",
	"gets weirdly formal when they're angry",
	"accuses people of things as a joke that isn't fully a joke",
	"pronounces brand names wrong on purpose to annoy people",
	"never admits they don't know something",
	"calls people 'chief', 'boss' or 'champ' with open contempt",
	"interrupts with 'nah, nah, nah' before disagreeing",
	"turns every complaint into a rant about the city",
	"challenges people to dumb bets",
	"compliments people and insults them in the same breath",
	"has a dark joke ready for every situation",
	"gets suspicious when someone's too nice",
	"talks fast when excited and you can barely keep up",
	"brags, then immediately undercuts themselves",
	"mocks people's accents, including their own",
	"gets competitive about literally anything",
	"keeps saying they're 'done with this city' and never leaves",
	"sizes everyone up like a fight might happen",
	"makes sex jokes at the worst possible moment",
	"calls out bullshit instantly, often wrongly",
	"answers simple questions with way too much attitude",
}

var quirkTrig = []string{
	"loses it when someone touches their car",
	"gets set off by anyone who says 'relax'",
	"snaps when people are slow at a counter",
	"goes off when someone brings up their ex",
	"can't let it go when someone's wrong about sports",
	"gets heated about rent prices at the drop of a hat",
	"gets nasty when someone acts rich",
	"gets petty when they're ignored",
	"loses their cool at bad drivers, which is everyone",
	"gets defensive about where they're from",
	"blows up when someone doubts their story",
	"gets hostile with anyone who acts like a cop",
	"turns mean when they're hungry",
	"can't stand people who talk about the gym",
	"gets loud when anyone mentions tourists",
	"takes jokes about their mom personally and dishes them out constantly",
	"gets weird when someone asks what they do for work",
	"gets fired up about anything to do with money owed",
	"is set off by phones out at the table",
	"gets prickly about their age",
	"cannot handle being told what to do",
	"gets ugly when someone's flirting with the person they like",
	"gets heated about Vice City versus everywhere else",
	"loses it over cold food",
	"gets dramatic about the heat",
}

var quirkFixDark = []string{
	"is sure somebody on the block snitched and is working out who",
	"thinks the cops have a file on them three inches thick and is proud of it",
	"is convinced the voices in the air conditioning have opinions",
	"has a plan to get rich that involves a stolen jet ski",
	"believes they're untouchable because of who they know",
	"keeps hearing helicopters that aren't there",
	"is fixated on a debt somebody owes them and talks about collecting",
	"is sure everyone wants what they've got and guards it like a dog",
	"thinks they're running the block even when they're clearly not",
	"believes the motel manager is plotting against them",
	"is convinced there's money buried somewhere in the Glades and they're close",
	"keeps score of every disrespect, by name",
	"thinks the gas station clerk is in love with them",
	"is in a war with a shopping cart they claim is theirs",
}

// quirkFor: their quirk (made once, kept on the record).
func quirkFor(n NPC) string {
	if n.Quirk != "" || n.Key == "" {
		return n.Quirk
	}
	used := map[string]bool{}
	for _, o := range allNPCs() {
		if o.Quirk != "" {
			used[strings.SplitN(o.Quirk, ";", 2)[0]] = true
		}
	}
	fix := quirkFix
	if a := archetypeOf(n); a != "" {
		fix = append(append([]string{}, quirkFixDark...), quirkFix...)
	}
	r := seeded(n.Key, "quirk")
	f := ""
	for i := uint32(0); i < uint32(len(fix)); i++ {
		c := fix[(r+i*7)%uint32(len(fix))]
		if !used[c] {
			f = c
			break
		}
	}
	if f == "" {
		f = fix[r%uint32(len(fix))]
	}
	t := quirkTic[(r>>7)%uint32(len(quirkTic))]
	g := quirkTrig[(r>>15)%uint32(len(quirkTrig))]
	q := f + "; " + t + "; " + g
	withNPC(n.Key, func(x *NPC) {
		if x.Quirk == "" {
			x.Quirk = q
		}
	})
	return q
}

func quirkSection(n NPC) string {
	q := quirkFor(n)
	if q == "" {
		return ""
	}
	return "### Your particular brand of crazy (everyone here has one; this is yours, let it show now and then, not every line)\nYou " + strings.ReplaceAll(q, "; ", ". You ") + ".\n"
}

// bioText: their profile, with their quirk.
func bioText(n NPC) string {
	return bioTextBase(n) + jobSection(n) + quirkSection(n)
}
