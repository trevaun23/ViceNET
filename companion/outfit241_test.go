package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fullWardrobe: a stand-in for ViceNet.asi's CLOTHLS / CLOTHSET that keeps full items (kit and state) for one
// person. refuse: kits the game won't take; dropOnSet: kits that drop off on the next change whatever it asks (the
// game rebuilding the outfit without them).
type fullWardrobe struct {
	mu        sync.Mutex
	items     map[string]string // kit -> full 16-hex item
	cloth     map[string]bool
	refuse    map[string]bool
	dropOnSet map[string]bool
	sets      []string
	hairLoss  string // putting this kit on takes the hair off
	hair      string
}

func (f *fullWardrobe) run(stop chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case c := <-cmdCh:
			p := strings.Split(c, "\t")
			switch p[0] {
			case "CLOTHLS":
				f.mu.Lock()
				var all, cl []string
				for k, it := range f.items {
					all = append(all, it)
					if f.cloth[k] {
						cl = append(cl, it)
					}
				}
				b, _ := json.Marshal(map[string]any{"ok": true, "items": all, "clothes": append([]string{}, cl...)})
				f.mu.Unlock()
				deliverReply(p[1], b)
			case "CLOTHSET":
				f.mu.Lock()
				f.sets = append(f.sets, p[3]+" | "+p[4])
				first := strings.HasPrefix(p[3], "first:")
				addS := strings.TrimPrefix(p[3], "first:")
				var bad []string
				if p[4] != "-" {
					for _, r := range strings.Split(p[4], ",") {
						delete(f.items, kitOf(r))
					}
				}
				for k := range f.dropOnSet {
					delete(f.items, k)
				}
				f.dropOnSet = map[string]bool{}
				if addS != "-" {
					for _, a := range strings.Split(addS, ",") {
						a = normItem(a)
						k := kitOf(a)
						if len(a) == 8 {
							a = "44E21C90" + a
						}
						if f.refuse[k] {
							bad = append(bad, k)
							continue
						}
						f.items[k] = a
						if k == f.hairLoss && !first {
							delete(f.items, f.hair)
						}
					}
				}
				b, _ := json.Marshal(map[string]any{"ok": true, "bad": bad})
				f.mu.Unlock()
				deliverReply(p[1], b)
			}
		}
	}
}

func (f *fullWardrobe) has(item string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items[kitOf(item)] == normItem(item)
}

func (f *fullWardrobe) hasKit(k string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.items[kitOf(k)]
	return ok
}

const (
	hairK  = "4A1R0001"
	faceK  = "FACE0001"
	topA   = "1111000000233EB5" // GARMENT_S01_TSHIRTCREWNECK_MR1 (state 11110000)
	topB   = "22220000002530C0" // GARMENT_S01_TANKTOPCASUAL_FR1
	jeans  = "33330000AAAA0001"
	skirt  = "44440000AAAA0002"
	shoes  = "55550000AAAA0003"
	newTop = "66660000AAAA0004"
	newPnt = "77770000AAAA0005"
	newSho = "88880000AAAA0006"
)

func newFullWardrobe(t *testing.T, pid string, items ...string) *fullWardrobe {
	t.Helper()
	for len(cmdCh) > 0 {
		<-cmdCh
	}
	bodyMu.Lock()
	delete(bodyKits, pid)
	bodyMu.Unlock()
	f := &fullWardrobe{items: map[string]string{"00000000" + hairK: "", "00000000" + faceK: ""}, cloth: map[string]bool{}, refuse: map[string]bool{}, dropOnSet: map[string]bool{}, hair: hairK}
	f.items = map[string]string{hairK: "00000000" + hairK, faceK: "00000000" + faceK}
	for _, it := range items {
		f.items[kitOf(it)] = normItem(it)
	}
	for _, k := range []string{topA, topB, jeans, skirt, shoes, newTop, newPnt, newSho} {
		f.cloth[kitOf(k)] = true
	}
	stop := make(chan struct{})
	go f.run(stop)
	t.Cleanup(func() { close(stop) })
	// their own body read once (so it's known and protected)
	if _, err := listWorn(pid); err != nil {
		t.Fatal(err)
	}
	return f
}

