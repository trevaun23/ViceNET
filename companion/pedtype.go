package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Ped types (1.14). GTA VI has no GET_PED_TYPE; what a ped is shows in its model name, e.g.
// a_m_m_aa_corporate_formal_mixed_high_00 = ambient (a), male (m), middle-aged (m), all areas (aa), corporate
// style, formal clothes, high wealth. The game identifies models by 64-bit keys; ViceNet asks the game itself
// for the key of each known model name (_GET_SCRIPT_HASH_KEY_64 via ViceNet.asi's MHASH) and maps them back.
// Model names: GTA VI's public name list (openrage's vocabulary, the ambient/service/gang/unique ones below),
// plus the built-in list (pedmodels_data.txt, from Kerosene's peds.txt) and your own pedmodels.txt when present (category|name or a name per line).

var embeddedPedModels = []string{
	"a_f_x_aa_activewear_casual_mixed_low_00 a_f_x_aa_activewear_casual_mixed_mid_00 a_f_x_aa_activewear_sport_mixed_mid_00 a_f_x_aa_genpoppoorrural_mixed_mixed_low_ 00 a_f_x_aa_genpoppoorrural_mixed_mixed_low_01",
	"a_f_x_aa_genpoppoorrural_mixed_mixed_low_02 a_f_x_aa_trailerpark_mixed_mixed_low_00 a_f_x_aa_urbanredneck_mixed_m ixed_mid_00 a_f_x_aa_vagrant_mixed_mixed_low_00 a_m_x_aa_activewear_casual_mixed_low_00",
	"a_m_x_aa_activewear_casual_mixed_mid_00 a_m_x_aa_activewear_sport_mixed_ mid_00 a_m_x_aa_trailerpark_mixed_mixed_low_00 a_m_x_aa_urbanredneck_mixed_mixed_mid_00 a_m_x_aa_vagrant_mixed_mixed_low_00",
	"a_m_x_aa_vicecityphony_mixed_mixed_m id_00 a_m_x_aa_vicecityphony_sports_mixed_mid_00 g_m_m_fap_00 g_m_m_fap_01 g_m_m_fap_02",
	"g_m_m_finalchapter_00 g_m_m_finalchapter_grd_00 g_m_m_finalchapter_ldr_0 0 g_m_m_koltandassoc_00 g_m_m_koltandassoc_grd_00",
	"g_m_m_koltandassoc_ldr_00 s_m_x_aa_coastguardtacticallight_00 s_m_x_aa_emt_00 s_m_x_aa_ltf_00 u_f_o_prolo_stef anie",
	"u_f_o_prolo_stefanie_head_fr1_afr_000_o_full_lod u_f_o_prolo_stefanie_head_fr1_afr_000_o_full_lod1 u_f_o_prolo_stefanie_head_fr1_afr_000_o_full_lod2 u_f_o_ prolo_stefanie_head_fr1_afr_000_o_full_lod3 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_base_full",
	"u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_no n_non_m_base_full_lod1 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_base_full_lod2 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_base_ful l_lod3 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_cap",
	"u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_cap_lod1 u_f_o_up_rhonda_hairpixie_ fr1_000_straight_l04_non_non_m_cap_lod2 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_cap_lod3 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non _m_details",
	"u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_details_lod1 u_f_o_up_rhonda_hairpixie_fr1_000_straight_l04_non_non_m_details_lod2 u_f_o_up_ rhonda_hairpixie_fr1_000_straight_l04_non_non_m_details_lod3 u_f_o_up_rhonda_head_fr1_cau_000_o_full_lod u_f_o_up_rhonda_head_fr1_cau_000_o_full_lod1",
	"u_f_o_up_r honda_head_fr1_cau_000_o_full_lod2 u_f_o_up_rhonda_head_fr1_cau_000_o_full_lod3 u_m_m_chart_bachelor_head_mr1_cau_000_m_full_lod u_m_m_chart_bachelor_head_mr1_c au_000_m_full_lod1",
	"u_m_m_chart_bachelor_head_mr1_cau_000_m_full_lod2 u_m_m_chart_bachelor_head_mr1_cau_000_m_full_lod3 u_m_m_chart_bestman_head_mr1_cau_000_m_fu ll_lod u_m_m_chart_bestman_head_mr1_cau_000_m_full_lod1 u_m_m_chart_bestman_head_mr1_cau_000_m_full_lod2",
	"u_m_m_chart_bestman_head_mr1_cau_000_m_full_lod3 u_m_m_ clint_hairreceding_mr1_000_straight_l05_non_sb_m_base u_m_m_clint_hairreceding_mr1_000_straight_l05_non_sb_m_base_lod1 u_m_m_clint_hairreceding_mr1_000_straight _l05_non_sb_m_base_lod2",
	"u_m_m_clint_hairreceding_mr1_000_straight_l05_non_sb_m_base_lod3 u_m_m_clint_hairreceding_mr1_000_straight_l05_non_sb_m_top u_m_m_clint_ hairreceding_mr1_000_straight_l05_non_sb_m_top_lod1 u_m_m_clint_hairreceding_mr1_000_straight_l05_non_sb_m_top_lod2 u_m_m_clint_hairreceding_mr1_000_straight_l0",
	"5_non_sb_m_top_lod3 u_m_m_clint_head_mr1_cau_000_m_full_lod u_m_m_clint_head_mr1_cau_000_m_full_lod2 u_m_m_clint_head_mr1_cau_000_m_full_lod3 u_m_m_deal_dook_he ad_mr1_afr_000_m_full_lod",
	"u_m_m_deal_dook_head_mr1_afr_000_m_full_lod2 u_m_m_deal_dook_head_mr1_afr_000_m_full_lod3 u_m_m_drbill_head_mr1_cau_000_m_full_lod u_m _m_drbill_head_mr1_cau_000_m_full_lod1 u_m_m_drbill_head_mr1_cau_000_m_full_lod2",
	"u_m_m_drbill_head_mr1_cau_000_m_full_lod3 u_m_m_dunk_head_mr1_cau_000_m_full_lo d u_m_m_dunk_head_mr1_cau_000_m_full_lod1 u_m_m_dunk_head_mr1_cau_000_m_full_lod2 u_m_m_dunk_head_mr1_cau_000_m_full_lod3",
	"u_m_m_farm_monster_man_head_mr1_cau_00 2_m_full_lod u_m_m_farm_monster_man_head_mr1_cau_002_m_full_lod2 u_m_m_farm_monster_man_head_mr1_cau_002_m_full_lod3 u_m_m_raymond_hairdreadlocks_mr1_000_braide d_l08_non_sb_n_fade",
	"u_m_m_raymond_hairdreadlocks_mr1_000_braided_l08_non_sb_n_fade_lod1 u_m_m_raymond_hairdreadlocks_mr1_000_braided_l08_non_sb_n_fade_lod2 u_m_ m_raymond_hairdreadlocks_mr1_000_braided_l08_non_sb_n_fade_lod3 u_m_m_raymond_hairdreadlocks_mr1_000_braided_l08_non_sb_n_tie u_m_m_tower_able_00",
	"u_m_m_tower_ab le_00_bearddutch_mr1_000_curly_l05_n_details u_m_m_tower_able_00_bearddutch_mr1_000_curly_l05_n_details_lod1 u_m_m_tower_able_00_bearddutch_mr1_000_curly_l05_n_ details_lod2 u_m_m_tower_able_00_bearddutch_mr1_000_curly_l05_n_details_lod3",
	"u_m_m_tower_able_00_bearddutch_mr1_000_curly_l05_n_main u_m_m_tower_able_00_bearddu tch_mr1_000_curly_l05_n_main_lod1 u_m_m_tower_able_00_bearddutch_mr1_000_curly_l05_n_main_lod2 u_m_m_tower_able_00_bearddutch_mr1_000_curly_l05_n_main_lod3 u_m_",
	"m_tower_able_00_head_mo1_afr_000_m_eyelashes_full_lod1 u_m_m_tower_able_00_head_mo1_afr_000_m_eyelashes_full_lod2 u_m_m_tower_able_00_head_mo1_afr_000_m_eyelash es_full_lod3 u_m_m_tower_able_00_head_mo1_afr_000_m_full_lod u_m_m_tower_able_00_head_mo1_afr_000_m_full_lod1",
	"u_m_m_tower_able_00_head_mo1_afr_000_m_full_lod2 u _m_m_tower_able_00_head_mo1_afr_000_m_full_lod3 u_m_m_tower_raymond u_m_m_tower_raymond_head_mr1_afr_000_m_eyelashes_full_lod1 u_m_m_tower_raymond_head_mr1_afr_",
	"000_m_eyelashes_full_lod2 u_m_m_tower_raymond_head_mr1_afr_000_m_eyelashes_full_lod3 u_m_m_tower_raymond_head_mr1_afr_000_m_full_lod u_m_m_tower_raymond_head_mr 1_afr_000_m_full_lod1 u_m_m_tower_raymond_head_mr1_afr_000_m_full_lod2",
	"u_m_m_tower_raymond_head_mr1_afr_000_m_full_lod3 u_m_o_vern_hairponytail_mr1_000_wavy_l08 _non_sb_m_band u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_base u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_base2 u_m_o_vern_hairponytail_mr1_000_wa",
	"vy_l08_non_sb_m_base2_lod1 u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_base2_lod2 u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_base2_lod3 u_m_o_vern_ hairponytail_mr1_000_wavy_l08_non_sb_m_base_lod1 u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_base_lod2",
	"u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_b ase_lod3 u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_details u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_details2 u_m_o_vern_hairponytail_mr1_000_wa vy_l08_non_sb_m_details2_lod1",
	"u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_details2_lod2 u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_details2_lod3 u_ m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_details_lod1 u_m_o_vern_hairponytail_mr1_000_wavy_l08_non_sb_m_details_lod2 u_m_o_vern_hairponytail_mr1_000_wavy",
	"_l08_non_sb_m_details_lod3",
}

