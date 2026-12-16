package main

import (
	"strings"
	"testing"
)

func TestLorePack(t *testing.T) {
	l := loreList()
	if len(l) < 80 {
		t.Fatalf("only %d lore records", len(l))
	}
	for _, e := range l {
		low := strings.ToLower(e.Content)
		for _, bad := range []string{"jason duval", "lucia", "brian heder", "cadillac", "mercedes", "rockstar", "canon", "provisional", "`"} {
			if strings.Contains(low, bad) {
				t.Errorf("%s leaks %q: %s", e.ID, bad, e.Content)
			}
		}
	}
	pick := func(kc knowCtx, ctx string) []string {
		var out []string
		for _, h := range loreFor("x", kc, strings.ToLower(ctx), false) {
			out = append(out, h.e.ID)
		}
		return out
	}
	has := func(l []string, id string) bool {
		for _, x := range l {
			if x == id {
				return true
			}
		}
		return false
	}
	// a bartender in Little Cuba, nothing named: local place knowledge only, no brands volunteered
	a := pick(knowCtx{occupation: "bartender", place: "little cuba, vice city"}, "hey how's it going")
	if !has(a, "p_little_cuba") || !has(a, "r_vice_city") {
		t.Errorf("local knowledge missing: %v", a)
	}
	for _, id := range a {
		if strings.HasPrefix(id, "e_") {
			t.Errorf("entity volunteered without being named: %s", id)
		}
	}
	// someone mentions Pisswasser and the cops: those come up
	b := pick(knowCtx{occupation: "bartender", place: "ocean beach, vice city"}, "grab me a pisswasser, the vcpd are everywhere")
	if !has(b, "e_pisswasser") || !has(b, "e_vice_city_police_department_vcpd") {
		t.Errorf("named entities missing: %v", b)
	}
	// unverified only by name; private never
	c := pick(knowCtx{place: "vice city"}, "you use whatup? and who is jason duval")
	if !has(c, "e_whatup") {
		t.Errorf("named unverified missing: %v", c)
	}
	for _, id := range c {
		if strings.Contains(id, "jason") {
			t.Errorf("private record reached an NPC: %s", id)
		}
	}
	// faction records: only gang members
	if has(pick(knowCtx{place: "vice city"}, "which gang runs this"), "f_kinds") {
		t.Error("faction record reached a civilian")
	}
	if !has(pick(knowCtx{group: "AMBIENT_GANG_X", place: "vice city"}, "which gang runs this"), "f_kinds") {
		t.Error("faction record missing for a gang member")
	}
	t.Logf("bartender, small talk: %v", a)
	t.Logf("bartender, named: %v", b)
}
