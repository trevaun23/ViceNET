package main

import (
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// (2.1.23) Game Assets > Clothing: every clothing piece the game has, by its id (the 8 hex digits Hot-CofVIe's
// menu shows), with its category, name and style (English and Brazilian Portuguese).
//   - gamedata\runtime\items\clothing.tsv: item, category, name_en, style_en, name_br, style_br (4,859 pieces)
//   - gamedata\runtime\items\clothing_names.tsv: Hot-CofVIeNet's names (<id> <tab> <description>, # comments);
//     a piece named there that the list doesn't have is added, and a different name is shown as the menu's name.
//     A clothing_names.tsv next to ViceNet.exe (your own, from http://127.0.0.1:5140/clothing) is read last and wins.

type clothingItem struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Name     string `json:"name"`
	Style    string `json:"style"`
	NameBR   string `json:"name_br,omitempty"`
	StyleBR  string `json:"style_br,omitempty"`
	MenuName string `json:"menu_name,omitempty"` // Hot-CofVIeNet's name, when it isn't "<name>, <style>"
}

var (
	clothOnce sync.Once
	clothList []clothingItem
)

func clothingItems() []clothingItem {
	clothOnce.Do(func() {
		by := map[string]*clothingItem{}
		dir := runtimeDataDir()
		if dir != "" {
			readTSV(filepath.Join(dir, "items", "clothing.tsv"), func(c []string) {
				if len(c) < 4 || len(c[0]) != 8 {
					return
				}
				it := &clothingItem{ID: strings.ToUpper(c[0]), Category: c[1], Name: c[2], Style: c[3]}
				if len(c) >= 6 {
					it.NameBR, it.StyleBR = c[4], c[5]
				}
				if len(it.Category) == 8 && strings.Trim(strings.ToUpper(it.Category), "0123456789ABCDEF") == "" {
					it.Category = "Other (category " + it.Category + ")" // the game's category id, no name for it
				}
				by[it.ID] = it
			})
		}
		names := func(p string) {
			readTSV(p, func(c []string) {
				if len(c) < 2 || strings.HasPrefix(c[0], "#") {
					return
				}
				id, d := strings.ToUpper(strings.TrimSpace(c[0])), strings.TrimSpace(c[1])
				if len(id) != 8 || d == "" {
					return
				}
				it := by[id]
				if it == nil {
					it = &clothingItem{ID: id, Category: "Named in Hot-CofVIeNet"}
					by[id] = it
				}
				full := it.Name
				if it.Style != "" {
					full += ", " + it.Style
				}
				if d != full {
					it.MenuName = d
				}
			})
		}
		if dir != "" {
			names(filepath.Join(dir, "items", "clothing_names.tsv"))
		}
		names(filepath.Join(baseDir, "clothing_names.tsv"))
		for _, it := range by {
			clothList = append(clothList, *it)
		}
		sort.Slice(clothList, func(i, j int) bool { return clothList[i].ID < clothList[j].ID })
	})
	return clothList
}

// clothingName: a piece's name for prompts and pages ("Leonida Cocktail T-Shirt, Light Blue"), "" when unknown.
func clothingName(id string) string {
	id = strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(id, "0x"), "0X"))
	l := clothingItems()
	i := sort.Search(len(l), func(i int) bool { return l[i].ID >= id })
	if i < len(l) && l[i].ID == id {
		if l[i].MenuName != "" {
			return l[i].MenuName
		}
		if l[i].Style != "" {
			return l[i].Name + ", " + l[i].Style
		}
		return l[i].Name
	}
	return ""
}

func webClothing(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fw/clothing", func(w http.ResponseWriter, r *http.Request) { ok(w, clothingItems()) })
}
