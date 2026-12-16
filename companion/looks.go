package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"math"
	"strings"
	"sync"
	"time"
)

// Looks (2.0.67): people and cars come back looking the way they did.
//
//   - A person's outfit key: the 12 bytes the game creates a ped from (outfit, outfit table, flags). Without it,
//     a respawned person is the same model in a random outfit: different clothes, hair and face. ViceNet.asi
//     reads the key from the live ped (OUTFIT) and passes it back when spawning them (SPAWN), so they come back
//     the same: clothes, hair, beard, tattoos. Accessories (glasses, hats) may still differ.
//   - A person's car: the car they were really driving when they were met becomes their own car (its model, the
//     part in every slot, the tint, its colour for the description), instead of one ViceNet picked. When that car
//     is gone and theirs is brought again, ViceNet.asi fits the same parts on the new one (VFIT).

var (
	looksMu      sync.Mutex
	outfitFails  int       // the game build doesn't allow reading outfit keys: stop asking for a while
	outfitPaused time.Time //
	carLookTried = map[string]bool{}
)

func runLooks() {
	for {
		time.Sleep(4 * time.Second)
		s := currentWorld()
		if s == nil || !isConnected() {
			continue
		}
		captureOutfits(s)
		describeOutfits(s)
		watchPlayerOutfit(s) // (2.0.90)
		adoptSeenCars(s)
	}
}

// keeps: someone ViceNet will bring back (persistent, a companion, someone talked to)
func keepsLook(n NPC) bool {
	return n.Key != "" && !n.Deceased && (n.Persistent || n.Following || n.Guard || len(n.History) > 0)
}

func captureOutfits(s *Snapshot) {
	looksMu.Lock()
	paused := time.Now().Before(outfitPaused)
	looksMu.Unlock()
	if paused {
		return
	}
	asked := 0
	for _, p := range s.Peds {
		if asked >= 3 || p.Dead || !p.Human || p.MK == "" || s.distToPlayer(p) > 120 {
			continue
		}
		n := npcSnapshot(p.ID)
		if !keepsLook(n) || n.ID != p.ID || !sameModel(n.ModelKey, p.MK) {
			continue
		}
		if n.Outfit != "" && sameModel(n.OutfitMK, p.MK) {
			continue // theirs already: kept, so they come back the way they were first seen
		}
		asked++
		key, ok := readOutfit(p.ID)
		looksMu.Lock()
		if !ok {
			outfitFails++
			if outfitFails >= 5 {
				outfitPaused, outfitFails = time.Now().Add(10*time.Minute), 0
				docWrite("looks", "outfit keys can't be read in this game build right now: respawned people keep a random outfit")
			}
			looksMu.Unlock()
			continue
		}
		outfitFails = 0
		looksMu.Unlock()
		withNPC(n.Key, func(x *NPC) { x.Outfit, x.OutfitMK = key, p.MK })
		docWrite("looks", n.Name+": outfit kept ("+key+")")
	}
}

func readOutfit(id string) (string, bool) {
	req, ch := newReq()
	sendCmd("OUTFIT", req, id)
	b, err := awaitReply(req, ch, 3*time.Second)
	if err != nil {
		return "", false
	}
	var r struct {
		Ok bool   `json:"ok"`
		K  string `json:"k"`
	}
	if json.Unmarshal(b, &r) != nil || !r.Ok || len(r.K) != 24 {
		return "", false
	}
	return strings.ToLower(r.K), true
}

// outfitFor: the outfit key to spawn them with ("" = none known: a random outfit, as before).
func outfitFor(n NPC) string {
	if len(n.Outfit) == 24 && sameModel(n.OutfitMK, n.ModelKey) {
		return n.Outfit
	}
	return ""
}

// ---- cars

type carLook struct {
	Ok    bool   `json:"ok"`
	MK    string `json:"mk"`
	Parts string `json:"parts"`
	RGB   []int  `json:"rgb"`
	Var   *int   `json:"var"`
	Tint  []int  `json:"tint"`
}

