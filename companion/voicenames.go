package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Voice names (2.0.32): a voice's name says a lot - "femaleyoungeager_en_us", "femaleuniquedelphine_en_us",
// "Marcus - deep narrator". The words female/male (woman, man...), a first name (Maven, Delphine: women) and a
// locale code (en_us: American) are far better signs of who the voice is than its pitch, so the catalogue goes by
// them first. And ViceNet names its own voices the same way: ViceNet_female_<words>_en_us.

type nameHint struct {
	Sex    string   // "male", "female" or ""
	Accent string   // "American (en_US)", "British (en_GB)"... or ""
	Locale string   // "en_us"
	Words  []string // descriptive words found in the name (young, deep, raspy...)
	Why    string   // what decided the sex
}

var localeAccents = map[string]string{
	"en_us": "American", "en_gb": "British", "en_uk": "British", "en_au": "Australian", "en_ca": "Canadian",
	"en_in": "Indian English", "en_ie": "Irish", "en_za": "South African", "en_nz": "New Zealand", "en_sc": "Scottish",
	"en_jm": "Jamaican", "es_mx": "Mexican Spanish", "es_es": "Castilian Spanish", "es_us": "US Spanish", "es_co": "Colombian Spanish",
	"es_cu": "Cuban Spanish", "es_pr": "Puerto Rican Spanish", "es_419": "Latin American Spanish", "pt_br": "Brazilian Portuguese",
	"pt_pt": "European Portuguese", "fr_fr": "French", "fr_ca": "Québécois French", "de_de": "German", "it_it": "Italian",
	"ja_jp": "Japanese", "zh_cn": "Mandarin Chinese", "ko_kr": "Korean", "ru_ru": "Russian", "nl_nl": "Dutch", "pl_pl": "Polish",
	"hi_in": "Hindi", "ar_sa": "Arabic", "tr_tr": "Turkish", "ht_ht": "Haitian Creole",
}

var nameAccentWords = map[string]string{
	"american": "American", "british": "British", "english": "British", "australian": "Australian", "aussie": "Australian",
	"irish": "Irish", "scottish": "Scottish", "southern": "Southern US", "texan": "Texan", "newyork": "New York", "brooklyn": "New York",
	"bronx": "New York", "jamaican": "Jamaican", "cuban": "Miami Cuban", "latina": "Latina", "latino": "Latino", "mexican": "Mexican",
	"puertorican": "Puerto Rican", "haitian": "Haitian", "indian": "Indian", "french": "French", "german": "German",
	"italian": "Italian", "russian": "Russian", "canadian": "Canadian", "bostonian": "Boston", "boston": "Boston", "cajun": "Cajun",
	"midwest": "Midwestern", "californian": "Californian", "valley": "Valley girl", "miami": "Miami",
}

var descWords = []string{"young", "teen", "old", "elderly", "senior", "mature", "middleaged", "eager", "calm", "deep", "raspy",
	"gravelly", "warm", "bright", "soft", "energetic", "gruff", "smooth", "husky", "sultry", "cheerful", "serious", "confident",
	"nervous", "tough", "sweet", "playful", "breathy", "nasal", "booming", "gentle", "bubbly", "sassy", "laidback", "chill",
	"authoritative", "friendly", "sleepy", "excited", "angry", "seductive", "flirty", "street", "posh", "narrator", "whisper"}

// first names (4+ letters; matched inside run-together names too) - not exhaustive, the common ones and those
// TTS voice libraries use
var femaleNames = strings.Fields(`maven delphine olivia emma ava sophia isabella mia amelia harper evelyn abigail emily elizabeth
sofia avery ella scarlett grace chloe victoria riley aria lily aubrey zoey penelope lillian addison layla natalie camila hannah
brooklyn zoe nora leah savannah audrey claire eleanor skylar ellie samantha stella paisley violet mila allison alexa anna hazel
aaliyah ariana lucy caroline sarah genesis kennedy sadie gabriella madelyn adeline maya autumn aurora piper hailey arianna kaylee
ruby serenity eva naomi nevaeh alice luna bella quinn lydia peyton melanie kylie aubree mackenzie katherine jasmine jessica
ashley amanda jennifer stephanie nicole melissa michelle kimberly rachel rebecca laura heather megan amber danielle brittany
tiffany crystal vanessa monica veronica valentina lucia lourdes milagros yaneisy esperanza marisol rosa maria carmen elena
isabel gloria teresa juana luisa ximena daniela mariana fernanda paola andrea alejandra catalina natalia valeria renata
jade jordyn tasha keisha shanice ebony tamika latoya imani nia aisha kiara destiny diamond precious janelle tiana dominique
bianca giselle selena serena tatiana yolanda priscilla beatrice charlotte josephine margaret dorothy helen ruth betty doris
gladys mildred agnes edith florence martha frances judith joyce diane debra donna sandra carol susan karen nancy linda
barbara patricia deborah sharon cynthia kathleen angela brenda pamela christine janet catherine maureen colleen kendra
alexis brianna jocelyn trinity sierra raven ivy willow aspen harmony melody rhapsody tamsin freya ingrid astrid sigrid
yuki sakura hana aiko mei ling xiu priya ananya divya kavya zara amara nadia leila yasmin fatima anya katya olga svetlana
irina natasha daisy rose poppy iris lilac heidi greta liesel margot colette juliette amelie celine elodie josie maeve
siobhan aoife niamh roisin fiona kirsty morag shona eilidh bonnie jolene loretta dolly reba tammy wanda yamilet nayeli
liliana yesenia graciela adriana esmeralda guadalupe consuelo dulce perla rocio araceli`)

