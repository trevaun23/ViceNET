package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// Scene inventory (1.5): a second vision pass lists the objects, goods and readable prices around the player
// (counters, shelves, machines, menus, rental boards...). Kept per spot (an interior, or a 60 m cell outside)
// and merged over visits, so NPCs know what's around them: "Things around here".

type SceneItem struct {
	Name  string `json:"name"`
	What  string `json:"what"`
	Use   string `json:"use"`
	Price string `json:"price"`
}

type sceneInv struct {
	Items []SceneItem
	Signs []string
	At    time.Time
	Place string
}

var (
	invMu   sync.Mutex
	invs    = map[string]*sceneInv{}
	invBusy bool
)

func spotKey(x, y float64, interior int64) string {
	if interior != 0 {
		return fmt.Sprintf("int:%d", interior)
	}
	return fmt.Sprintf("%d:%d", int(math.Floor(x/60)), int(math.Floor(y/60)))
}

func inventoryScene(jpg []byte, place string, indoors bool) {
	s := currentWorld()
	if s == nil {
		return
	}
	key := spotKey(s.Player.X, s.Player.Y, s.Player.Interior)
	invMu.Lock()
	inv := invs[key]
	if invBusy || (inv != nil && time.Since(inv.At) < 4*time.Minute && len(inv.Items) >= 20) {
		invMu.Unlock()
		return
	}
	invBusy = true
	var known []string
	if inv != nil {
		for _, it := range inv.Items {
			known = append(known, it.Name)
		}
	}
	invMu.Unlock()
	defer func() { invMu.Lock(); invBusy = false; invMu.Unlock() }()
	prompt := renderPrompt("omnisight_items", map[string]any{"Place": place, "Indoors": indoors, "Known": strings.Join(known, ", ")})
	out, err := chat("vision", []Msg{{Role: "user", Content: []Part{
		{Type: "text", Text: prompt},
		{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpg)}},
	}}}, "Omnisight items")
	if err != nil {
		return
	}
	var r struct {
		Items []SceneItem `json:"items"`
		Signs []string    `json:"signs"`
	}
	m := jsonObjRe.FindString(out)
	if m == "" || json.Unmarshal([]byte(m), &r) != nil {
		return
	}
	invMu.Lock()
	if inv == nil {
		inv = &sceneInv{}
		invs[key] = inv
	}
	have := map[string]int{}
	for i, it := range inv.Items {
		have[strings.ToLower(it.Name)] = i
	}
	for _, it := range r.Items {
		it.Name = strings.TrimSpace(it.Name)
		if it.Name == "" {
			continue
		}
		if i, ok := have[strings.ToLower(it.Name)]; ok {
			if it.Price != "" {
				inv.Items[i].Price = it.Price
			}
			continue
		}
		if len(inv.Items) < 60 {
			have[strings.ToLower(it.Name)] = len(inv.Items)
			inv.Items = append(inv.Items, it)
		}
	}
	for _, sg := range r.Signs {
		if sg = strings.TrimSpace(sg); sg != "" && !containsStr(inv.Signs, sg) && len(inv.Signs) < 20 {
			inv.Signs = append(inv.Signs, sg)
		}
	}
	inv.At, inv.Place = time.Now(), place
	n := len(inv.Items)
	invMu.Unlock()
	publish("omnisight", "Omnisight", fmt.Sprintf("%d things listed around %s", n, place), nil)
}

// sceneItemsFor: what an NPC standing here knows is around them (for prompts).
func sceneItemsFor(id string) string {
	s := currentWorld()
	if s == nil {
		return ""
	}
	x, y, in := s.Player.X, s.Player.Y, s.Player.Interior
	if p, ok := s.ped(id); ok {
		x, y = p.X, p.Y
		if p.Int != nil && *p.Int > 0 {
			in = *p.Int
		}
		if math.Hypot(p.X-s.Player.X, p.Y-s.Player.Y) > 90 {
			in = 0
		}
	}
	invMu.Lock()
	defer invMu.Unlock()
	inv := invs[spotKey(x, y, in)]
	if inv == nil || len(inv.Items) == 0 {
		return ""
	}
	var b strings.Builder
	var buy, rest []string
	for _, it := range inv.Items {
		t := it.Name
		if it.What != "" {
			t += " (" + it.What + ")"
		}
		if it.Price != "" {
			t += " " + it.Price
		}
		if it.Use == "buy" || it.Use == "rent" || it.Price != "" {
			buy = append(buy, t+" ["+firstNonEmpty(it.Use, "buy")+"]")
		} else {
			rest = append(rest, t)
		}
	}
	if len(buy) > 0 {
		b.WriteString("For sale or rent here: " + strings.Join(buy, "; ") + ".\n")
	}
	if len(rest) > 0 {
		b.WriteString("Around you: " + strings.Join(rest, "; ") + ".\n")
	}
	if len(inv.Signs) > 0 {
		b.WriteString("Signs you can see: " + strings.Join(inv.Signs, " | ") + ".\n")
	}
	return strings.TrimSpace(b.String())
}

func sceneInventoryStatus() []map[string]any {
	invMu.Lock()
	defer invMu.Unlock()
	var out []map[string]any
	for k, v := range invs {
		out = append(out, map[string]any{"spot": k, "place": v.Place, "items": v.Items, "signs": v.Signs, "at": v.At})
	}
	return out
}