func readCarLook(veh string) (carLook, bool) {
	req, ch := newReq()
	sendCmd("VLOOK", req, veh)
	b, err := awaitReply(req, ch, 3*time.Second)
	var r carLook
	if err != nil || json.Unmarshal(b, &r) != nil || !r.Ok || r.MK == "" {
		return r, false
	}
	return r, true
}

// the vehicle classes someone can own (the game's class numbers): cars, SUVs, coupes, muscle, sports, motorbikes,
// off-road, vans; a police car only for an officer. Not: industrial, utility, bicycles, boats, aircraft, service,
// military, commercial.
func ownableClass(c *int, police bool) bool {
	if c == nil {
		return false
	}
	switch {
	case *c >= 0 && *c <= 9, *c == 12:
		return true
	case *c == 18:
		return police
	}
	return false
}

// adoptSeenCars: someone just met, driving their own car: that's their car.
func adoptSeenCars(s *Snapshot) {
	asked := 0
	for _, v := range s.Vehs {
		if asked >= 2 || v.Driver == "" || v.Mine || v.ID == "" || v.MK == "" {
			continue
		}
		if dx, dy := v.X-s.Player.X, v.Y-s.Player.Y; dx*dx+dy*dy > 60*60 {
			continue // someone near you
		}
		n := npcSnapshot(v.Driver)
		if n.Key == "" || n.ID != v.Driver || n.Following || n.Guard || time.Since(n.FirstSeen) > 3*time.Minute {
			continue // only the car they had when they were met (a car taken later isn't theirs)
		}
		if (n.Car != nil && n.Car.Seen) || n.CarEnt == v.ID || !ownableClass(v.Cls, n.Police) {
			continue
		}
		if _, drv := drivingTo(n.Key); drv || carFollowing(n.Key) || inRide(n.ID) {
			continue // driving for a ViceNet action
		}
		looksMu.Lock()
		if len(carLookTried) > 5000 {
			carLookTried = map[string]bool{}
		}
		tried := carLookTried[n.Key+"|"+v.ID]
		carLookTried[n.Key+"|"+v.ID] = true
		looksMu.Unlock()
		if tried {
			continue
		}
		asked++
		lk, ok := readCarLook(v.ID)
		if !ok || !sameModel(lk.MK, v.MK) {
			continue
		}
		c := carFromLook(n, v, lk)
		withNPC(n.Key, func(x *NPC) {
			x.Car, x.CarEnt, x.CarEntAt = c, v.ID, time.Now()
		})
		noteLiveCar(n.Key, lk)
		travelMu.Lock()
		delete(ownCars, n.Key)
		travelMu.Unlock()
		docWrite("looks", fmt.Sprintf("%s: their own car is the one they were driving: %s (%d parts kept)", n.Name, carText(c), strings.Count(c.Parts, ":")))
	}
}

func carFromLook(n NPC, v VehInfo, lk carLook) *Car {
	mk := strings.ToUpper(lk.MK)
	rv := rtVehicles[mk]
	model := rv.Name
	if model == "" {
		model = mk
	}
	name := strings.TrimSpace(enName(rv.Make + " " + firstNonEmpty(rv.Label, model)))
	police := v.Cls != nil && *v.Cls == 18
	kind := vehKindPT(rv.Class)
	if police {
		kind = "police car"
	}
	color := "police livery"
	if !police {
		color = nearestColorName(lk.RGB)
	}
	cond := "clean"
	if v.HP != nil {
		hp := *v.HP
		if hp > 1.5 {
			hp /= 100
		}
		switch {
		case hp < 0.4:
			cond = "badly damaged"
		case hp < 0.75:
			cond = "dented"
		}
	}
	c := &Car{Model: model, MK: mk, Name: name, Kind: kind, Color: color, Plate: plateFor(n.Key), Condition: cond,
		Seen: true, Parts: lk.Parts, Tint: lk.Tint, Paint: lk.RGB, Police: police && n.Police,
		Why: "the car they were driving when you met them"}
	return c
}

