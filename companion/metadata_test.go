package main

import "testing"

func TestMetaFields(t *testing.T) {
	if _, ok := metaDefOf(drunkField); !ok {
		t.Fatal("drunk.drunkness isn't defined")
	}
	d, _ := metaDefOf(drunkField)
	if v, _ := metaClean(d, 140.0); v.(float64) != 100 {
		t.Errorf("clamp: %v", v)
	}
	if v, _ := metaClean(d, "33.333"); v.(float64) != 33.33 {
		t.Errorf("string number: %v", v)
	}
	if metaDefine(MetaDef{Plugin: "x.y", Key: "k"}) == nil {
		t.Error("a dotted plugin name was accepted")
	}
	npcMu.Lock()
	npcs["metatest"] = &NPC{Key: "metatest", Name: "Test", Spoken: 0}
	npcMu.Unlock()
	defer func() { npcMu.Lock(); delete(npcs, "metatest"); npcMu.Unlock() }()
	if _, err := metaSet("metatest", drunkField, 50.0, false); err == nil {
		t.Error("set before any line was allowed")
	}
	withNPC("metatest", func(x *NPC) { x.Spoken = 1 })
	if _, err := metaSet("metatest", drunkField, 50.0, false); err != nil {
		t.Fatal(err)
	}
	if metaNum("metatest", drunkField) != 50 {
		t.Error("value not stored")
	}
	if drunkWord(50) != "drunk" || drunkWord(95) != "wasted" || drunkWord(0) != "sober" {
		t.Error("drunkWord")
	}
}
