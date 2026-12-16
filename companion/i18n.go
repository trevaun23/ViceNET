package main

// Languages (2.0.76). One setting, "language", chosen in step 1 of the Setup Wizard or at the top of the
// Dashboard:
//   - what NPCs say, text and think is written in it (a line added to the end of those AI requests);
//   - the dashboard and ViceNet's own text in the game (notices, the phone's titles, buttons and hints) are
//     machine-translated by your "meta" AI role the first time each piece of text is shown, then kept in
//     plugins\ViceNet\i18n\<code>.json (edit that file to correct a translation; it's never overwritten).
// English needs nothing: no requests, no file.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Lang struct {
	Code, Native, English string
}

// the 15 languages offered (code: what Whisper and Gemini TTS take)
var languages = []Lang{
	{"en", "English", "English"},
	{"es", "Español", "Spanish"},
	{"pt", "Português", "Portuguese"},
	{"fr", "Français", "French"},
	{"de", "Deutsch", "German"},
	{"it", "Italiano", "Italian"},
	{"ru", "Русский", "Russian"},
	{"zh", "中文（简体）", "Simplified Chinese"},
	{"ja", "日本語", "Japanese"},
	{"ko", "한국어", "Korean"},
	{"hi", "हिन्दी", "Hindi"},
	{"ar", "العربية", "Arabic"},
	{"tr", "Türkçe", "Turkish"},
	{"id", "Bahasa Indonesia", "Indonesian"},
	{"vi", "Tiếng Việt", "Vietnamese"},
}

// Qwen3-TTS's own language names (the ten it speaks); others: Auto
var qwenLangs = map[string]string{"en": "English", "zh": "Chinese", "ja": "Japanese", "ko": "Korean", "de": "German",
	"fr": "French", "ru": "Russian", "pt": "Portuguese", "es": "Spanish", "it": "Italian"}

func langByCode(code string) (Lang, bool) {
	for _, l := range languages {
		if l.Code == code {
			return l, true
		}
	}
	return Lang{}, false
}

func curLang() Lang {
	if l, ok := langByCode(C().Language); ok {
		return l
	}
	return languages[0]
}

// langNote: the line added to the end of AI requests whose output the player hears or reads ("" in English).
func langNote() string {
	l := curLang()
	if l.Code == "en" {
		return ""
	}
	return "\n\n(LANGUAGE: write everything that is said, texted, thought or narrated in " + l.English + " (" + l.Native +
		"). Keep names as they are, and keep any JSON keys, action names, tags and the exact reply format in English.)"
}

// withLang: msgs with langNote added to the last message (a copy; the prompt before it, and its cache, unchanged).
func withLang(msgs []Msg) []Msg {
	note := langNote()
	if note == "" || len(msgs) == 0 {
		return msgs
	}
	out := append([]Msg(nil), msgs...)
	if c, ok := out[len(out)-1].Content.(string); ok {
		out[len(out)-1].Content = c + note
	}
	return out
}

// chatL: chat, with the language line (for output the player hears or reads).
func chatL(role string, msgs []Msg, who string) (string, error) {
	return chat(role, withLang(msgs), who)
}

// ---- translations of interface text

var (
	i18nMu      sync.Mutex
	i18nDict    = map[string]map[string]string{} // code -> English -> translation
	i18nLoaded  = map[string]bool{}
	i18nQueue   = map[string]bool{} // game text waiting (current language)
	i18nBusy    bool
	i18nLetters = regexp.MustCompile(`\pL`)
)

func i18nFile(code string) string { return filepath.Join(baseDir, "i18n", code+".json") }

func i18nLoadLocked(code string) map[string]string {
	if !i18nLoaded[code] {
		i18nLoaded[code] = true
		d := map[string]string{}
		if b, err := os.ReadFile(i18nFile(code)); err == nil {
			_ = json.Unmarshal(b, &d)
		}
		i18nDict[code] = d
	}
	return i18nDict[code]
}

