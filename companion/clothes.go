package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"strings"
	"sync"
	"time"
)

// (2.0.90) What people are wearing, known to everyone around.
//   - Each NPC: the outfit they have on (their kept outfit's description, else their Vision clothing). People
//     near someone see it ("People around" within 15 m, "right next to you", and the player's crew list).
//   - The player: read by the Vision model from a screenshot, the player in the middle of the frame, whenever
//     their outfit changes (the story character's outfit hash), and kept per outfit so it's read only once.

// wearingOf: what this person is wearing, in a few words ("" when nobody described it yet).
func wearingOf(id string) string {
	n := npcSnapshot(id)
	if n.Key == "" {
		return ""
	}
	w := strings.TrimSpace(n.OutfitDesc)
	if w == "" {
		w = strings.TrimSpace(n.Appearance.Clothing)
	}
	if len([]rune(w)) > 160 {
		w = string([]rune(w)[:157]) + "..."
	}
	return w
}

// wearingTag: " (wearing ...)" or "".
func wearingTag(id string) string {
	if w := wearingOf(id); w != "" {
		return " (wearing " + w + ")"
	}
	return ""
}

var (
	plOutfitMu   sync.Mutex
	plOutfitDesc = map[int64]string{} // the player's outfit hash -> what it is
	plOutfitTry  time.Time
	plOutfitCur  int64
	plOutfitSeen time.Time // when the current outfit hash was first seen
)

// playerWearing: what the player has on ("" until it's been read).
func playerWearing() string {
	plOutfitMu.Lock()
	defer plOutfitMu.Unlock()
	return plOutfitDesc[plOutfitCur]
}

// playerWearingTag: ", wearing ..." for the player's line, or "".
func playerWearingTag() string {
	if w := playerWearing(); w != "" {
		return ", wearing " + w
	}
	return ""
}

// watchPlayerOutfit runs with every snapshot: reads a new outfit once the player has stood in it a few seconds
// (on foot, not fighting, not in first person or a cutscene: the usual third-person view with them in the middle).
func watchPlayerOutfit(s *Snapshot) {
	if s == nil || !C().PlayerOutfitVision || !roleUsable("vision") {
		return
	}
	pl := s.Player
	key := pl.Outfit // 0: the game didn't say; read it once a session then
	plOutfitMu.Lock()
	if key != plOutfitCur {
		plOutfitCur, plOutfitSeen = key, time.Now()
	}
	_, known := plOutfitDesc[key]
	busy := time.Since(plOutfitTry) < 90*time.Second || time.Since(plOutfitSeen) < 4*time.Second
	plOutfitMu.Unlock()
	if known || busy || pl.Veh || pl.Combat || pl.Shooting || pl.Speed > 2.5 || gameState() != "playing" {
		return
	}
	plOutfitMu.Lock()
	plOutfitTry = time.Now()
	plOutfitMu.Unlock()
	go readPlayerOutfit(key)
}

func readPlayerOutfit(key int64) {
	img, err := captureGame()
	if err != nil {
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// the player in the usual third-person view: the middle of the frame, a little below centre
	r := image.Rect(b.Min.X+w*30/100, b.Min.Y+h*22/100, b.Min.X+w*70/100, b.Min.Y+h*95/100)
	type sub interface {
		SubImage(image.Rectangle) image.Image
	}
	si, ok := img.(sub)
	if !ok {
		return
	}
	crop := downscale(si.SubImage(r), 640)
	var jb bytes.Buffer
	if jpeg.Encode(&jb, crop, &jpeg.Options{Quality: 85}) != nil {
		return
	}
	prompt := "This is a third-person game view. List only what the main character in the middle of the picture (the person the camera follows, usually seen from behind or the side) is wearing: each garment and accessory with its colour, comma-separated, plain words (e.g. \"black hoodie, grey joggers, white sneakers, gold chain\"). Nothing about their body or face. If no person is clearly in the middle, reply {\"outfit\": \"\"}. Reply JSON only: {\"outfit\": \"...\"}"
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: prompt},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jb.Bytes())}},
	}}}, playerName()+" (outfit)")
	if err != nil {
		return
	}
	var res struct {
		Outfit string `json:"outfit"`
	}
	if m := appearanceJSONRe.FindString(out); m == "" || json.Unmarshal([]byte(m), &res) != nil {
		return
	}
	d := strings.TrimSpace(res.Outfit)
	if d == "" || visionRefusalRe.MatchString(d) || len(d) > 300 {
		return
	}
	plOutfitMu.Lock()
	old := plOutfitDesc[key]
	plOutfitDesc[key] = d
	plOutfitMu.Unlock()
	docWrite("looks", fmt.Sprintf("%s is wearing: %s", playerName(), d))
	if old == "" && key != 0 {
		emitEvent("player_activity", map[string]any{"activity": "outfit", "detail": d}, "player", "", EmitOpts{Text: playerName() + " is wearing " + d, ShortLived: true, Importance: 1})
	}
}
