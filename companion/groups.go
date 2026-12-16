package main

import (
	"fmt"
	"strings"
)

// Relationship groups. GTA VI keeps GTA V's group names: joaat("COP") = 0xA49E591C and joaat("PLAYER") =
// 0x6F0783F5 are exactly what Kerosene read from police and player peds in game (research/bodyguards).
const groupCOP = 0xA49E591C

var groupNames = []string{"PLAYER", "CIVMALE", "CIVFEMALE", "COP", "SECURITY_GUARD", "PRIVATE_SECURITY", "FIREMAN", "MEDIC",
	"ARMY", "PRISONER", "DEALER", "HATES_PLAYER", "NO_RELATIONSHIP", "SPECIAL", "AGGRESSIVE_INVESTIGATE",
	"GANG_1", "GANG_2", "GANG_9", "GANG_10", "AMBIENT_GANG_LOST", "AMBIENT_GANG_MEXICAN", "AMBIENT_GANG_FAMILY",
	"AMBIENT_GANG_BALLAS", "AMBIENT_GANG_MARABUNTE", "AMBIENT_GANG_CULT", "AMBIENT_GANG_SALVA", "AMBIENT_GANG_WEICHENG",
	"AMBIENT_GANG_HILLBILLY", "MISSION2", "MISSION3", "MISSION4", "MISSION5", "MISSION6", "MISSION7", "MISSION8",
	"WILD_ANIMAL", "DOMESTIC_ANIMAL", "GUARD_DOG", "SHARK", "COUGAR", "DEER", "HEN", "CAT"}

var groupByHash = func() map[uint32]string {
	m := map[uint32]string{}
	for _, n := range groupNames {
		m[joaat(n)] = n
	}
	for _, n := range viGroups { // GTA VI's own groups (gamedata_vi.go)
		m[joaat(n)] = n
	}
	return m
}()

// viGroupMeaning: what GTA VI's relationship groups say about a ped (from the game's Relationships data).
var viGroupMeaning = map[string]string{
	"CIV": "an ordinary civilian", "COP": "police (VCPD)", "REL_PLAYER_COP": "police", "MILITARY": "military",
	"CRIMINAL": "a criminal", "CRIMINAL_PLAYER_ENEMY": "a criminal who's against the player",
	"REL_GANG": "gang member", "REL_GANG_KOLT_AND_ASSOCIATES": "gang member (Kolt & Associates)", "REL_GANG_FAP": "gang member (FAP)",
	"REL_GANG_KINGFISHERS": "gang member (the Kingfishers)", "REL_GANG_M7": "gang member (M7)", "REL_GANG_CASHCITY": "gang member (Cash City)",
	"REL_GANG_LA_POLILLA_NEGRA": "gang member (La Polilla Negra)", "REL_GANG_GUARDIA": "gang member (Guardia)",
	"REL_GANG_GRAVELLIS": "gang member (the Gravellis)", "REL_GANG_RUSSIANMAFIA": "Russian mafia", "REL_GANG_PTT": "gang member (PTT)",
	"REL_GANG_FINAL_CHAPTER": "gang member (Final Chapter)", "REL_GANG_3AM_CLUB": "gang member (3AM Club)", "REL_GANG_SAN_4_SAN": "gang member (San 4 San)",
	"REL_PILL_GANG": "pill-pushing crew", "REL_BILL_MAFIA": "mafia", "REL_GUARD": "security guard", "REL_SERVICE": "service staff: works at a shop, bar, restaurant, hotel or station here",
	"REL_BOUNCER": "bouncer", "REL_BOATING": "boat people: marina, charters, fishing", "REL_CONSTRUCTION": "construction worker",
	"TOURIST": "a tourist", "TOURIST_MID_OLD": "a middle-aged or older tourist", "TOURIST_YOUNG": "a young tourist (spring-break type)",
	"CITY_URBAN": "a city person, urban and street-smart", "GEN_POP": "an ordinary local", "BODY_BUILDER": "a gym rat, a bodybuilder",
	"VICECITY_LOCALS": "a Vice City local, born and raised", "OLDER_POP": "an older local", "SHABBY_HOMELESS": "homeless, living rough",
	"TWEAKERS": "a tweaker (meth)", "JUNKIES": "a junkie", "RURAL": "a rural, small-town person", "REDNECKS": "a redneck",
	"OLD_MONEY": "old money: wealthy, established", "NEW_MONEY": "new money: flashy, recently rich", "SNOBBY_FASHIONABLE": "snobby and fashionable",
	"REL_PED_BRAWLERS": "a brawler, up for a fight", "REL_HATE_ALL_PEDS": "hostile to everyone", "REL_HATE_ALL_PEDS_BUT_PLAYER": "hostile to everyone but the player",
	"REL_PLAYER_ALLY": "on the player's side", "REL_COMPANION_GROUP": "the player's companion", "REL_PLAYER_LIKE": "friendly to the player",
	"REL_PLAYER_DISLIKE": "doesn't like the player", "REL_PLAYER_ENEMY": "the player's enemy",
}

func groupName(h uint32) string {
	if h == 0 {
		return ""
	}
	if n, ok := groupByHash[h]; ok {
		return n
	}
	return fmt.Sprintf("0x%08X", h)
}

// groupText: how an NPC's group reads in a prompt.
func groupText(g string) string {
	if m, ok := viGroupMeaning[g]; ok {
		return m
	}
	switch {
	case g == "COP":
		return "police (VCPD)"
	case g == "SECURITY_GUARD" || g == "PRIVATE_SECURITY":
		return "security guard"
	case g == "ARMY":
		return "military"
	case strings.Contains(g, "GANG"):
		return "gang member"
	case g == "DEALER":
		return "drug dealer"
	case g == "MEDIC":
		return "paramedic"
	case g == "FIREMAN":
		return "firefighter"
	case g == "PLAYER":
		return "on the player's side"
	}
	return ""
}

// isCopGroup: COP or the game's REL_PLAYER_COP.
func isCopGroup(g int64) bool {
	return uint32(g) == groupCOP || uint32(g) == joaat("REL_PLAYER_COP")
}
