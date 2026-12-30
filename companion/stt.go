package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

func makeWAV(p *PCM) []byte {
	var b bytes.Buffer
	n := len(p.Data) * 2
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+n))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint32(p.Rate))
	binary.Write(&b, binary.LittleEndian, uint32(p.Rate*2))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(n))
	binary.Write(&b, binary.LittleEndian, p.Data)
	return b.Bytes()
}

// transcribe sends audio to an OpenAI-compatible /audio/transcriptions endpoint.
func transcribe(p *PCM) (string, error) { return transcribeHint(p, "") }

// nameHints: the names around (the player's and nearby NPCs'), sent as Whisper's prompt so it spells them.
func nameHints() string {
	names := []string{playerName()}
	if s := currentWorld(); s != nil {
		for _, p := range earshot(s, 8, "") {
			if n := npcName(p.ID); n != "" && n != "someone" {
				names = append(names, n)
			}
		}
	}
	return strings.Join(names, ", ")
}

// transcribeHint: speech-to-text with an optional prompt of names. Local Whisper gets it only when its own
// toggle is on: with names sent it could turn a whole message into a stray word such as "3.".
func transcribeHint(p *PCM, hints string) (string, error) {
	return transcribeContext(context.Background(), p, hints)
}

func transcribeContext(ctx context.Context, p *PCM, hints string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := aiGate(""); err != nil {
		return "", err
	}
	c := C()
	prov, ok := providerByID(c.STTProvider)
	rec := &AICall{Time: time.Now(), Kind: "stt", Role: "stt", Provider: c.STTProvider, Model: c.STTModel,
		Input: fmt.Sprintf("%.1f s of microphone audio", p.Duration().Seconds())}
	if !ok {
		rec.Error = "no speech-to-text provider chosen"
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	if prov.NeedKey && prov.APIKey == "" {
		rec.Error = "no API key for " + prov.Name + " (speech-to-text)"
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("model", c.STTModel)
	if c.STTLanguage != "" {
		_ = mw.WriteField("language", c.STTLanguage)
	}
	_ = mw.WriteField("response_format", "json")
	if hints != "" && ((c.STTProvider == "whisper_local" && c.STTNameHintsLocal) || (c.STTProvider != "whisper_local" && c.STTNameHints)) {
		_ = mw.WriteField("prompt", "Names: "+hints+".")
	}
	fw, _ := mw.CreateFormFile("file", "speech.wav")
	fw.Write(makeWAV(p))
	mw.Close()
	url := strings.TrimRight(prov.BaseURL, "/") + "/audio/transcriptions"
	rec.URL = url
	req, err := http.NewRequestWithContext(ctx, "POST", url, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if prov.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+prov.APIKey)
	}
	t0 := time.Now()
	resp, err := httpClient.Do(req)
	rec.LatencyMS = time.Since(t0).Milliseconds()
	if err != nil {
		rec.Error = err.Error()
		if c.STTProvider == "whisper_local" {
			rec.Error = "the local Whisper server isn't running: install or start it on the dashboard's Whisper page (" + err.Error() + ")"
		}
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rec.Status = resp.StatusCode
	var out struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode/100 != 2 {
		rec.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(raw), 300))
		recordCall(rec)
		return "", errors.New(rec.Error)
	}
	rec.Response = out.Text
	recordCall(rec)
	return strings.TrimSpace(out.Text), nil
}

// Push-to-talk: key down starts the microphone, key up sends the audio; the Decisions LLM works out who
// you were talking to.

func pttDown() {
	inputMu.Lock()
	defer inputMu.Unlock()
	stopAutoMic()
	if err := micStart(nil); err != nil {
		notify("ViceNet: " + err.Error())
		return
	}
	manualMic = true
	setStatus("● Listening… (release to send)", 30*time.Second)
}

func pttUp() {
	inputMu.Lock()
	if !manualMic {
		inputMu.Unlock()
		return
	}
	p := micStop()
	manualMic = false
	inputMu.Unlock()
	setStatus("", 0)
	if p == nil || p.Duration() < 400*time.Millisecond {
		return
	}
	setStatus("Transcribing…", 15*time.Second)
	go func() {
		text, err := transcribeHint(p, nameHints())
		setStatus("", 0)
		if err != nil {
			notify("ViceNet speech-to-text: " + truncate(err.Error(), 80))
			return
		}
		if text == "" {
			return
		}
		// Who it's for is decided from what was said (Decisions LLM), not from the crosshair; (2.0.92) unless TALK
		// (F) picked someone for voice chat: then it's for them while they're close and the talk goes on
		playerSays(voicePicked(), text, "voice")
	}()
}
