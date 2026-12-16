package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// (2.0.85) every reply ViceNet.asi sends to a request ({"t":X,"req":...}) must reach deliverReply: "outfit",
// "vlook", "haswpn" and "interior" were missing from handleGameLine's list, so those requests always timed out.
func TestEveryPluginReplyIsDelivered(t *testing.T) {
	src, err := os.ReadFile("../plugin/src/vicenet.cpp")
	if err != nil {
		t.Skip("plugin source not here")
	}
	game, _ := os.ReadFile("game.go")
	i := strings.Index(string(game), `case "spawned", "spawnedveh"`)
	if i < 0 {
		t.Fatal("handleGameLine's reply case not found")
	}
	line := string(game[i : i+strings.Index(string(game[i:]), "\n")])
	re := regexp.MustCompile(`o\.str\("([a-z_]+)"\); o\.key\("req"\)`)
	for _, m := range re.FindAllStringSubmatch(string(src), -1) {
		if !strings.Contains(line, `"`+m[1]+`"`) {
			t.Errorf("plugin reply %q isn't delivered by handleGameLine", m[1])
		}
	}
}
