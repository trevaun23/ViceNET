//go:build windows

package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
)

// Windows' built-in voices (System.Speech / SAPI 5), through one PowerShell process kept running.
// Free and offline; quality is basic. A voice spec is "Voice Name" or "Voice Name@rate=1,pitch=low"
// (rate -10..10, pitch x-low|low|medium|high|x-high), so one installed voice gives several distinct ones.

const sapiScript = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Speech
$s = New-Object System.Speech.Synthesis.SpeechSynthesizer
$v = $s.GetInstalledVoices() | Where-Object { $_.Enabled } | ForEach-Object { $_.VoiceInfo.Name + '|' + $_.VoiceInfo.Gender }
[Console]::Out.WriteLine('VOICES:' + ($v -join ';'))
[Console]::Out.Flush()
$fmt = New-Object System.Speech.AudioFormat.SpeechAudioFormatInfo(22050, [System.Speech.AudioFormat.AudioBitsPerSample]::Sixteen, [System.Speech.AudioFormat.AudioChannel]::Mono)
while ($true) {
  $line = [Console]::In.ReadLine()
  if ($line -eq $null) { break }
  try {
    $r = $line | ConvertFrom-Json
    $s.Rate = [int]$r.r
    $s.SetOutputToWaveFile($r.o, $fmt)
    $t = [System.Security.SecurityElement]::Escape($r.t)
    $vn = [System.Security.SecurityElement]::Escape($r.v)
    $ssml = "<speak version='1.0' xmlns='http://www.w3.org/2001/10/synthesis' xml:lang='en-US'>"
    if ($r.v) { $ssml += "<voice name='" + $vn + "'>" }
    $ssml += "<prosody pitch='" + $r.p + "'>" + $t + "</prosody>"
    if ($r.v) { $ssml += "</voice>" }
    $ssml += "</speak>"
    $s.SpeakSsml($ssml)
    $s.SetOutputToNull()
    [Console]::Out.WriteLine('OK')
  } catch {
    try { $s.SetOutputToNull() } catch {}
    [Console]::Out.WriteLine('ERR ' + $_.Exception.Message)
  }
  [Console]::Out.Flush()
}
`

var (
	sapiMu     sync.Mutex
	sapiIn     io.WriteCloser
	sapiOut    *bufio.Reader
	sapiCmd    *exec.Cmd
	sapiVoices [][2]string // name, gender
	sapiN      int
)

func sapiStart() error {
	if sapiCmd != nil {
		return nil
	}
	u := utf16.Encode([]rune(sapiScript))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2], b[i*2+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("can't start PowerShell for Windows voices: %v", err)
	}
	r := bufio.NewReader(out)
	line, err := readLineTimeout(r, 20*time.Second)
	if err != nil || !strings.HasPrefix(line, "VOICES:") {
		_ = cmd.Process.Kill()
		return fmt.Errorf("Windows voices didn't start: %v %s", err, line)
	}
	sapiVoices = nil
	for _, v := range strings.Split(strings.TrimPrefix(line, "VOICES:"), ";") {
		f := strings.SplitN(strings.TrimSpace(v), "|", 2)
		if len(f) == 2 && f[0] != "" {
			sapiVoices = append(sapiVoices, [2]string{f[0], f[1]})
		}
	}
	logf("Windows voices: %v", sapiVoices)
	sapiCmd, sapiIn, sapiOut = cmd, in, r
	return nil
}

func readLineTimeout(r *bufio.Reader, d time.Duration) (string, error) {
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := r.ReadString('\n')
		ch <- res{strings.TrimSpace(s), err}
	}()
	select {
	case x := <-ch:
		return x.s, x.err
	case <-time.After(d):
		return "", errors.New("timed out")
	}
}

func sapiStop() {
	if sapiCmd != nil && sapiCmd.Process != nil {
		_ = sapiCmd.Process.Kill()
	}
	sapiCmd, sapiIn, sapiOut = nil, nil, nil
}

func sapiSpeak(text, spec string) (*PCM, error) {
	sapiMu.Lock()
	defer sapiMu.Unlock()
	if err := sapiStart(); err != nil {
		return nil, err
	}
	name, rate, pitch := parseVoiceSpec(spec)
	sapiN++
	out := filepath.Join(os.TempDir(), fmt.Sprintf("vicenet_tts_%d.wav", sapiN%4))
	req, _ := json.Marshal(map[string]any{"t": text, "v": name, "r": rate, "p": pitch, "o": out})
	if _, err := sapiIn.Write(append(req, '\n')); err != nil {
		sapiStop()
		return nil, err
	}
	line, err := readLineTimeout(sapiOut, 30*time.Second)
	if err != nil {
		sapiStop()
		return nil, err
	}
	if line != "OK" {
		return nil, errors.New(line)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	return parseWAV(b)
}

func parseVoiceSpec(spec string) (name string, rate int, pitch string) {
	pitch = "medium"
	name = spec
	if i := strings.Index(spec, "@"); i >= 0 {
		name = spec[:i]
		for _, kv := range strings.Split(spec[i+1:], ",") {
			f := strings.SplitN(kv, "=", 2)
			if len(f) != 2 {
				continue
			}
			switch strings.TrimSpace(f[0]) {
			case "rate":
				fmt.Sscan(f[1], &rate)
			case "pitch":
				pitch = strings.TrimSpace(f[1])
			}
		}
	}
	return strings.TrimSpace(name), rate, pitch
}

func sapiVoicePool(male bool) []string {
	sapiMu.Lock()
	if sapiCmd == nil {
		_ = sapiStart()
	}
	voices := append([][2]string(nil), sapiVoices...)
	sapiMu.Unlock()
	want := "Female"
	if male {
		want = "Male"
	}
	var base []string
	for _, v := range voices {
		if strings.EqualFold(v[1], want) {
			base = append(base, v[0])
		}
	}
	if len(base) == 0 {
		for _, v := range voices {
			base = append(base, v[0])
		}
	}
	var pool []string
	variants := []string{"", "@pitch=low", "@rate=1,pitch=x-low", "@rate=-1,pitch=medium", "@pitch=high"}
	if male {
		variants = []string{"", "@pitch=low", "@rate=1,pitch=x-low", "@rate=-1,pitch=low", "@rate=1,pitch=medium"}
	}
	for _, b := range base {
		for _, v := range variants {
			pool = append(pool, b+v)
		}
	}
	return pool
}

func sapiInstalled() [][2]string {
	sapiMu.Lock()
	defer sapiMu.Unlock()
	if sapiCmd == nil {
		_ = sapiStart()
	}
	return append([][2]string(nil), sapiVoices...)
}
