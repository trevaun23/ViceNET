package main

import (
	"strings"
	"testing"
	"time"
)

// (2.5.14) buttons that open more options end in "...", and the choice comes back as the page's own name
func TestMenuShownDots(t *testing.T) {
	all := func(string) bool { return true }
	top := strings.Join(menuShown(menuTop, menuPage(menuTop, true, false, all)), "|")
	if top != "Give Item|Give...|Take...|Orders...|Social..." {
		t.Fatalf("top: %s", top)
	}
	if got := strings.Join(menuShown(menuOrders, menuPage(menuOrders, true, false, all)), "|"); got != "Activities...|Vehicles...|Driving...|"+orderLabel[OrderComeBack]+"|Back" {
		t.Fatalf("orders: %s", got)
	}
	if got := menuShown(menuSocial, menuPage(menuSocial, true, false, all)); got[1] != "Animations..." || got[0] != menuHold {
		t.Fatalf("social: %v", got)
	}
	if got := menuShown(menuOthers, menuPage(menuOthers, true, false, all)); got[4] != "Anims..." || got[0] != menuItem {
		t.Fatalf("interact: %v", got)
	}
	for _, c := range [][3]string{
		{"", "Companion...", menuTop}, {"", "Interact...", menuOthers}, {"", "Revive...", aidPage},
		{menuTop, "Orders...", menuOrders}, {menuTop, "Give...", menuGives}, {menuTop, "Social...", menuSocial},
		{menuOrders, "Vehicles...", menuVehicles}, {menuOrders, "Activities...", menuActivities}, {menuSocial, "Animations...", menuAnimations},
		{menuTop, "Give Item", menuItem}, {menuOrders, "Back", menuBack},
	} {
		if got := menuUnshown(c[0], c[1]); got != c[2] {
			t.Fatalf("%s > %s read as %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// (2.5.14) Live Feed tags: the LLM role's own name, nothing made up; a line shown while its call still streams is tagged too
func TestFeedJobOnlyRoles(t *testing.T) {
	for role, want := range map[string]string{"default": "Dialogue", "dialogue": "Dialogue", "combat": "Combat", "gamemaster": "Game Master",
		"vision": "Vision", "IntelEngine": "IntelEngine", "tts": "", "stt": "", "narration": "", "": ""} {
		if got := jobLabel(role, "chat"); got != want {
			t.Errorf("%q: %q, want %q", role, got, want)
		}
	}
	id := reserveCallID("combat", "Imani Hamilton")
	l := feedLLMText("speech", "Imani Hamilton → Jason", "a line", map[string]any{"call": id})
	if l == nil || l.Job != "Combat" {
		t.Fatalf("streaming line: %+v", l)
	}
}

// (2.5.14) a story someone told is theirs in the two-person scene that follows
func TestGMOwnWordsNote(t *testing.T) {
	k := NPC{Name: "Kristy Olson", History: []Line{{Time: time.Now().Add(-30 * time.Second), Speaker: "Kristy Olson", Text: "One of them said, watch how many pushups I can do."},
		{Time: time.Now().Add(-20 * time.Minute), Speaker: "Kristy Olson", Text: "old line"}, {Time: time.Now(), Speaker: "Jason", Text: "yeah"}}}
	b := NPC{Name: "Benito"}
	n := gmOwnWordsNote(k, b)
	if !strings.Contains(n, "pushups") || strings.Contains(n, "old line") || strings.Contains(n, "yeah") || !strings.Contains(n, "nobody told it to them") || strings.Contains(n, "What Benito said") {
		t.Fatal(n)
	}
}

// (2.5.14) a workplace never goes against the occupation
func TestWorkFitsJob(t *testing.T) {
	old := places
	defer func() { places = old }()
	places = append(append([]Place(nil), old...), Place{Name: "Aleja's Test Cafe", Category: "Food & Drink", X: 91000, Y: 91000},
		Place{Name: "Test Auto Garage", Category: "Gas & Cars", X: 91100, Y: 91000})
	mech := NPC{Occupation: "mechanic"}
	if workFitsJob(mech, "Aleja's Test Cafe", 91000, 91000) {
		t.Fatal("a mechanic at a café")
	}
	if !workFitsJob(mech, "Test Auto Garage", 91100, 91000) {
		t.Fatal("a mechanic at a garage")
	}
	if !workFitsJob(NPC{Occupation: "barista"}, "Aleja's Test Cafe", 91000, 91000) {
		t.Fatal("a barista at a café")
	}
	if workFitsJob(NPC{Occupation: "bartender at Aleja's Test Cafe"}, "Test Auto Garage", 91100, 91000) {
		t.Fatal("a job that names its place works there only")
	}
	if !workFitsJob(NPC{Occupation: "freelancer"}, "Aleja's Test Cafe", 0, 0) {
		t.Fatal("a job that can't be read isn't held against them")
	}
}

// (2.5.15) nobody overhears two people shut in a car driving by; a scene's events don't include name bookkeeping;
// a name said is heard around the one who said it, not from inside a shut car
func TestCarShutAndNameHearers(t *testing.T) {
	up, down := false, true
	s := &Snapshot{Player: Player{ID: "player"}}
	if !gmCarShut(s, Ped{Veh: true, Open: &up}) || !gmCarShut(s, Ped{Veh: true, Open: &down, Vs: 8}) || gmCarShut(s, Ped{Veh: true, Open: &down}) || gmCarShut(s, Ped{}) {
		t.Fatal("car shut")
	}
	s.Player.Veh = true
	if gmCarShut(s, Ped{Veh: true, Open: &up, Inpv: true}) {
		t.Fatal("riding with you is heard")
	}
	evs := heardEvents([]Event{{Type: "npc_name_learned", Text: "Emilio learned Nathan's name"}, {Type: "fight", Text: "a fight"}}, Ped{}, Ped{})
	if len(evs) != 1 || evs[0].Type != "fight" {
		t.Fatalf("events: %+v", evs)
	}
	in := int64(0)
	w := &Snapshot{Player: Player{ID: "player", X: 0, Y: 0}, Peds: []Ped{
		{ID: "sp", Human: true, HP: 150, X: 100, Int: &in}, {ID: "near", Human: true, HP: 150, X: 103, Int: &in},
		{ID: "car", Human: true, HP: 150, X: 102, Veh: true, Open: &up, Int: &in}, {ID: "byme", Human: true, HP: 150, X: 1, Int: &in}}}
	var got []string
	for _, p := range nameHearers(w, "sp") {
		got = append(got, p.ID)
	}
	if strings.Join(got, ",") != "near" {
		t.Fatalf("hearers: %v", got)
	}
}

// (2.5.16) a gun handed over is a gun, and its occasion isn't made up
func TestGiftGunKind(t *testing.T) {
	if got := itemWithKind("a pistol"); got != "a pistol" {
		t.Fatal(got)
	}
	if got := itemWithKind("Mojito"); got != "Mojito" {
		t.Fatal(got)
	}
	noteGift("k-test-gift", "Megan", "knife", "handed")
	n := strings.Join(giftNote(NPC{Key: "k-test-gift"}), "")
	if !strings.Contains(n, "never a drink") || !strings.Contains(n, "never make up an occasion") || strings.Contains(n, "your own guess") {
		t.Fatal(n)
	}
}