func i18nSaveLocked(code string) {
	_ = os.MkdirAll(filepath.Dir(i18nFile(code)), 0o755)
	b, _ := json.MarshalIndent(i18nDict[code], "", " ")
	_ = os.WriteFile(i18nFile(code), b, 0o644)
}

func translatable(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= 600 && i18nLetters.MatchString(s) && !i18nRawRe.MatchString(s)
}

// (2.0.82) raw data, not interface text: JSON (the AI requests' replies on the Dashboard got translated, and
// their translations again), model and file names, lines of AI output
var i18nRawRe = regexp.MustCompile(`^[\[{]|\{"|":\s*"|\\n|^[\w.-]+/[\w.:-]+$|^THOUGHT:`)

// translateBatch: English UI strings -> the language, by the meta role; merged into the dictionary and saved.
// (2.0.78) numbered batches: the reply is a JSON object of number -> translation, and whatever comes back is kept.
// (2.0.82) batches of 12, and a batch whose reply is empty or broken (a model can run out its whole token
// budget and send nothing) is split in two and tried again, down to single strings.
func translateBatch(l Lang, list []string) map[string]string {
	got := map[string]string{}
	var gotMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6) // up to 6 requests at once
	var run func(part []string, depth int)
	run = func(part []string, depth int) {
		defer wg.Done()
		sem <- struct{}{}
		tr, ok := translatePart(l, part)
		<-sem
		if !ok {
			if len(part) > 1 && depth < 3 {
				h := len(part) / 2
				wg.Add(2)
				go run(part[:h], depth+1)
				go run(part[h:], depth+1)
			}
			return
		}
		gotMu.Lock()
		for k, v := range tr {
			got[k] = v
		}
		gotMu.Unlock()
	}
	for start := 0; start < len(list); start += 12 {
		end := start + 12
		if end > len(list) {
			end = len(list)
		}
		wg.Add(1)
		go run(list[start:end], 0)
	}
	wg.Wait()
	if len(got) > 0 {
		i18nMu.Lock()
		d := i18nLoadLocked(l.Code)
		for k, v := range got {
			if _, ok := d[k]; !ok { // your own corrections in the file stay
				d[k] = v
			}
		}
		i18nSaveLocked(l.Code)
		for k := range got {
			got[k] = d[k]
		}
		i18nMu.Unlock()
	}
	return got
}

// translatePart: one request; false when the reply wasn't usable at all.
func translatePart(l Lang, part []string) (map[string]string, bool) {
	num := map[string]string{}
	for i, p := range part {
		num[i18nItoa(i)] = p
	}
	in, _ := json.Marshal(num)
	prompt := "Translate these user-interface strings of a GTA VI mod (ViceNet: AI characters, its control panel and in-game phone) from English to " +
		l.English + " (" + l.Native + ").\n" +
		"Keep exactly as they are: names of people, places, products and AI models (ViceNet, Inworld, OpenRouter, Whisper...), " +
		"key names (Ctrl, Enter, F5), numbers, units, file paths, URLs, code, and anything like ${x}, {{ x }}, %s, <b>.\n" +
		"# stands for a number: keep every #, as many and in the same order.\n" +
		"Keep each one about as short as the English, in the usual wording of software in that language.\n" +
		"Reply with ONLY a JSON object with the same keys, each value the translation of that string. No explanations.\n\n" + string(in)
	out, err := chatMin("meta", []Msg{{Role: "user", Content: prompt}}, "test", 3000)
	if err != nil {
		logf("translation to %s: %v", l.English, err)
		return nil, false
	}
	out = strings.TrimSpace(out)
	if i := strings.Index(out, "{"); i >= 0 {
		if j := strings.LastIndex(out, "}"); j > i {
			out = out[i : j+1]
		}
	}
	var tr map[string]string
	if json.Unmarshal([]byte(out), &tr) != nil {
		logf("translation to %s: the reply wasn't a JSON object (%d strings asked): trying smaller", l.English, len(part))
		return nil, false
	}
	res := map[string]string{}
	for k, t := range tr {
		if src, ok := num[k]; ok && strings.TrimSpace(t) != "" {
			res[src] = strings.TrimSpace(t)
		}
	}
	if len(res) == 0 {
		return nil, false
	}
	return res, true
}