// 1, 2, 3: MR is the male rig, FR the female rig, and a piece of one is never put on the other
func TestRigTokens(t *testing.T) {
	cases := map[string]rigState{
		"GARMENT_S01_TSHIRTCREWNECK_MR1_013_024":    rigMale,
		"GARMENT_S01_TANKTOPCASUAL_FR1_000_010_703": rigFemale,
		"GARMENT_S01_X_MR_001":                      rigMale,
		"GARMENT_S01_X_FR2_001":                     rigFemale,
		"COSTUME_S01_AIR_TRAIN_F_001":               rigFemale,
		"COSTUME_MANNEQUIN_SG962_LAUNCH_M_00":       rigMale,
		"GARMENT_S01_FROCK_001":                     rigUnknown, // "FR" inside a word isn't a rig token
		"":                                          rigUnknown,
	}
	for n, want := range cases {
		if got, _ := rigFromName(n); got != want {
			t.Errorf("%q: %s, want %s", n, got, want)
		}
	}
	// the shipped catalogue: real items of build 1.0.2.1
	if st, _ := rigOfKit("00233EB5"); st != rigMale {
		t.Fatalf("00233EB5 (TSHIRTCREWNECK_MR1): %s", st)
	}
	if st, _ := rigOfKit("002530C0"); st != rigFemale {
		t.Fatalf("002530C0 (TANKTOPCASUAL_FR1): %s", st)
	}
	if ok, why := rigFits("00233EB5", false, nil); ok || !strings.Contains(why, "male-rig garment") {
		t.Fatalf("male garment on a female rig: %v %s", ok, why)
	}
	if ok, why := rigFits("002530C0", true, nil); ok || !strings.Contains(why, "female-rig garment") {
		t.Fatalf("female garment on a male rig: %v %s", ok, why)
	}
	if ok, _ := rigFits("00233EB5", true, nil); !ok {
		t.Fatal("male garment on a male rig")
	}
	// every GARMENT_ in the shipped catalogue has a rig
	for _, l := range strings.Split(clothCatTSV, "\n") {
		c := strings.Split(l, "\t")
		if len(c) >= 3 && strings.HasPrefix(c[2], "GARMENT_") && c[1] != "M" && c[1] != "F" {
			t.Fatalf("a garment without a rig in the shipped catalogue: %s", l)
		}
	}
}

// 4: missing catalogue data never means compatible with everyone; native evidence from a same-rig source does
func TestUnknownRigNotUniversal(t *testing.T) {
	k := "DEAD0001"
	if ok, _ := rigFits(k, true, nil); ok {
		t.Fatal("an unknown piece went on a man without evidence")
	}
	if ok, _ := rigFits(k, false, nil); ok {
		t.Fatal("an unknown piece went on a woman without evidence")
	}
	male := true
	if ok, _ := rigFits(k, true, &male); !ok {
		t.Fatal("an unknown piece read on a man can go on a man")
	}
	if ok, _ := rigFits(k, false, &male); ok {
		t.Fatal("an unknown piece read on a man went on a woman")
	}
	// descriptions never decide: fitsSex of a catalogue-less "skirt" on a woman is still no
	if fitsSex(clothingItem{ID: "DEAD0002", Name: "Mini Skirt"}, false) {
		t.Fatal("a word in the name decided the rig")
	}
}

