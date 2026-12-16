package main

import (
	"math"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// Speed and cost of the AI calls (2.0.17): for a time window (last 15 min / hour / today / all kept), per job (role)
// and per provider + model: calls, errors, average / median / slowest-5% latency, tokens (prompt, cached, reply),
// characters spoken (TTS), and cost. Chat costs are what the provider reported (OpenRouter reports the real cost
// of each call); providers that don't report it show tokens only. Text-to-speech costs are estimated from the
// characters sent and the price per million characters you enter (Settings: tts_prices), since TTS providers
// don't report a cost per call.

type callAgg struct {
	Key       string  `json:"key"`
	Calls     int     `json:"calls"`
	Errors    int     `json:"errors"`
	AvgMS     int64   `json:"avg_ms"`
	P50MS     int64   `json:"p50_ms"`
	P95MS     int64   `json:"p95_ms"`
	MaxMS     int64   `json:"max_ms"`
	PromptTok int     `json:"prompt_tokens"`
	CachedTok int     `json:"cached_tokens"`
	OutTok    int     `json:"completion_tokens"`
	Chars     int     `json:"chars"`
	Cost      float64 `json:"cost"`
	CostKnown bool    `json:"cost_known"`
	lat       []int64
}

func (a *callAgg) add(c *AICall, ttsPrice float64) {
	a.Calls++
	if c.Error != "" {
		a.Errors++
	}
	if c.LatencyMS > 0 {
		a.lat = append(a.lat, c.LatencyMS)
	}
	a.PromptTok += c.PromptTok
	a.CachedTok += c.CachedTok
	a.OutTok += c.OutTok
	if c.Kind == "tts" && c.Role == "tts" {
		n := len([]rune(c.Input))
		a.Chars += n
		if ttsPrice > 0 {
			a.Cost += float64(n) / 1e6 * ttsPrice
			a.CostKnown = true
		}
	}
	if c.Cost > 0 {
		a.Cost += c.Cost
		a.CostKnown = true
	}
}

func (a *callAgg) finish() {
	if len(a.lat) == 0 {
		return
	}
	sort.Slice(a.lat, func(i, j int) bool { return a.lat[i] < a.lat[j] })
	var sum int64
	for _, v := range a.lat {
		sum += v
	}
	a.AvgMS = sum / int64(len(a.lat))
	a.P50MS = a.lat[len(a.lat)/2]
	a.P95MS = a.lat[int(math.Min(float64(len(a.lat)-1), math.Ceil(float64(len(a.lat))*0.95)-1))]
	a.MaxMS = a.lat[len(a.lat)-1]
	a.Cost = math.Round(a.Cost*1e6) / 1e6
}

func callSummary(windowMin int) map[string]any { return callSummaryLast(windowMin, 1000) }

// callSummaryLast (2.0.51): over the newest `last` calls only (1000 by default, up to all 4000 kept).
func callSummaryLast(windowMin, lastN int) map[string]any {
	since := time.Time{}
	if windowMin > 0 {
		since = time.Now().Add(-time.Duration(windowMin) * time.Minute)
	}
	prices := C().TTSPrices
	byRole, byModel := map[string]*callAgg{}, map[string]*callAgg{}
	total := &callAgg{Key: "all"}
	var first, last time.Time
	all := listCalls()
	if lastN <= 0 || lastN > len(all) {
		lastN = len(all)
	}
	for _, c := range all[len(all)-lastN:] {
		if c.Time.Before(since) {
			continue
		}
		if first.IsZero() || c.Time.Before(first) {
			first = c.Time
		}
		if c.Time.After(last) {
			last = c.Time
		}
		price := 0.0
		if c.Kind == "tts" {
			price = prices[firstNonEmpty(c.Provider, C().TTSEngine)]
		}
		rk := c.Role
		if rk == "" {
			rk = c.Kind
		}
		mk := firstNonEmpty(c.Provider, c.Kind) + " · " + firstNonEmpty(c.Model, "-")
		for _, m := range []struct {
			m map[string]*callAgg
			k string
		}{{byRole, rk}, {byModel, mk}} {
			a := m.m[m.k]
			if a == nil {
				a = &callAgg{Key: m.k}
				m.m[m.k] = a
			}
			a.add(c, price)
		}
		total.add(c, price)
	}
	list := func(m map[string]*callAgg) []*callAgg {
		out := []*callAgg{}
		for _, a := range m {
			a.finish()
			out = append(out, a)
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Cost != out[j].Cost {
				return out[i].Cost > out[j].Cost
			}
			return out[i].Calls > out[j].Calls
		})
		return out
	}
	total.finish()
	perHour := 0.0
	if span := last.Sub(first).Hours(); span > 0.05 {
		perHour = total.Cost / span
	}
	return map[string]any{"window_min": windowMin, "total": total, "by_role": list(byRole), "by_model": list(byModel),
		"first": first, "last": last, "based_on": lastN, "kept": len(all), "cost_per_hour": math.Round(perHour*1e4) / 1e4, "tts_prices": prices, "engine": C().TTSEngine}
}

func callStatsAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/calls/summary", func(w http.ResponseWriter, r *http.Request) {
		m, _ := strconv.Atoi(r.URL.Query().Get("window"))
		n, _ := strconv.Atoi(r.URL.Query().Get("last"))
		if n <= 0 {
			n = 1000
		}
		writeJSON(w, callSummaryLast(m, n))
	})
}
