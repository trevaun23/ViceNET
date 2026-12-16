package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Omnisight (SkyrimNet's name): every few seconds a screenshot of the game window goes to the vision LLM,
// which describes the place (not the people, who are known from the game). NPCs get the description as
// "what it looks like around here".

var (
	omniMu    sync.Mutex
	omniDesc  string
	omniAt    time.Time
	omniJPEG  []byte
	omniErr   string
	omniForce = make(chan struct{}, 1)
)

func omnisightNow() {
	select {
	case omniForce <- struct{}{}:
	default:
	}
}

func sceneDescription() (string, time.Time) {
	omniMu.Lock()
	defer omniMu.Unlock()
	return omniDesc, omniAt
}

func runOmnisight() {
	t := time.NewTicker(5 * time.Second)
	last := time.Time{}
	for {
		forced := false
		select {
		case <-t.C:
		case <-omniForce:
			forced = true
		}
		c := C()
		if !forced && (c.OmnisightInterval <= 0 || time.Since(last) < time.Duration(c.OmnisightInterval)*time.Second) {
			continue
		}
		if !isConnected() || !roleUsable("vision") {
			continue
		}
		// (2.0.15) never while paused / on the map or with the game's phone out: a screen grab makes Windows read
		// the game's frame back from the GPU, a stall that heavy UI transitions feel
		if !forced {
			if s := currentWorld(); s == nil || !gameActive() || s.Player.Phone {
				continue
			}
		}
		uiMu.Lock()
		menu := menuOpen
		uiMu.Unlock()
		if menu && !forced {
			continue // don't describe our own menu
		}
		last = time.Now()
		if err := omnisightOnce(); err != nil {
			omniMu.Lock()
			omniErr = err.Error()
			omniMu.Unlock()
			logf("omnisight: %v", err)
		}
	}
}

func omnisightOnce() error {
	img, err := captureGame()
	if err != nil {
		return err
	}
	img = downscale(img, 1024)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		return err
	}
	s := currentWorld()
	place, indoors, weather, tm := "Vice City", false, "", ""
	if s != nil {
		place = describeLocation(s.Player.X, s.Player.Y, s.Player.Interior)
		indoors = s.Player.Interior != 0
		weather, _ = weatherNow(s) // (2.0.88)
		tm = clockText(s)
	}
	prev, _ := sceneDescription()
	prompt := renderPrompt("omnisight_scene.tmpl", map[string]any{"Place": place, "Indoors": indoors, "Weather": weather, "Time": tm, "Previous": prev})
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: prompt},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
	}}}, "Omnisight")
	if err != nil {
		return err
	}
	out = strings.TrimSpace(out)
	omniMu.Lock()
	omniDesc, omniAt, omniJPEG, omniErr = out, time.Now(), buf.Bytes(), ""
	omniMu.Unlock()
	if docDir != "" {
		_ = os.WriteFile(filepath.Join(docDir, docSession+"-omnisight-latest.jpg"), buf.Bytes(), 0o644)
	}
	publish("omnisight", "Omnisight", out, nil)
	if C().OmnisightItems {
		go inventoryScene(buf.Bytes(), place, indoors)
	}
	if mk := unknownLook(s); mk != "" {
		go nameLookedObject(buf.Bytes(), mk)
	}
	return nil
}

// nameLookedObject (1.16): the player looks closely at an object the game data has no name for; the vision role
// names what's at the middle of the screenshot, and the name is kept for that model from then on.
func nameLookedObject(jpg []byte, mk string) {
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: "What object is at the exact center of this Grand Theft Auto VI screenshot (where the camera points)? Answer with its common name only, one to four words, lower case, like \"vending machine\" or \"park bench\". If the center is a person, a vehicle, the ground, a wall or the sky, answer \"unknown\"."},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpg)}},
	}}}, "Object name")
	if err != nil {
		return
	}
	if s := currentWorld(); s != nil && s.Player.Look != nil && s.Player.Look.MK == mk {
		learnObject(mk, strings.ToLower(out))
	}
}

func downscale(src image.Image, maxW int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxW {
		return src
	}
	nw, nh := maxW, h*maxW/w
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := b.Min.Y + y*h/nh
		for x := 0; x < nw; x++ {
			dst.Set(x, y, src.At(b.Min.X+x*w/nw, sy))
		}
	}
	return dst
}
