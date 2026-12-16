package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// 2.0.54: the Decisions role on a plain chat provider asks a chat completion and reads the option key back.
func TestDecideViaChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"content":"{\"choice\": \"cop\", \"confidence\": 0.9}"}}]}`))
	}))
	defer srv.Close()
	var oldRole Role
	var oldBase string
	updateConfig(func(c *Config) {
		oldRole = c.Roles["decisions"]
		c.Roles["decisions"] = Role{Provider: "lmstudio", Models: []ModelParam{{"local-model", 0}}}
		for i := range c.Providers {
			if c.Providers[i].ID == "lmstudio" {
				oldBase = c.Providers[i].BaseURL
				c.Providers[i].BaseURL = srv.URL + "/v1"
			}
		}
	})
	defer updateConfig(func(c *Config) {
		c.Roles["decisions"] = oldRole
		for i := range c.Providers {
			if c.Providers[i].ID == "lmstudio" {
				c.Providers[i].BaseURL = oldBase
			}
		}
	})
	ch, probs, err := decide("test", map[string]any{"line": "Officer, I swear"}, DecisionQuestion{Type: "choice",
		Criteria: map[string]string{"cop": "talking to police", "friend": "talking to a friend"}}, "test")
	if err != nil || ch != "cop" || probs["cop"] != 0.9 {
		t.Fatalf("%q %v %v", ch, probs, err)
	}
	if _, ok := providerByID("custom_decisions"); !ok {
		t.Fatal("no custom decisions provider")
	}
}