// 5, 11: an exact copy keeps every piece's state (colour, variant) and doesn't drop a valid piece the catalogue
// doesn't name
func TestExactCopyPreservesStates(t *testing.T) {
	p := pid('X')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, jeans, shoes)
	f.cloth["DEAD0003"] = true
	src := []string{"9999000000233EB5", "ABCD0000AAAA0001", "1234567DEAD0003"[0:0] + "12345678DEAD0003"}
	male := true
	r := copyPiecesR(p, src, &male, false, "copy")
	if !r.ok() {
		t.Fatalf("%+v", r)
	}
	if !f.has("9999000000233EB5") || !f.has("ABCD0000AAAA0001") {
		t.Fatalf("the pieces' states weren't kept: %v", f.items)
	}
	if !f.hasKit("DEAD0003") {
		t.Fatal("a valid piece the catalogue doesn't name was dropped")
	}
	if f.hasKit(shoes) {
		t.Fatal("an exact copy leaves them in exactly the copied outfit")
	}
}

// 6: the same kit in another state is a change, not "already on"
func TestSameKitNewStateApplied(t *testing.T) {
	p := pid('Y')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, topA, jeans)
	r := setPiecesR(p, []string{"FFFF000000233EB5", jeans}, "new colour")
	if r.Status != "applied" || !f.has("FFFF000000233EB5") {
		t.Fatalf("the new variant: %+v (%v)", r, f.items)
	}
}

// exact copy: a female-rig piece on a man is refused, and what he had in its place stays on
func TestExactCopyRefusedPieceKeepsTheirs(t *testing.T) {
	p := pid('Z')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, "1111000000233EB5", jeans)
	setSlotExtra(skirt, []string{"7B3AF719"})
	setSlotExtra(jeans, []string{"7B3AF719"})
	defer func() { setSlotExtra(skirt, nil); setSlotExtra(jeans, nil) }()
	female := false
	// her skirt (no catalogue record: read on a woman, so evidence for the female rig only) and a men's top
	r := copyPiecesR(p, []string{skirt, "9999000000233EB5"}, &female, false, "copy")
	if !f.has("9999000000233EB5") {
		t.Fatalf("the fitting piece didn't go on: %+v", r)
	}
	if r.Status != "partially_applied" || !strings.Contains(r.Note, "unknown rig") {
		t.Fatalf("the refused piece is reported: %+v", r)
	}
	if !f.hasKit(jeans) {
		t.Fatal("he lost his jeans to a copy that couldn't give him anything in their place")
	}
}

// 14: new top and trousers refused, shoes on: the previous top and trousers come back
func TestPartialApplicationRestoresPrevious(t *testing.T) {
	p := pid('P')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, topA, jeans, shoes)
	f.refuse[kitOf(newTop)], f.refuse[kitOf(newPnt)] = true, true
	// the categories make each new piece replace the old one of its kind
	for k, sl := range map[string]string{newTop: "025DD593", topA: "025DD593", newPnt: "7B3AF719", jeans: "7B3AF719", newSho: "85FC2386", shoes: "85FC2386"} {
		setSlotExtra(k, []string{sl})
	}
	defer func() {
		for _, k := range []string{newTop, topA, newPnt, jeans, newSho, shoes} {
			setSlotExtra(k, nil)
		}
	}()
	r := outfitTx(p, p, "new outfit", "", []string{newTop, newPnt, newSho}, []string{kitOf(topA), kitOf(jeans), kitOf(shoes)}, nil, true)
	if !f.hasKit(newSho) || f.hasKit(shoes) {
		t.Fatalf("the new shoes replace the old: %v", f.items)
	}
	if !f.has(topA) || !f.has(jeans) {
		t.Fatalf("the top and trousers whose replacements were refused are back: %v (%+v)", f.items, r)
	}
	if r.Status != "partially_applied" {
		t.Fatalf("%+v", r)
	}
}

// 14b: a piece that vanished without being asked to come off is put back
func TestUnexpectedLossRestored(t *testing.T) {
	p := pid('Q')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, topA, jeans)
	f.dropOnSet[kitOf(jeans)] = true
	outfitTx(p, p, "shoes", "", []string{newSho}, nil, nil, true)
	if !f.has(jeans) || !f.hasKit(newSho) {
		t.Fatalf("their jeans (lost by the rebuild) are back and the shoes on: %v", f.items)
	}
}