var maleNames = strings.Fields(`liam noah oliver elijah james william benjamin lucas henry alexander mason michael ethan daniel
jacob logan jackson levi sebastian mateo jack owen theodore aiden samuel joseph john david wyatt matthew luke asher carter
julian grayson leo jayden gabriel isaac lincoln anthony hudson dylan ezra thomas charles christopher jaxon maverick josiah
isaiah andrew elias joshua nathan caleb ryan adrian miles eli nolan christian aaron cameron ezekiel colton luca landon hunter
jonathan santiago axel easton cooper jeremiah angel roman connor jameson robert greyson jordan ian carson jaxson leonardo
nicholas dominic austin everett brooks xavier kai jose parker adam jace wesley kayden silas bennett declan waylon weston
evan emmett micah ryder beau damian brayden gael rowan harrison bryson sawyer amir kingston jason giovanni vincent ayden chase
myles diego nathaniel legend jonah river tyler cole braxton george milo zachary ashton luis jasper kaiden adriel gavin bentley
calvin zion juan maxwell kaleb malachi carlos jesus antonio marcus derek travis brandon justin kevin brian steven timothy
richard kenneth gregory raymond frank patrick dennis jerry walter peter harold douglas arthur gerald russell bobby victor
martin ernest philip craig shawn clarence curtis darnell deshawn tyrone jamal terrence reggie andre malik darius marquis
cedric lamar dwayne rashad tremaine kareem jermaine leroy alonzo alejandro andres eduardo fernando francisco javier jorge
manuel miguel pedro rafael ramon ricardo roberto sergio enrique esteban hector ignacio julio lorenzo marco mario nestor
orlando pablo raul salvador tomas ulises yoel yandel reinaldo rodrigo gustavo armando arturo alberto cesar emilio felipe
gonzalo hugo joaquin osvaldo octavio horacio hiroshi takeshi kenji haruto akira ravi arjun vikram rohan dmitri ivan sergei
nikolai boris viktor hans klaus dieter jurgen pierre jacques henri laurent sean liam patrick declan cian ronan fergus angus
hamish callum alistair duncan bubba cletus earl dale wade clint buck hank jebediash quentin desmond marlon reyes vargas
pruitt boone tanner sutton baker cody chad dennis booker pedro wesner terrence leroy fernando`)

var femaleSet, maleSet map[string]bool
var localeRe = regexp.MustCompile(`(?i)(?:^|[^a-z])([a-z]{2})[_-]([a-z]{2,3}|419)(?:$|[^a-z])`)

func init() {
	femaleSet, maleSet = map[string]bool{}, map[string]bool{}
	for _, n := range femaleNames {
		femaleSet[n] = true
	}
	for _, n := range maleNames {
		if !femaleSet[n] {
			maleSet[n] = true
		}
	}
}

