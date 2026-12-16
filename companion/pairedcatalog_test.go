package main

import (
	"strings"
	"testing"
)

func TestPairedCatalog(t *testing.T) {
	updateConfig(func(c *Config) { c.PairedAnims = defaultPairedAnims })
	l := pairedAnims()
	if len(l) != 32 {
		t.Fatalf("catalog: %d anims", len(l))
	}
	if l[0].Name != "hug" || animHash(l[0].DictA) != 0x2534f4cb || animHash(l[0].ClipB) != 0x49586478 || l[0].Ms != 4533 || l[0].Fwd != 0.65 || l[0].Hdg != 180 {
		t.Fatalf("hug: %+v", l[0])
	}
	// the PR's own file format, pasted as it is
	got := pairedFromCatalogLine("sidehug = 0x65d46c10, 0xabb1be67, 0x9f257afb, 4333, 0.65, 0")
	if got != "sidehug | 0x65d46c10 | 0xabb1be67 | 0x65d46c10 | 0x9f257afb | 0.65 | 0 | 0 | 0 | 4333" {
		t.Fatalf("converted: %q", got)
	}
	// a list you changed keeps your entries and gains the rest
	m := mergePairedCatalog("hug | a | b | a | c | 1 | 0 | 180 | 0 | 0\nmy thing | x | y | x | z | 1 | 0 | 180 | 0 | 0")
	if !strings.HasPrefix(m, "hug | a | b") || strings.Count(m, "\nhug |") != 0 || !strings.Contains(m, "my thing") || !strings.Contains(m, "pushup |") {
		t.Fatalf("merge: %s", m)
	}
}