// 12: the original appearance is kept once and never overwritten
func TestOriginalAppearanceImmutable(t *testing.T) {
	p := pid('O')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1})
	rememberOriginalAppearance(p, []string{topA, jeans})
	rememberOriginalAppearance(p, []string{newTop})
	if n := npcSnapshot(p); len(n.OrigAppearance) != 2 || n.OrigAppearance[0] != topA {
		t.Fatalf("%v", n.OrigAppearance)
	}
}

// 13, 15: their own clothes back: what's saved changes only once it's verified on; a failure changes nothing saved
func TestOriginalCommittedOnlyAfterRestore(t *testing.T) {
	p := pid('R')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, newTop, newPnt)
	withNPC(p, func(n *NPC) {
		n.OrigClothes = []string{topA, jeans}
		n.KeptClothes = []string{newTop, newPnt}
		n.PersonalClothes = []string{newTop, newPnt}
	})
	f.refuse[kitOf(topA)], f.refuse[kitOf(jeans)] = true, true
	if err := putOriginalBack(p); err == nil {
		t.Fatal("refused, but reported done")
	}
	if n := npcSnapshot(p); n.KeptClothes[0] != newTop || n.PersonalClothes[0] != newTop {
		t.Fatalf("saved outfit changed by a failed restore: %+v %+v", n.KeptClothes, n.PersonalClothes)
	}
	f.refuse = map[string]bool{}
	if err := putOriginalBack(p); err != nil {
		t.Fatal(err)
	}
	n := npcSnapshot(p)
	if !f.has(topA) || !f.has(jeans) || n.KeptClothes[0] != topA || n.PersonalClothes[0] != topA {
		t.Fatalf("after the verified restore: %v / %v / %v", f.items, n.KeptClothes, n.PersonalClothes)
	}
}

// 16: an accidental empty outfit is never saved
func TestEmptyOutfitNeverSaved(t *testing.T) {
	p := pid('E')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1})
	withNPC(p, func(n *NPC) { n.KeptClothes, n.LastGoodClothes = []string{topA}, []string{topA} })
	newFullWardrobe(t, p) // nothing on
	persistDashboardOutfit(p, "permanent", "test", []string{topA}, []clothPiece{})
	commitWorn("", p, nil, true)
	if n := npcSnapshot(p); len(n.KeptClothes) != 1 || len(n.LastGoodClothes) != 1 {
		t.Fatalf("an empty outfit was saved: %+v %+v", n.KeptClothes, n.LastGoodClothes)
	}
}

// 21: a work uniform doesn't overwrite their personal clothes
func TestUniformDoesNotOverwritePersonal(t *testing.T) {
	p := pid('U')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1})
	withNPC(p, func(n *NPC) { n.PersonalClothes = []string{topA}; n.KeptClothes = []string{topA} })
	newFullWardrobe(t, p, newTop)
	persistDashboardOutfit(p, "uniform", "test", []string{topA}, []clothPiece{{Item: newTop, ID: kitOf(newTop), Name: "x"}})
	if n := npcSnapshot(p); n.PersonalClothes[0] != topA || n.KeptClothes[0] != topA {
		t.Fatalf("personal clothes overwritten by a uniform: %v %v", n.PersonalClothes, n.KeptClothes)
	}
}

