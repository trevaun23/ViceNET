package main

// (2.2.51) Whether a first name is a man's or a woman's, so a name said in text (a plan, a friend being called, a
// mission's new person) never lands on a ped of the other sex: the business visitor who said "I'm Carla" was
// spawned as a man, Errol. From ViceNet's own name lists plus common names; unknown or used for both: not known.

import (
	"strings"
	"sync"
)

var extraMale = strings.Fields(`James John Robert Michael William David Richard Joseph Thomas Charles Christopher Daniel Matthew Anthony Mark
Donald Steven Paul Andrew Joshua Kenneth Kevin Brian George Timothy Ronald Edward Jason Jeffrey Ryan Jacob Gary Nicholas Eric
Jonathan Stephen Larry Justin Scott Brandon Benjamin Samuel Gregory Alexander Frank Patrick Raymond Jack Dennis Jerry Tyler
Aaron Jose Adam Nathan Henry Douglas Zachary Peter Kyle Ethan Walter Noah Jeremy Christian Keith Roger Terry Gerald Harold
Sean Austin Carl Arthur Lawrence Dylan Jesse Jordan Bryan Billy Joe Bruce Gabriel Logan Albert Willie Alan Juan Wayne Elijah
Randy Roy Vincent Ralph Eugene Russell Bobby Mason Philip Louis Antonio Manuel Rafael Rafi Sergio Mario Ricardo Eduardo Roberto
Francisco Enrique Pablo Ignacio Mateo Santiago Emilio Hugo Ivan Tito Nico Marco Lorenzo Dante Malcolm Tyrone Leon Rocco Vito
Sal Salvatore Frankie Tony Vinny Gus Max Leo Felix Oscar Ruben Armando Alberto Gustavo Rodrigo Cesar Arturo Ernesto Benny Lenny
Errol Clive Desmond Neville Errol Everton Winston Dwayne Trevor Marvin Calvin Kelvin Melvin Earl Otis Floyd Lloyd Rufus Moses`)

var extraFemale = strings.Fields(`Mary Patricia Jennifer Linda Elizabeth Barbara Susan Jessica Sarah Karen Nancy Lisa Betty Margaret Sandra Ashley
Kimberly Emily Donna Michelle Dorothy Carol Amanda Melissa Deborah Stephanie Rebecca Sharon Laura Cynthia Kathleen Amy Shirley
Angela Helen Anna Brenda Pamela Nicole Emma Samantha Katherine Christine Debra Rachel Catherine Carolyn Janet Ruth Maria Heather
Diane Virginia Julie Joyce Victoria Olivia Kelly Christina Lauren Joan Evelyn Judith Megan Cheryl Andrea Hannah Martha Jacqueline
Frances Gloria Ann Teresa Kathryn Sara Janice Jean Alice Madison Doris Abigail Julia Judy Grace Denise Amber Marilyn Beverly
Danielle Theresa Sophia Marie Diana Brittany Natalie Isabella Charlotte Rose Alexis Kayla Carla Carlota Marta Martina Lorena
Alicia Silvia Sylvia Veronica Monica Raquel Pilar Inez Ines Juana Rosario Consuelo Dolores Luz Gisela Noemi Yolanda Mercedes
Alejandra Fernanda Renata Regina Bianca Gina Tina Nina Lola Vanesa Vanessa Kiki Tanya Tasha Keisha Shaniqua Latisha Tamara
Whitney Brandi Candace Crystal Destiny Jade Jada Kendra Kenya Kim Krystal Lakisha Shonda Tonya Trina Vicky Wendy Yvonne Zoe`)

var (
	nameSexIdx  map[string]int // lower first name -> 1 man, 2 woman, 3 both
	nameSexOnce sync.Once
)

func nameSex(first string) (male, known bool) {
	nameSexOnce.Do(func() {
		idx := map[string]int{}
		add := func(n string, v int) { k := strings.ToLower(n); idx[k] |= v }
		for _, pair := range firstNames {
			for _, n := range pair[0] {
				add(n, 1)
			}
			for _, n := range pair[1] {
				add(n, 2)
			}
		}
		for _, n := range extraMale {
			add(n, 1)
		}
		for _, n := range extraFemale {
			add(n, 2)
		}
		nameSexIdx = idx
	})
	f := strings.ToLower(strings.Trim(strings.Fields(first + " x")[0], `"'.,!?`))
	switch nameSexIdx[f] {
	case 1:
		return true, true
	case 2:
		return false, true
	}
	return false, false
}

// nameFitsSex: a name that's known to be the other sex's doesn't go on this person.
func nameFitsSex(first string, male bool) bool {
	m, known := nameSex(first)
	return !known || m == male
}
