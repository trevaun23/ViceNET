package main

import "testing"

func TestVoiceNameHints(t *testing.T) {
	cases := map[string]string{
		"femaleyoungeager_en_us":     "female",
		"femaleuniquevex_en_us":      "female",
		"femaleuniquemaven_en_us":    "female",
		"femaleuniquedelphine_en_us": "female",
		"maleoldgruff_en_gb":         "male",
		"Delphine":                   "female",
		"uniquemaven":                "female",
		"Marcus - narrator":          "male",
		"csv_anjavoice":              "",
	}
	for name, want := range cases {
		h := voiceNameHints(name)
		if h.Sex != want {
			t.Errorf("%s: sex %q, want %q (%s)", name, h.Sex, want, h.Why)
		}
	}
	if h := voiceNameHints("femaleyoungeager_en_us"); h.Locale != "en_us" || h.Accent != "American (en_US)" || len(h.Words) < 2 {
		t.Errorf("hints %+v", h)
	}
	if n := viceNetVoiceName(false, []string{"young", "raspy"}, "vn-0006", "Miami Cuban"); n != "ViceNet_female_young_raspy_vn0006_es_us" {
		t.Error(n)
	}
}