// 9, 10: saving a women's uniform touches only the women's uniform and only women of the role
func TestRoleUniformBySex(t *testing.T) {
	fem, mal := pid('F'), pid('M')
	rcptWorld(t, Ped{ID: fem, Human: true, HP: 200, X: 1, Male: false}, Ped{ID: mal, Human: true, HP: 200, X: 3, Male: true})
	withNPC(fem, func(n *NPC) { n.Name, n.Male = "Fia", false })
	withNPC(mal, func(n *NPC) { n.Name, n.Male = "Mo", true })
	newFullWardrobe(t, fem, topB, skirt)
	staffMu.Lock()
	staff.Employees[fem] = &Employee{Key: fem, Name: "Fia", Role: "Waiter", Status: "active", Outfit: "role"}
	staff.Employees[mal] = &Employee{Key: mal, Name: "Mo", Role: "Waiter", Status: "active", Outfit: "role"}
	staff.Roles["waiter"] = &StaffRole{Name: "Waiter", MalePieces: []string{jeans}}
	staffMu.Unlock()
	defer func() {
		staffMu.Lock()
		delete(staff.Employees, fem)
		delete(staff.Employees, mal)
		delete(staff.Roles, "waiter")
		delete(staffUniform, mal)
		staffMu.Unlock()
	}()
	staffMu.Lock()
	delete(staffUniform, mal)
	staffMu.Unlock()
	setRoleOutfit(fem)
	time.Sleep(300 * time.Millisecond)
	staffMu.Lock()
	r := *staff.Roles["waiter"]
	_, touched := staffUniform[mal]
	staffMu.Unlock()
	if len(r.MalePieces) != 1 || r.MalePieces[0] != jeans {
		t.Fatalf("the men's uniform changed: %v", r.MalePieces)
	}
	if len(r.FemalePieces) != 2 {
		t.Fatalf("the women's uniform: %v", r.FemalePieces)
	}
	if touched {
		t.Fatal("a man of the role was dressed by a change to the women's uniform")
	}
	// 7: a woman with no women's uniform keeps her clothes, and is told so
	staffMu.Lock()
	staff.Roles["waiter"].FemalePieces = nil
	staffMu.Unlock()
	if msg := applyEmployeeOutfitRaw(fem); !strings.Contains(msg, "No female uniform is configured") {
		t.Fatalf("%q", msg)
	}
}

// 17: Fix Face gives them their own face back and the clothes they should have on
func TestFixFaceKeepsClothes(t *testing.T) {
	p := pid('H')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, topA, jeans)
	noteOrigBody(p, []string{"00000000" + hairK, "00000000" + faceK, topA, jeans}, []string{topA, jeans})
	withNPC(p, func(n *NPC) { n.PersonalClothes = []string{topA, jeans, shoes} })
	f.mu.Lock()
	delete(f.items, hairK) // the hair went
	f.mu.Unlock()
	r := fixFaceFull(p)
	if !f.hasKit(hairK) {
		t.Fatalf("their hair isn't back: %+v", r)
	}
	if !f.has(topA) || !f.has(jeans) || !f.hasKit(shoes) {
		t.Fatalf("their clothes aren't on after Fix Face: %v (%+v)", f.items, r)
	}
	if !r.ok() {
		t.Fatalf("%+v", r)
	}
}

// 18: a new body for the same person is the same outfit lock
func TestLockSurvivesEntityReplacement(t *testing.T) {
	a := pid('A')
	rcptWorld(t, Ped{ID: a, Human: true, HP: 200, X: 1})
	key := npcKeyFor(a)
	if key == "" {
		t.Skip("no record")
	}
	before := outfitLockKey(a)
	lk := outfitLock(a)
	b := pid('B')
	linkEntity(key, b)
	if outfitLockKey(b) != before || outfitLock(b) != lk {
		t.Fatalf("a replaced body has another lock: %s vs %s", outfitLockKey(b), before)
	}
	linkEntity(key, a)
}

// 19: a native reply that comes after its wait ended is ignored
func TestStaleNativeReplyIgnored(t *testing.T) {
	req, ch := newReq()
	if _, err := awaitReply(req, ch, 50*time.Millisecond); err == nil {
		t.Fatal("expected a timeout")
	}
	deliverReply(req, []byte(`{"ok":true}`)) // late: nobody waits for it
	req2, ch2 := newReq()
	go deliverReply(req2, []byte(`{"ok":false}`))
	b, err := awaitReply(req2, ch2, time.Second)
	if err != nil || !strings.Contains(string(b), "false") {
		t.Fatalf("the next reply got the stale one: %s %v", b, err)
	}
}