type modelInfo struct {
	Name, Category string
}

var (
	modelMu     sync.Mutex
	modelByKey  = map[string]modelInfo{} // model key (16 hex, upper) -> name
	modelNames  []modelInfo
	modelState  = "not started"
	modelLoaded bool
)

func normKey(k string) string {
	k = strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(k, "0x"), "0X"))
	for len(k) < 16 {
		k = "0" + k
	}
	return k
}

func loadModelNames() {
	modelMu.Lock()
	defer modelMu.Unlock()
	if modelLoaded {
		return
	}
	modelLoaded = true
	seen := map[string]bool{}
	add := func(name, cat string) {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || seen[name] || strings.ContainsAny(name, " ,\t") {
			return
		}
		seen[name] = true
		modelNames = append(modelNames, modelInfo{name, cat})
	}
	// your own pedmodels.txt (extra names) first, then the list built into ViceNet.exe (1.15.2: no Kerosene needed)
	sources := []io.Reader{strings.NewReader(pedModelsData)}
	if f, err := os.Open(filepath.Join(baseDir, "pedmodels.txt")); err == nil {
		defer f.Close()
		sources = []io.Reader{f, strings.NewReader(pedModelsData)}
	}
	for _, src := range sources {
		sc := bufio.NewScanner(src)
		for sc.Scan() {
			l := strings.TrimSpace(sc.Text())
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			cat, name := "", l
			if i := strings.Index(l, "|"); i >= 0 {
				cat, name = l[:i], l[i+1:]
			}
			add(name, cat)
		}
	}
	for _, line := range embeddedPedModels {
		for _, n := range strings.Fields(line) {
			add(n, "")
		}
	}
	add("player_story000_00", "Player & Protagonists")
	// keys learned before (the hash never changes)
	if b, err := os.ReadFile(filepath.Join(baseDir, "model_keys.json")); err == nil {
		var m map[string]modelInfo
		if json.Unmarshal(b, &m) == nil {
			modelByKey = m
		}
	}
}

