package main

import "strings"

// Sexual undertones (2.0.80). GTA's Vice City is a horny, provocative place: women carry sexual undertones in
// how they talk (by age: young women teasing and provocative, grown women frank and knowing, older women dry
// and seasoned), hookups, sex stories and who's-sleeping-with-who gossip are everyday talk among the people
// whose world it is (nightlife, party people, young adults), and men brag and gossip about it too. Adults only:
// nobody under 18 (or of unknown age that reads as a minor) gets any of it. Traits still steer it: someone
// chaste and restrained keeps it to the odd remark; a sexual, flirtatious person leans all the way in.

var nightlifeWords = []string{"bartender", "bar ", "club", "dancer", "stripper", "exotic", "promoter", "model", "influencer",
	"bottle", "hostess", "waitress", "server", "dj", "escort", "cam", "onlyfans", "party", "lounge", "nightlife", "bouncer", "tattoo", "massage"}

func nightlifeType(n NPC) bool {
	occ := strings.ToLower(n.Occupation + " " + n.PedType + " " + n.Group)
	if n.Quick != nil {
		occ += " " + strings.ToLower(n.Quick.Occupation)
	}
	for _, w := range nightlifeWords {
		if strings.Contains(occ, w) {
			return true
		}
	}
	return traitsOf(n)["party_loving"] >= 40
}

// sexualNote: one or two lines for the person's profile ("" for anyone not an adult, and police on duty get the
// mildest version).
func sexualNote(n NPC) string {
	age := ageOf(n)
	if age > 0 && age < 18 {
		return ""
	}
	if age == 0 {
		age = 30
	}
	t := traitsOf(n)
	heat := t["sexual"] + t["flirtatious"] + t["perverted"]/2 // about -125..125
	mild := heat < -40 || n.Police
	night := nightlifeType(n)
	var b strings.Builder
	if !n.Male {
		switch {
		case mild:
			b.WriteString("Under it all you're a woman in Vice City: the odd suggestive remark or knowing look, and you love juicy gossip about who's hooking up with who, even if you don't flirt much yourself.")
		case age < 35:
			b.WriteString("Sexual undertones run through how you talk: teasing, innuendo, double meanings, checking people out and saying so, provocative comments and flirting to get what you want; you know the effect you have and you use it.")
		case age < 50:
			b.WriteString("You're grown and frank about sex: double meanings, a knowing look, a dirty joke, a story about a man (or woman), an ex or a wild night when it fits; you flirt on your own terms and it's confident, not cute.")
		default:
			b.WriteString("You're seasoned and unshockable about sex: dry, knowing innuendo and now and then a startlingly frank remark or a story from your wild years; you don't play coy.")
		}
	} else {
		switch {
		case mild:
		case age < 35:
			b.WriteString("Women, hookups and who's sleeping with who are on your mind a lot: you flirt, brag and gossip about it.")
		case age < 50:
			b.WriteString("You've got stories (an ex, a fling, a night that went sideways) and a dirty joke or two, and you still notice a good-looking woman.")
		}
	}
	if night && !mild {
		b.WriteString(" In your world hookups, sex stories, who's sleeping with who and who's cheating are everyday talk: bring them up and gossip freely.")
	} else if !mild && heat > 40 {
		b.WriteString(" Hookups and sex stories are normal things for you to bring up.")
	}
	return strings.TrimSpace(b.String())
}