// 20: an automatic restore is marked done only once it's verified on
func TestPersonalRestoreMarkedOnlyWhenVerified(t *testing.T) {
	p := pid('K')
	s := rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: true})
	f := newFullWardrobe(t, p, newTop)
	withNPC(p, func(n *NPC) { n.PersonalClothes = []string{topA, jeans} })
	f.refuse[kitOf(topA)], f.refuse[kitOf(jeans)] = true, true
	key := npcKeyFor(p)
	personalMu.Lock()
	delete(personalOn, key)
	delete(personalFails, key)
	delete(personalLastTry, key)
	personalMu.Unlock()
	clothChanged.Delete(p)
	personalOutfitTick(s)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		personalMu.Lock()
		busy := personalTrying[key]
		personalMu.Unlock()
		if !busy {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	personalMu.Lock()
	on := personalOn[key]
	fails := personalFails[key]
	personalMu.Unlock()
	if on != "" || fails != 1 {
		t.Fatalf("a failed restore was marked done: on=%q fails=%d", on, fails)
	}
}

// 22: a refused piece is never what they're said to wear
func TestDescriptionMatchesVerified(t *testing.T) {
	p := pid('D')
	rcptWorld(t, Ped{ID: p, Human: true, HP: 200, X: 1, Male: false})
	f := newFullWardrobe(t, p, topB, jeans)
	f.refuse[kitOf(skirt)] = true
	r := outfitTx(p, p, "a skirt", "", []string{skirt}, []string{kitOf(jeans)}, map[string]string{kitOf(skirt): "Black Skirt"}, true)
	if r.ok() {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(strings.ToLower(wornNames(p)+npcSnapshot(p).OutfitDesc), "skirt") {
		t.Fatalf("they're told they wear the skirt: %q / %q", wornNames(p), npcSnapshot(p).OutfitDesc)
	}
	if !f.has(jeans) {
		t.Fatal("left without her jeans when the skirt was refused")
	}
}

// 23: every outfit entry point ends in the same pipeline: CLOTHSET is sent from one place, and only outfitTx (and
// the repairs it runs: fixFace, restoreMissing) call it
func TestOneOutfitPipeline(t *testing.T) {
	files, _ := os.ReadDir(".")
	send := regexp.MustCompile(`sendCmd\("CLOTHSET"`)
	low := regexp.MustCompile(`clothSetMode(X)?\(`)
	allowed := map[string]bool{"outfitTx": true, "restoreMissing": true, "fixFace": true, "clothSet": true, "clothSetMode": true, "clothSetModeX": true}
	funcRe := regexp.MustCompile(`(?m)^func (?:\([^)]*\) )?(\w+)\(`)
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f.Name())
		src := string(b)
		if n := len(send.FindAllStringIndex(src, -1)); n > 0 && f.Name() != "outfits.go" {
			t.Errorf("%s sends CLOTHSET itself", f.Name())
		}
		for _, m := range low.FindAllStringIndex(src, -1) {
			// the function this call is in
			fs := funcRe.FindAllStringSubmatchIndex(src[:m[0]], -1)
			if len(fs) == 0 {
				continue
			}
			name := src[fs[len(fs)-1][2]:fs[len(fs)-1][3]]
			if !allowed[name] {
				t.Errorf("%s: %s calls the native outfit change directly", f.Name(), name)
			}
		}
	}
	// clothSet (the old helper) has no callers left outside the pipeline
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f.Name())
		if regexp.MustCompile(`[^.\w]clothSet\(`).Match(b) && f.Name() != "outfits.go" {
			t.Errorf("%s calls clothSet directly", f.Name())
		}
	}
}