// resolveModelKeys: every known model name's 64-bit key, computed here (MurmurHash3 x64, like the game; see
// runtimedata.go). No game calls (1.15; 1.14 asked the game for each one).
func resolveModelKeys() {
	loadModelNames()
	modelMu.Lock()
	for _, m := range modelNames {
		modelByKey[modelKeyOf(m.Name)] = m
	}
	modelState = fmt.Sprintf("%d model names known", len(modelByKey))
	modelMu.Unlock()
	npcMu.Lock()
	for _, n := range npcs {
		if n.ModelName == "" && n.ModelKey != "" {
			n.ModelName = modelNameForLocked(n.ModelKey)
			if t := pedTypeText(n.ModelName, n.Male, n.Group, n.PopType); t != "" {
				n.PedType = t
			}
		}
	}
	npcMu.Unlock()
}

func mhash(names []string) ([]string, error) {
	req, ch := newReq()
	sendCmd("MHASH", req, strings.Join(names, ","))
	b, err := awaitReply(req, ch, 5*time.Second)
	if err != nil {
		return nil, err
	}
	var r struct {
		K []string `json:"k"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.K, nil
}

func modelNameFor(mk string) string {
	modelMu.Lock()
	defer modelMu.Unlock()
	return modelNameForLocked(mk)
}

func modelNameForLocked(mk string) string {
	if strings.Trim(mk, "0") == "" {
		return ""
	}
	return modelByKey[normKey(mk)].Name
}

func modelCategory(name string) string {
	modelMu.Lock()
	defer modelMu.Unlock()
	for _, m := range modelByKey {
		if m.Name == name {
			return m.Category
		}
	}
	return ""
}

var popTypes = map[int]string{1: "permanent", 2: "parked", 3: "patrol", 4: "scenario", 5: "ambient", 6: "permanent", 7: "mission", 8: "replay", 9: "cached", 10: "tool"}

// PedProfile: what a model name says about the person.
type PedProfile struct {
	Kind, Gender, Age, Style, Outfit, Wealth string
}

func parseModelName(name string) PedProfile {
	var pp PedProfile
	f := strings.Split(strings.ToLower(name), "_")
	if len(f) < 3 {
		return pp
	}
	switch f[0] {
	case "a":
		pp.Kind = "ambient civilian"
	case "s":
		pp.Kind = "service worker / uniformed"
	case "g":
		pp.Kind = "gang member"
	case "u":
		pp.Kind = "unique character"
	case "cs", "csb", "ig":
		pp.Kind = "story character"
	case "player":
		pp.Kind = "protagonist"
	}
	switch f[1] {
	case "m":
		pp.Gender = "male"
	case "f":
		pp.Gender = "female"
	}
	rest := f[2:]
	if len(rest) > 0 && len(rest[0]) == 1 {
		switch rest[0] {
		case "y":
			pp.Age = "young"
		case "m":
			pp.Age = "middle-aged"
		case "o":
			pp.Age = "older"
		}
		rest = rest[1:]
	}
	if len(rest) > 0 && len(rest[0]) == 2 {
		rest = rest[1:] // area code (aa = all areas)
	}
	// trailing variant number, wealth
	if len(rest) > 0 {
		if _, err := fmt.Sscanf(rest[len(rest)-1], "%d", new(int)); err == nil {
			rest = rest[:len(rest)-1]
		}
	}
	if len(rest) > 0 {
		switch rest[len(rest)-1] {
		case "low", "mid", "high":
			pp.Wealth = rest[len(rest)-1]
			rest = rest[:len(rest)-1]
		}
	}
	var words []string
	for _, w := range rest {
		if w != "mixed" && w != "" {
			words = append(words, w)
		}
	}
	if len(words) > 0 {
		pp.Style = words[0]
	}
	if len(words) > 1 {
		pp.Outfit = strings.Join(words[1:], " ")
	}
	return pp
}

// pedTypeText: "ambient civilian · male · middle-aged · corporate (formal) · wealth high · ambient"
func pedTypeText(model string, male bool, group string, pop int) string {
	var p []string
	if model != "" {
		pp := parseModelName(model)
		for _, x := range []string{pp.Kind, pp.Gender, pp.Age} {
			if x != "" {
				p = append(p, x)
			}
		}
		if pp.Style != "" {
			st := pp.Style
			if pp.Outfit != "" {
				st += " (" + pp.Outfit + ")"
			}
			p = append(p, st)
		}
		if pp.Wealth != "" {
			p = append(p, "wealth "+pp.Wealth)
		}
		if c := modelCategory(model); c != "" && pp.Kind == "" {
			p = append(p, strings.ToLower(c))
		}
	} else {
		switch g := groupText(group); {
		case g != "":
			p = append(p, g)
		case strings.HasPrefix(group, "CIV"):
			p = append(p, "civilian")
		case group != "":
			p = append(p, strings.ToLower(group))
		}
		if male {
			p = append(p, "male")
		} else {
			p = append(p, "female")
		}
	}
	if t := popTypes[pop]; t != "" {
		p = append(p, "spawned as "+t)
	}
	return strings.Join(p, " · ")
}

func modelStatus() string {
	modelMu.Lock()
	defer modelMu.Unlock()
	return modelState
}

//go:embed pedmodels_data.txt
var pedModelsData string