// voiceNameHints: what a voice's name (and the provider's description) say about it.
func voiceNameHints(name string) nameHint {
	var h nameHint
	low := strings.ToLower(name)
	if m := localeRe.FindStringSubmatch(low); m != nil {
		code := m[1] + "_" + m[2]
		if a, ok := localeAccents[code]; ok {
			h.Locale = code
			h.Accent = a + " (" + m[1] + "_" + strings.ToUpper(m[2]) + ")"
		}
	}
	squash := regexp.MustCompile(`[^a-z]+`).ReplaceAllString(low, " ")
	joined := strings.ReplaceAll(squash, " ", "")
	if h.Accent == "" {
		for w, a := range nameAccentWords {
			if strings.Contains(joined, w) {
				h.Accent = a
				break
			}
		}
	}
	// sex: the words first (female before male: "female" contains "male")
	switch {
	case strings.Contains(joined, "female") || strings.Contains(joined, "woman") || strings.Contains(joined, "girl") || strings.Contains(joined, "lady") || containsWord(squash, "her"):
		h.Sex, h.Why = "female", "the name says female"
	case regexp.MustCompile(`(^|[^e])male`).MatchString(joined) || containsWord(squash, "man") || containsWord(squash, "guy") || containsWord(squash, "boy") || containsWord(squash, "dude"):
		h.Sex, h.Why = "male", "the name says male"
	}
	if h.Sex == "" {
		if sx, who := llmSexOf(name); sx != "" { // (2.0.33) the Meta model read the names in it
			h.Sex, h.Why = sx, "a "+map[bool]string{true: "man", false: "woman"}[sx == "male"]+"'s name ("+who+")"
		}
	}
	if h.Sex == "" {
		// a first name: whole words first, then names of 5+ letters inside run-together names
		var fem, mal []string
		for _, w := range strings.Fields(squash) {
			if femaleSet[w] {
				fem = append(fem, w)
			} else if maleSet[w] {
				mal = append(mal, w)
			}
		}
		if len(fem) == 0 && len(mal) == 0 {
			for n := range femaleSet {
				if len(n) >= 5 && strings.Contains(joined, n) {
					fem = append(fem, n)
				}
			}
			for n := range maleSet {
				if len(n) >= 5 && strings.Contains(joined, n) {
					mal = append(mal, n)
				}
			}
		}
		switch {
		case len(fem) > 0 && len(mal) == 0:
			sort.Strings(fem)
			h.Sex, h.Why = "female", "a woman's name ("+strings.Title(fem[0])+")"
		case len(mal) > 0 && len(fem) == 0:
			sort.Strings(mal)
			h.Sex, h.Why = "male", "a man's name ("+strings.Title(mal[0])+")"
		}
	} else {
		// both: the sex word decides; a name in it still counts for the record
		for _, w := range strings.Fields(squash) {
			if femaleSet[w] || maleSet[w] {
				h.Why += ", " + strings.Title(w)
			}
		}
	}
	for _, w := range descWords {
		if strings.Contains(joined, w) && !(w == "old" && strings.Contains(joined, "bold")) {
			h.Words = append(h.Words, w)
		}
	}
	return h
}

func containsWord(s, w string) bool {
	for _, f := range strings.Fields(s) {
		if f == w {
			return true
		}
	}
	return false
}

// viceNetVoiceName (2.0.32): how ViceNet names the voices it makes: ViceNet_<sex>_<a few words>_<locale>,
// e.g. ViceNet_female_young_raspy_vn0006_en_us (the locale from the accent: en_us for American and most of
// Vice City).
func viceNetVoiceName(male bool, words []string, tag, accent string) string {
	sex := map[bool]string{true: "male", false: "female"}[male]
	var parts []string
	parts = append(parts, "ViceNet", sex)
	for _, w := range words {
		w = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(w), "")
		if w != "" && len(parts) < 5 {
			parts = append(parts, w)
		}
	}
	if t := regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(tag, ""); t != "" {
		parts = append(parts, strings.ToLower(t))
	}
	parts = append(parts, localeFor(accent))
	return strings.Join(parts, "_")
}

// localeFor: a locale code for an accent label (en_us when nothing else fits).
func localeFor(accent string) string {
	a := strings.ToLower(accent)
	for code, name := range localeAccents {
		if a != "" && strings.Contains(a, strings.ToLower(name)) {
			return code
		}
	}
	switch {
	case strings.Contains(a, "british") || strings.Contains(a, "london") || strings.Contains(a, "cockney"):
		return "en_gb"
	case strings.Contains(a, "cuban") || strings.Contains(a, "latin") || strings.Contains(a, "spanish") || strings.Contains(a, "mexican") || strings.Contains(a, "puerto"):
		return "es_us"
	case strings.Contains(a, "jamaica"):
		return "en_jm"
	case strings.Contains(a, "haiti"):
		return "ht_ht"
	}
	return "en_us"
}

// styleTags: the descriptive words of descWords that a style text uses (for voice names).
func styleTags(style string) []string {
	low := strings.ToLower(style)
	var out []string
	for _, w := range descWords {
		if strings.Contains(low, w) && len(out) < 2 {
			out = append(out, w)
		}
	}
	return out
}