func vehKindPT(class string) string {
	switch strings.ToLower(class) {
	case "carro":
		return "car"
	case "picape":
		return "pickup"
	case "van":
		return "van"
	case "moto":
		return "motorbike"
	case "scooter":
		return "scooter"
	case "caminhão":
		return "truck"
	case "veículo off-road":
		return "off-roader"
	case "motorhome":
		return "motorhome"
	case "quadriciclo":
		return "quad bike"
	}
	return "car"
}

// nearestColorName: the colour words closest to a body paint (as read from the car)
func nearestColorName(rgb []int) string {
	if len(rgb) < 3 {
		return "unknown colour"
	}
	best, bd := "", math.MaxFloat64
	for name, c := range carColorRGB {
		dr, dg, db := float64(rgb[0]-c[0]), float64(rgb[1]-c[1]), float64(rgb[2]-c[2])
		if d := 0.3*dr*dr + 0.59*dg*dg + 0.11*db*db; d < bd || d == bd && name < best {
			best, bd = name, d
		}
	}
	return best
}

// fitOwnCar: their car, just spawned, made to look like theirs: a police build, the parts of the car they were
// driving, or (a car ViceNet picked) tinted in its colour.
func fitOwnCar(n NPC, veh string) {
	c := n.Car
	if c == nil || veh == "" {
		return
	}
	go readLiveCarLater(n.Key, veh) // (2.0.68) what it really looks like, for the dashboard and their description
	switch {
	case c.Police && c.Preset != "":
		sendCmd("VFIT", veh, "-", "-", c.Preset, firstNonEmpty(c.PoliceParts, "-"))
		docWrite("looks", n.Name+": police build on their "+c.Name)
	case c.Seen:
		tint := "-"
		if len(c.Tint) == 3 {
			tint = fmt.Sprintf("%d,%d,%d", c.Tint[0], c.Tint[1], c.Tint[2])
		}
		parts := c.Parts
		if parts == "" {
			parts = "-"
		}
		sendCmd("VFIT", veh, parts, tint, "0", "-")
		docWrite("looks", fmt.Sprintf("%s: their car's parts fitted again (%d)", n.Name, strings.Count(c.Parts, ":")))
	default:
		paintOwnCar(n, veh)
	}
}

// ---- (2.0.68) what's in an outfit, what's on a car

// slots that every car has or that don't show (wear, the engine, the radio...): not listed as "parts"
var hiddenSlots = []string{"bodyshell", "chassis", "damage", "dirt", "wear", "engine", "transmission", "drive", "boost",
	"weight", "suspension", "brakediscs", "horn", "radio", "security_level", "tracker", "fuel_tank", "exhaust_vfx",
	"induction", "rental", "plate_", "seat", "steering", "interior", "doorcard", "tyres", "wheel_", "heli_body", "cargo"}

// partNames: the visible parts of a car by slot name ("livery", "rims", "spoiler"), and how many others.
func partNames(parts string) ([]string, int) {
	var names []string
	other := 0
	for _, kv := range strings.Split(parts, ",") {
		sl, _, ok := strings.Cut(kv, ":")
		if !ok {
			continue
		}
		name := vehSlotNames[strings.ToLower(sl)]
		hide := name == ""
		for _, h := range hiddenSlots {
			if name != "" && strings.HasPrefix(name, h) {
				hide = true
			}
		}
		if hide {
			other++
			continue
		}
		names = append(names, strings.ReplaceAll(name, "_", " "))
	}
	return names, other
}

