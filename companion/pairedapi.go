package main

import (
	"fmt"
	"math"
	"net/http"
	"strings"
)

// Paired animations for mods (POST /api/v1/animations/paired): any two people (the player or NPCs) play the two
// halves of a two-person animation, lined up the same way as the PairedAnim actions (pairedanim.go). The mod names
// the dictionaries and clips itself (names or 0x hashes), so its animations don't have to be in the Settings list
// that the AI picks gestures from.
//
//	{"anchor": id|"player", "mover": id|"player",
//	 "anchorDict": ..., "anchorClip": ..., "moverDict": ..., "moverClip": ...,
//	 "forward": m, "side": m, "heading": deg, "loop": bool, "ms": n}
//
// maxApart > 0: refused when the two are further apart than that (metres). The mover is placed relative to the anchor (forward/side metres, heading turned by `heading` degrees) and both start
// on the same frame. ms > 0 stops it after that long. POST /api/v1/animations/paired/stop stops it at once.
func apiPaired(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("POST /api/v1/animations/paired", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Anchor     string  `json:"anchor"`
			Mover      string  `json:"mover"`
			AnchorDict string  `json:"anchorDict"`
			AnchorClip string  `json:"anchorClip"`
			MoverDict  string  `json:"moverDict"`
			MoverClip  string  `json:"moverClip"`
			Forward    float64 `json:"forward"`
			Side       float64 `json:"side"`
			Heading    float64 `json:"heading"`
			Loop       bool    `json:"loop"`
			Ms         int     `json:"ms"`
			MaxApart   float64 `json:"maxApart"`
		}
		if readJSON(r, &in) != nil {
			fail(w, 400, "bad JSON")
			return
		}
		in.Anchor, in.Mover = strings.TrimSpace(in.Anchor), strings.TrimSpace(in.Mover)
		if in.Anchor == "" || in.Mover == "" || strings.EqualFold(in.Anchor, in.Mover) {
			fail(w, 400, "anchor and mover are two different people")
			return
		}
		if in.MoverClip == "" || in.AnchorClip == "" || in.MoverDict == "" {
			fail(w, 400, "moverDict, moverClip and anchorClip are required")
			return
		}
		if in.AnchorDict == "" {
			in.AnchorDict = in.MoverDict
		}
		if !isConnected() {
			fail(w, 409, "the game isn't connected")
			return
		}
		if in.MaxApart > 0 {
			s := currentWorld()
			if s == nil {
				fail(w, 409, "the game isn't connected")
				return
			}
			where := func(id string) (float64, float64, bool) {
				if id == "player" {
					return s.Player.X, s.Player.Y, true
				}
				p, ok := s.ped(id)
				return p.X, p.Y, ok && !p.Dead
			}
			ax, ay, okA := where(in.Anchor)
			mx, my, okM := where(in.Mover)
			if !okA || !okM {
				fail(w, 404, "one of them isn't nearby")
				return
			}
			if d := math.Hypot(ax-mx, ay-my); d > in.MaxApart {
				fail(w, 409, fmt.Sprintf("they are %.1f m apart", d))
				return
			}
		}
		a := pairedAnim{Name: "api", DictA: in.MoverDict, ClipA: in.MoverClip, DictB: in.AnchorDict, ClipB: in.AnchorClip,
			Fwd: in.Forward, Side: in.Side, Hdg: in.Heading, Loop: in.Loop, Ms: in.Ms}
		if err := playPaired(a, in.Anchor, in.Mover); err != nil {
			fail(w, 409, err.Error())
			return
		}
		ok(w, nil)
	})
	h("POST /api/v1/animations/paired/stop", func(w http.ResponseWriter, r *http.Request) {
		if !isConnected() {
			fail(w, 409, "the game isn't connected")
			return
		}
		sendCmd("PAIR", "stop")
		ok(w, nil)
	})
}