// cloneVoiceName: the name of a clone ViceNet makes for a voice reference (npc:<key> or game:<voice hash>),
// with the sex of the people who have it.
func cloneVoiceName(sk string) string {
	male, known := true, false
	switch {
	case strings.HasPrefix(sk, "npc:"):
		if n, ok := personaByKey(strings.TrimPrefix(sk, "npc:")); ok {
			male, known = n.Male, true
		}
	case strings.HasPrefix(sk, "game:"):
		h := strings.TrimPrefix(sk, "game:")
		m, f := 0, 0
		for _, n := range allNPCs() {
			if voiceHex(n) == h {
				if n.Male {
					m++
				} else {
					f++
				}
			}
		}
		if m+f > 0 {
			male, known = m >= f, true
		}
	}
	tag := sk[strings.Index(sk, ":")+1:]
	if len(tag) > 12 {
		tag = tag[len(tag)-12:]
	}
	if !known {
		return "ViceNet_voice_clone_" + strings.ToLower(regexp.MustCompile(`[^A-Za-z0-9]+`).ReplaceAllString(tag, "")) + "_en_us"
	}
	return viceNetVoiceName(male, []string{"clone"}, tag, "")
}

// ---- (2.0.33) the Meta model reads the names too: for each voice name, the human first names in it (also
// run-together, "femaleuniquedelphine") and whether each is a man's or a woman's name. Cached by name; used when
// the words female/male aren't in the name.

var (
	llmNameMu  sync.Mutex
	llmNameSex = map[string]string{} // voice name (lower case) -> "male" | "female" | "" (no human name in it)
	llmNameWho = map[string]string{} // voice name -> the names found
)

func learnNameSexes(names []string) {
	var todo []string
	llmNameMu.Lock()
	seen := map[string]bool{}
	for _, n := range names {
		k := strings.ToLower(strings.TrimSpace(n))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if _, ok := llmNameSex[k]; !ok {
			todo = append(todo, n)
		}
	}
	llmNameMu.Unlock()
	if len(todo) == 0 || !roleUsable("meta") {
		return
	}
	for i := 0; i < len(todo); i += 40 {
		part := todo[i:min(i+40, len(todo))]
		var b strings.Builder
		for j, n := range part {
			fmt.Fprintf(&b, "%d. %s\n", j+1, n)
		}
		prompt := "These are names of text-to-speech voices (file names, often run together and with codes, like \"femaleuniquedelphine_en_us\" or \"csv_anjavoice\"). " +
			"For each, find any human first names inside it (Delphine, Maven, Anja, Marcus...) and say whether each name is a woman's or a man's name. " +
			"Ignore words that aren't names (female, unique, young, eager, voice, en_us...). Answer with JSON only, one entry per line number: " +
			"[{\"n\": 1, \"names\": [{\"name\": \"Delphine\", \"sex\": \"female\"}]}, {\"n\": 2, \"names\": []}]\n\n" + b.String()
		out, err := chatMin("meta", []Msg{{Role: "user", Content: prompt}}, "Voice names", 1500)
		if err != nil {
			logf("voice names (meta): %v", err)
			return
		}
		out = stripThinking(out)
		a, z := strings.Index(out, "["), strings.LastIndex(out, "]")
		if a < 0 || z <= a {
			continue
		}
		var res []struct {
			N     int `json:"n"`
			Names []struct {
				Name string `json:"name"`
				Sex  string `json:"sex"`
			} `json:"names"`
		}
		if json.Unmarshal([]byte(out[a:z+1]), &res) != nil {
			continue
		}
		llmNameMu.Lock()
		for _, r := range res {
			if r.N < 1 || r.N > len(part) {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(part[r.N-1]))
			f, m := 0, 0
			var who []string
			for _, x := range r.Names {
				switch strings.ToLower(x.Sex) {
				case "female", "woman", "f":
					f++
				case "male", "man", "m":
					m++
				}
				who = append(who, x.Name)
			}
			switch {
			case f > 0 && m == 0:
				llmNameSex[k] = "female"
			case m > 0 && f == 0:
				llmNameSex[k] = "male"
			default:
				llmNameSex[k] = ""
			}
			llmNameWho[k] = strings.Join(who, ", ")
		}
		llmNameMu.Unlock()
	}
}

// llmSexOf: what the Meta model found in this name ("" = nothing / not asked).
func llmSexOf(name string) (string, string) {
	llmNameMu.Lock()
	defer llmNameMu.Unlock()
	k := strings.ToLower(strings.TrimSpace(name))
	return llmNameSex[k], llmNameWho[k]
}