// noteLiveCar: what the car in the game looks like (read from it) goes on their car record.
func noteLiveCar(key string, lk carLook) {
	names, other := partNames(lk.Parts)
	withNPC(key, func(x *NPC) {
		if x.Car == nil {
			return
		}
		x.Car.LiveParts, x.Car.LiveOther, x.Car.LivePaint, x.Car.LiveTint, x.Car.LiveAt = names, other, lk.RGB, lk.Tint, time.Now()
		if len(lk.RGB) == 3 {
			x.Car.LiveColor = nearestColorName(lk.RGB)
		}
	})
}

// readLiveCarLater: after their car was spawned and fitted (the passes take ~10 s), what it really looks like.
func readLiveCarLater(key, veh string) {
	time.Sleep(14 * time.Second)
	if lk, ok := readCarLook(veh); ok {
		noteLiveCar(key, lk)
		docWrite("looks", npcName(key)+": their car in the game: "+npcSnapshot(key).Car.LiveColor)
	}
}

var (
	outfitDescMu   sync.Mutex
	outfitDescLast time.Time
	outfitDescTry  = map[string]time.Time{}
)

// describeOutfits: what the outfit someone was kept in is: their vision description's clothing, or a close-up
// described by the Vision model (one at a time, every 30 s at most, only people on screen).
func describeOutfits(s *Snapshot) {
	for _, p := range s.Peds {
		if p.Dead || !p.Human {
			continue
		}
		n := npcSnapshot(p.ID)
		if n.Key == "" || n.Outfit == "" || n.OutfitDesc != "" || n.ID != p.ID || !sameModel(n.OutfitMK, p.MK) {
			continue
		}
		if n.Appearance.Source == "vision" && strings.TrimSpace(n.Appearance.Clothing) != "" {
			d := n.Appearance.Clothing
			if a := strings.TrimSpace(n.Appearance.Accessories); a != "" && !strings.EqualFold(a, "none") {
				d += "; " + a
			}
			withNPC(n.Key, func(x *NPC) { x.OutfitDesc, x.OutfitDescAt = d, time.Now() })
			continue
		}
		if !roleUsable("vision") || p.SX == nil || p.SY == nil || *p.SX < 0.08 || *p.SX > 0.92 || *p.SY < 0.08 || *p.SY > 0.9 || s.distToPlayer(p) > 25 {
			continue
		}
		outfitDescMu.Lock()
		busy := time.Since(outfitDescLast) < 30*time.Second || time.Since(outfitDescTry[n.Key]) < 3*time.Minute
		if !busy {
			outfitDescLast, outfitDescTry[n.Key] = time.Now(), time.Now()
		}
		outfitDescMu.Unlock()
		if busy {
			continue
		}
		go describeOutfit(n.Key, p)
		return
	}
}

func describeOutfit(key string, p Ped) {
	img, err := captureGame()
	if err != nil {
		return
	}
	s := currentWorld()
	if s == nil {
		return
	}
	crop := downscale(cropAround(img, *p.SX, *p.SY+0.18, s.distToPlayer(p)), 512)
	var jb bytes.Buffer
	if jpeg.Encode(&jb, crop, &jpeg.Options{Quality: 85}) != nil {
		return
	}
	prompt := "List only what this person is wearing: each garment and accessory with its colour, comma-separated, plain words (e.g. \"white sundress, brown leather sandals, gold hoop earrings\"). Nothing about their body or face. Reply JSON only: {\"outfit\": \"...\"}"
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: prompt},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jb.Bytes())}},
	}}}, npcName(key)+" (outfit)")
	if err != nil {
		return
	}
	var r struct {
		Outfit string `json:"outfit"`
	}
	if m := appearanceJSONRe.FindString(out); m == "" || json.Unmarshal([]byte(m), &r) != nil {
		return
	}
	d := strings.TrimSpace(r.Outfit)
	if d == "" || visionRefusalRe.MatchString(d) || len(d) > 300 {
		return
	}
	withNPC(key, func(x *NPC) { x.OutfitDesc, x.OutfitDescAt = d, time.Now() })
	docWrite("looks", npcName(key)+": outfit is "+d)
}
