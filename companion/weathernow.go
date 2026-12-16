package main

import (
	"strings"
	"time"
)

// (2.0.88) The weather as it really is. The game's weather TYPE names ("Showers, Thin Clouds", the type it's
// changing from or to) said rain while nothing was falling, and NPCs kept talking about the rain. Now the name
// comes from whichever of the two types the sky is closer to (GET_CURR_WEATHER_STATE's mix), and the game's actual
// rain level (GET_RAIN_LEVEL) decides whether it's raining: a "showers" type with no rain falling is described as
// dry, and rain falling under a dry-sounding type is added.

// weatherIsWet: the name talks about something falling.
func weatherIsWet(name string) bool {
	l := strings.ToLower(name)
	for _, w := range []string{"rain", "shower", "drizzle", "storm", "thunder", "downpour", "hurricane"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// weatherNowHash: the type the sky is closer to right now.
func weatherNowHash(s *Snapshot) int64 {
	if s.Weather.Mix != nil && *s.Weather.Mix >= 0.5 && s.Weather.Next != 0 {
		return s.Weather.Next
	}
	return s.Weather.Prev
}

// weatherDry: the sky part of a wet type's name ("Showers, Thin Clouds" -> "thin clouds").
func weatherDry(name string) string {
	l := strings.ToLower(name)
	switch {
	case strings.Contains(l, "thin"):
		return "Thin Clouds"
	case strings.Contains(l, "clear"):
		return "Clearing"
	case strings.Contains(l, "heavy") || strings.Contains(l, "storm") || strings.Contains(l, "thunder"):
		return "Heavy Clouds"
	}
	return "Cloudy"
}

// weatherNow: what to tell people about the weather right now ("Overcast", "Thin Clouds, dry for now", "Light
// rain"). raining reports whether anything is really falling.
func weatherNow(s *Snapshot) (name string, raining bool) {
	if s == nil {
		return "unknown", false
	}
	name = weatherName(weatherNowHash(s))
	if s.Weather.Rain == nil {
		return name, weatherIsWet(name) // an older ViceNet.asi: the type's name is all there is
	}
	r := *s.Weather.Rain
	switch {
	case r < 0.05 && weatherIsWet(name):
		return weatherDry(name) + ", dry right now (nothing falling)", false
	case r < 0.05:
		return name, false
	case weatherIsWet(name):
		return name + ", raining now", true
	case r < 0.35:
		return name + ", light rain falling", true
	case r < 0.7:
		return name + ", raining", true
	}
	return name + ", heavy rain", true
}

// weatherNextText: ", turning X" while the change to another type is still under way ("" if none). A wet type
// coming is said as a chance, not as rain.
func weatherNextText(s *Snapshot) string {
	if s == nil || s.Weather.Next == 0 || s.Weather.Next == s.Weather.Prev {
		return ""
	}
	if s.Weather.Mix != nil && *s.Weather.Mix >= 0.5 {
		return "" // already closer to the next type: weatherNow names it
	}
	n := weatherName(s.Weather.Next)
	if weatherIsWet(n) {
		return ", rain possible later (not raining yet)"
	}
	return ", turning " + strings.ToLower(n)
}

// weatherChangeSettled: the weather description, every snapshot. A new one counts as a change once it has held
// for 20 s (the rain level wobbles around a threshold as a shower comes and goes). The first one is no change.
var (
	wxCand      string
	wxCandSince time.Time
	wxSaid      string
)

func weatherChangeSettled(now string) (from, to string, ok bool) {
	if now != wxCand {
		wxCand, wxCandSince = now, time.Now()
		return "", "", false
	}
	if time.Since(wxCandSince) < 20*time.Second || now == wxSaid {
		return "", "", false
	}
	from, wxSaid = wxSaid, now
	return from, now, from != ""
}
