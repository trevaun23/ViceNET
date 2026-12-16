package main

import (
	"strings"
	"testing"
)

func TestV117Prompts(t *testing.T) {
	out := renderPrompt("dialect", map[string]any{"Name": "Rico", "Style": "Cuban Spanglish, oye, mira", "Line": "I'm waiting for a ride.", "Tone": "bored", "IsWoman": false, "Job": "valet"})
	if !strings.Contains(out, "Cuban Spanglish") || !strings.Contains(out, "I'm waiting for a ride.") || !strings.Contains(out, "valet") {
		t.Fatalf("dialect: %s", out)
	}
	sc := renderPrompt("dialect_scene", map[string]any{"A": "Rico", "B": "Dee", "StyleA": "Spanglish", "StyleB": "Southern drawl", "Lines": "A: hi\nB: hey\n"})
	if !strings.Contains(sc, "Spanglish") || !strings.Contains(sc, "Southern drawl") || !strings.Contains(sc, "A: hi") {
		t.Fatalf("dialect_scene: %s", sc)
	}
	data := map[string]any{"Name": "Rico", "TargetName": "a stranger", "ThoughtsOn": true, "RecentThoughts": []string{"[just now] Javier is late again"},
		"SelfNow": "leaning against something (standing, not sitting)", "Familiarity": "A stranger.", "PlaceMood": "A social place", "TalkingToSelf": false, "OnPhone": false,
		"SpeechStyle": "Cuban Spanglish", "Trigger": "hi", "World": "w", "Nearby": "-", "Events": "-", "Items": "x"}
	u := renderPrompt("dialogue_user", data)
	for _, want := range []string{"Javier is late again", "leaning against something", "A stranger.", "A social place", "Cuban Spanglish", "You are speaking to a stranger"} {
		if !strings.Contains(u, want) {
			t.Fatalf("dialogue_user lacks %q:\n%s", want, u)
		}
	}
	data["OnPhone"], data["TalkingToSelf"] = true, false
	if u := renderPrompt("dialogue_user", data); !strings.Contains(u, "phone call") {
		t.Fatalf("phone: %s", u)
	}
	data["OnPhone"], data["TalkingToSelf"] = false, true
	if u := renderPrompt("dialogue_user", data); !strings.Contains(u, "muttering to yourself") {
		t.Fatalf("self: %s", u)
	}
	sys := renderPrompt("submodules/guidelines", map[string]any{"ThoughtsOn": true, "Name": "Rico"})
	if !strings.Contains(sys, "THOUGHT:") {
		t.Fatalf("guidelines: %s", sys)
	}
	r := renderPrompt("reaction.tmpl", map[string]any{"Name": "Rico", "Event": "a crash", "ThoughtsOn": true, "Actions": "- CallPolice", "ActionNames": "CallPolice", "SelfNow": "sitting"})
	if !strings.Contains(r, "THOUGHT:") || !strings.Contains(r, "ACTION:") || !strings.Contains(r, "sitting") {
		t.Fatalf("reaction: %s", r)
	}
}

func TestSplitThought(t *testing.T) {
	rest, th := splitThought("THOUGHT: Javier is twenty minutes late and this guy keeps staring.\nJust waitin' on a ride, man.\nTONE: bored")
	if th != "Javier is twenty minutes late and this guy keeps staring." || strings.Contains(rest, "THOUGHT") || !strings.Contains(rest, "waitin'") {
		t.Fatalf("%q / %q", rest, th)
	}
	rest, th = splitThought("Yo what's good?")
	if th != "" || rest != "Yo what's good?" {
		t.Fatal(rest, th)
	}
	rest, th = splitThought("*Thought: he looks like a cop*\nNah, I ain't seen nothin'.")
	if th == "" || strings.Contains(strings.ToLower(rest), "cop") {
		t.Fatalf("%q / %q", rest, th)
	}
	lines := parseGMLines("A-THOUGHT: she owes me forty bucks\nA: [annoyed] Where my money at?\nB-THOUGHT: I spent it\nB: [nervous] Friday, I swear.", 4)
	if len(lines) != 2 || lines[0].thought != "she owes me forty bucks" || lines[1].thought != "I spent it" || lines[1].text != "Friday, I swear." {
		t.Fatalf("%+v", lines)
	}
}

func TestPostureAndPlace(t *testing.T) {
	if wsev := weatherSeverity("Thunder"); wsev != 5 {
		t.Fatal(wsev)
	}
	if weatherSeverity("Light Rain") != 3 || weatherSeverity("Clear") != 0 {
		t.Fatal("rain")
	}
	if volumeOf("shouting", false) != "shout" || volumeOf("whispering", false) != "whisper" || volumeOf("bored", true) != "self" {
		t.Fatal("volume")
	}
	p := &PCM{Rate: 22050, Data: make([]int16, 22050)}
	for i := range p.Data {
		p.Data[i] = int16(8000 * ((i / 40) % 2))
	}
	for _, o := range []fxOpt{{room: "outdoor", slap: 0.05}, {room: "cabin"}, {room: "indoor"}, {room: "outdoor", drive: 1.8, slap: 0.09}, {room: "outdoor", hp: 320}} {
		q := gameVoiceFXOpt(p, o)
		if q == nil || len(q.Data) < len(p.Data) {
			t.Fatalf("fx %+v", o)
		}
	}
}
