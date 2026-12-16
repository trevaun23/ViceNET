package main

import "testing"

func TestModelPerSpeakerAndQwen(t *testing.T) {
	r := Role{Models: []ModelParam{{"a", 1}, {"b", 1}}}
	updateConfig(func(c *Config) { c.ModelPerSpeaker = true })
	for i := 0; i < 5; i++ {
		if modelFor("default", r, "Jia Tucker").Name != modelFor("default", r, "Jia Tucker").Name {
			t.Fatal("one character, one model")
		}
	}
	seen := map[string]bool{}
	for _, n := range []string{"Jia", "Rico", "Marisol", "Trish", "Hector", "Daniela", "Valentina", "Kim"} {
		seen[modelFor("default", r, n).Name] = true
	}
	if len(seen) != 2 {
		t.Fatal("the cast is spread over the models")
	}
	if err := saveTTS(ttsIn{Engine: "qwen3tts", Model: "1.7B"}); err != nil || C().TTSEngine != "qwen3tts" || C().Qwen3TTSModel != "1.7B" || qwenModelID() != "Qwen/Qwen3-TTS-12Hz-1.7B-Base" {
		t.Fatalf("qwen3tts engine: %v %+v", err, C().Qwen3TTSModel)
	}
	if qwenRefFiles("bogus") != nil {
		t.Fatal("unknown sample key")
	}
	_ = saveTTS(ttsIn{Engine: "windows"})
}
