package main

import (
	"math"
	"strings"
)

// First names by background (1.21): three times the old list, in groups so a name fits the person's likely
// background (picked from the district and the game's group; the quick bio can still swap it for a better fit
// before they've said anything). The old last-name list is in here too: those work as first names.

var firstNames = map[string][2][]string{ // background -> {male, female}
	"black": {
		{"Darnell", "Tyrell", "Andre", "Jamal", "DeShawn", "Marcus", "Terrence", "Malik", "Reggie", "Dwayne", "Lamar", "Cedric", "Jerome", "Darius", "Tremaine", "Keon", "Rashad", "Quentin", "Devonte", "Isaiah", "Jaylen", "Kareem", "Otis", "Curtis", "Shawn", "Maurice", "Booker", "Washington", "Coleman", "Carter", "Brooks", "Johnson"},
		{"Keisha", "Tasha", "Monique", "Destiny", "Jasmine", "Aaliyah", "Shanice", "Tamika", "Imani", "Latoya", "Ebony", "Kiara", "Nia", "Precious", "Shante", "Tiana", "Dominique", "Raven", "Janae", "Deja", "Ayesha", "Yolanda", "Kenya", "Brianna", "Chantel", "Essence", "Gloria", "Price", "Hayes", "Sutton"},
	},
	"white": {
		{"Billy", "Travis", "Cody", "Wade", "Dale", "Kevin", "Derek", "Brandon", "Jimmy", "Eddie", "Frankie", "Tony", "Ray", "Danny", "Chad", "Kyle", "Bobby", "Randy", "Tanner", "Hunter", "Garrett", "Logan", "Connor", "Dustin", "Brent", "Todd", "Scott", "Baker", "Miller", "Fletcher", "Tucker", "Boone", "Pruitt", "Moore"},
		{"Brittany", "Tammy", "Amber", "Crystal", "Becky", "Mandy", "Dana", "Shelby", "Debbie", "Kayla", "Jen", "Trish", "Wanda", "Lisa", "Ashley", "Courtney", "Heather", "Megan", "Kelsey", "Taylor", "Madison", "Brooke", "Kristen", "Stacy", "Lindsey", "Carly", "Jessica", "Holly", "Molly", "Harper"},
	},
	"latino": {
		{"Luis", "Carlos", "Hector", "Miguel", "Javier", "Rico", "Victor", "Manny", "Omar", "Junior", "Alejandro", "Diego", "Jorge", "Rafael", "Ernesto", "Pedro", "Raul", "Andres", "Julio", "Fernando", "Ramon", "Esteban", "Yandel", "Osvaldo", "Reinaldo", "Yoel", "Alvarez", "Reyes", "Delgado", "Hernandez", "Castillo", "Santos", "Diaz", "Morales", "Vargas", "Rivera", "Mendez", "Gomez", "Pena", "Cruz", "Ortiz"},
		{"Maria", "Rosa", "Carmen", "Lucia", "Elena", "Marisol", "Sofia", "Yesenia", "Daniela", "Gabriela", "Valentina", "Ximena", "Adriana", "Lourdes", "Yamilet", "Dayana", "Mariela", "Isabel", "Paola", "Leticia", "Beatriz", "Yaneisy", "Camila", "Graciela", "Ana", "Milagros", "Esperanza", "Nayeli", "Vanessa", "Liliana"},
	},
	"caribbean": {
		{"Jean", "Pierre", "Wesner", "Ricardo", "Dwight", "Delroy", "Winston", "Desmond", "Fritz", "Jacques", "Kemar", "Damian", "Leroy", "Marlon", "Junior", "Stanley", "Clive", "Errol"},
		{"Marie", "Nadège", "Fabienne", "Guerline", "Shanelle", "Kerline", "Natasha", "Simone", "Claudette", "Monica", "Sherene", "Tanisha", "Paulette", "Roseline", "Yvette", "Jasmine"},
	},
	"asian": {
		{"Kevin", "Brian", "Jason", "Minh", "Tuan", "Hiro", "Kenji", "Jun", "Wei", "Hao", "Ravi", "Arjun", "Sanjay", "Vikram", "Jin", "Daniel", "Dennis", "Andrew", "Tommy", "Raj"},
		{"Mei", "Linh", "Thao", "Yuki", "Hana", "Priya", "Anjali", "Jia", "Mai", "Kim", "Grace", "Jenny", "Michelle", "Christine", "Sunny", "Lily", "Nina", "Ivy"},
	},
}

// backgroundMix: how likely each background is in a place (Vice City is mostly Latino, then white and Black).
func backgroundMix(district, group string) map[string]float64 {
	d := strings.ToLower(district)
	g := strings.ToUpper(group)
	m := map[string]float64{"latino": 0.42, "white": 0.24, "black": 0.2, "caribbean": 0.07, "asian": 0.07}
	switch {
	case strings.Contains(d, "little cuba"):
		m = map[string]float64{"latino": 0.8, "white": 0.06, "black": 0.08, "caribbean": 0.04, "asian": 0.02}
	case strings.Contains(d, "la perle"):
		m = map[string]float64{"caribbean": 0.55, "black": 0.25, "latino": 0.15, "white": 0.03, "asian": 0.02}
	case strings.Contains(d, "rockridge") || strings.Contains(d, "southside") || strings.Contains(d, "salton"):
		m = map[string]float64{"black": 0.6, "latino": 0.25, "caribbean": 0.08, "white": 0.05, "asian": 0.02}
	case strings.Contains(d, "county") || strings.Contains(d, "ambrosia") || strings.Contains(d, "hamlet") || strings.Contains(d, "port gellhorn") || strings.Contains(d, "key"):
		m = map[string]float64{"white": 0.65, "black": 0.12, "latino": 0.18, "asian": 0.03, "caribbean": 0.02}
	case strings.Contains(d, "tequesta") || strings.Contains(d, "bayside") || strings.Contains(d, "decor"):
		m = map[string]float64{"white": 0.38, "latino": 0.32, "asian": 0.15, "black": 0.12, "caribbean": 0.03}
	}
	switch {
	case strings.Contains(g, "TOURIST"):
		m = map[string]float64{"white": 0.5, "latino": 0.2, "asian": 0.15, "black": 0.13, "caribbean": 0.02}
	case strings.Contains(g, "REDNECK") || strings.Contains(g, "RURAL"):
		m = map[string]float64{"white": 0.85, "latino": 0.08, "black": 0.07}
	}
	return m
}

// pickFirstName: a first name for a new person, seeded (the same person gets the same name).
func pickFirstName(r uint32, male bool, x, y float64, group string) string {
	district := ""
	if l := nearestPlaces(x, y, 1, nil); len(l) > 0 && math.Hypot(l[0].X-x, l[0].Y-y) < 2500 {
		district = l[0].District + " " + l[0].Area
	}
	mix := backgroundMix(district, group)
	roll := float64(r%10000) / 10000
	bg := "latino"
	acc := 0.0
	for _, k := range []string{"latino", "white", "black", "caribbean", "asian"} {
		acc += mix[k]
		if roll < acc {
			bg = k
			break
		}
	}
	lists := firstNames[bg]
	l := lists[0]
	if !male {
		l = lists[1]
	}
	return l[(r>>14)%uint32(len(l))]
}

func firstNameCount() (m, f int) {
	for _, v := range firstNames {
		m += len(v[0])
		f += len(v[1])
	}
	return
}