func i18nItoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// tr: ViceNet's own text in the game, in the chosen language; the English until its translation is in (asked
// for in the background, then the screen redraws).
func tr(s string) string {
	l := curLang()
	if l.Code == "en" || !translatable(s) {
		return s
	}
	whole := strings.TrimSpace(s)
	nums := i18nNum.FindAllString(whole, -1)
	key := i18nNum.ReplaceAllString(whole, "#") // numbers aside: "$#" once, not every amount
	i18nMu.Lock()
	d := i18nLoadLocked(l.Code)
	t, ok := d[key]
	if !ok {
		i18nQueue[key] = true
		if !i18nBusy {
			i18nBusy = true
			go i18nGameWorker()
		}
	}
	i18nMu.Unlock()
	if !ok {
		return s
	}
	i := 0
	var b strings.Builder
	for _, r := range t {
		if r == '#' && i < len(nums) {
			b.WriteString(nums[i])
			i++
			continue
		}
		b.WriteRune(r)
	}
	return strings.Replace(s, whole, b.String(), 1)
}

var i18nNum = regexp.MustCompile(`\d+(?:[.,:]\d+)*`)

func i18nGameWorker() {
	time.Sleep(1500 * time.Millisecond)
	for {
		i18nMu.Lock()
		var list []string
		for k := range i18nQueue {
			list = append(list, k)
			delete(i18nQueue, k)
			if len(list) >= 80 {
				break
			}
		}
		if len(list) == 0 {
			i18nBusy = false
			i18nMu.Unlock()
			return
		}
		i18nMu.Unlock()
		if len(translateBatch(curLang(), list)) > 0 {
			uiDirty()
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// setLanguage: the setting, plus the speech-to-text and voice engines' language to match.
func setLanguage(code string) bool {
	l, ok := langByCode(code)
	if !ok {
		return false
	}
	updateConfig(func(c *Config) {
		c.Language = l.Code
		c.STTLanguage = l.Code
		if q, ok := qwenLangs[l.Code]; ok {
			c.Qwen3TTSLanguage = q
		} else {
			c.Qwen3TTSLanguage = "Auto"
		}
		if l.Code == "en" {
			c.GeminiTTSLang = ""
		} else {
			c.GeminiTTSLang = l.Code
		}
	})
	logf("language: %s", l.English)
	uiDirty()
	return true
}

func registerI18n(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/i18n", func(w http.ResponseWriter, r *http.Request) {
		l := curLang()
		d := map[string]string{}
		if l.Code != "en" {
			i18nMu.Lock()
			for k, v := range i18nLoadLocked(l.Code) {
				d[k] = v
			}
			i18nMu.Unlock()
		}
		writeJSON(w, map[string]any{"lang": l.Code, "languages": languages, "dict": d})
	})
	mux.HandleFunc("POST /api/i18n/translate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Strings []string `json:"strings"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		l := curLang()
		if l.Code == "en" {
			writeJSON(w, map[string]any{"dict": map[string]string{}})
			return
		}
		var need []string
		seen := map[string]bool{}
		i18nMu.Lock()
		d := i18nLoadLocked(l.Code)
		for _, s := range in.Strings {
			s = strings.TrimSpace(s)
			if translatable(s) && !seen[s] {
				seen[s] = true
				if _, ok := d[s]; !ok {
					need = append(need, s)
				}
			}
			if len(need) >= 120 {
				break
			}
		}
		i18nMu.Unlock()
		manualAI.Add(1) // asked for by the dashboard you're looking at: not held back while the game is paused
		got := translateBatch(l, need)
		manualAI.Add(-1)
		writeJSON(w, map[string]any{"dict": got})
	})
	mux.HandleFunc("POST /api/language", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || !setLanguage(strings.TrimSpace(in.Code)) {
			http.Error(w, "unknown language", 400)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "lang": curLang().Code})
	})
}
