package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Session logs in the user's Documents folder, for reviewing and improving ViceNet:
//   Documents\GTA VI Mods\ViceNet-logs\  (or Documents\ViceNet-logs\ if there's no "GTA VI Mods" folder)
//     <session>.log            everything, readable: system lines, feed, decisions, emote searches, actions
//     <session>-ai.jsonl       every AI call in full (prompt, reply, provider, model, latency, tokens)
//     <session>-dialogue.log   the conversation transcript, AI lines and the game's own (vanilla) lines
//     <session>-ViceHook.log   a copy of mods\ViceHook.log, made when the game closes
//     <session>-config.json    the settings at start (API keys removed)

var (
	docMu      sync.Mutex
	docDir     string
	docSession string
	docText    *os.File
	docAI      *os.File
	docDlg     *os.File
)

func initDocLog() {
	docs := documentsDir()
	dir := filepath.Join(docs, "GTA VI Mods")
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		dir = filepath.Join(dir, "ViceNet-logs")
	} else {
		dir = filepath.Join(docs, "ViceNet-logs")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logf("can't create the log folder %s: %v", dir, err)
		return
	}
	docDir = dir
	docSession = "session-" + time.Now().Format("2006-01-02_150405")
	open := func(suffix string) *os.File {
		f, err := os.OpenFile(filepath.Join(dir, docSession+suffix), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return nil
		}
		return f
	}
	docMu.Lock()
	docText, docAI, docDlg = open(".log"), open("-ai.jsonl"), open("-dialogue.log")
	docMu.Unlock()
	// Settings snapshot without keys.
	c := C()
	for i := range c.Providers {
		c.Providers[i].APIKey = mask(c.Providers[i].APIKey)
	}
	c.ElevenLabsKey = mask(c.ElevenLabsKey)
	c.HFToken = mask(c.HFToken)
	if b, err := json.MarshalIndent(c, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, docSession+"-config.json"), b, 0o644)
	}
	logf("session logs: %s", filepath.Join(dir, docSession+".*"))
	// Keep the folder from growing forever: only the newest 40 sessions.
	pruneDocLogs(dir, 40)
}

func docWrite(kind, text string) {
	docMu.Lock()
	defer docMu.Unlock()
	if docText == nil {
		return
	}
	fmt.Fprintf(docText, "%s [%s] %s\n", time.Now().Format("15:04:05.000"), kind, strings.ReplaceAll(text, "\n", "\n    "))
}

func docJSON(v any) {
	docMu.Lock()
	defer docMu.Unlock()
	if docAI == nil {
		return
	}
	b, _ := json.Marshal(v)
	docAI.Write(append(b, '\n'))
}

func docDialogue(line string) {
	docMu.Lock()
	defer docMu.Unlock()
	if docDlg == nil {
		return
	}
	fmt.Fprintf(docDlg, "%s %s\n", time.Now().Format("15:04:05"), line)
}

// copyViceHookLog: at shutdown, the plugin side's log (mods\ViceHook.log) next to ours.
func copyViceHookLog() {
	if docDir == "" {
		return
	}
	src := viceHookLogPath()
	in, err := os.Open(src)
	if err != nil {
		return
	}
	defer in.Close()
	out, err := os.Create(filepath.Join(docDir, docSession+"-ViceHook.log"))
	if err != nil {
		return
	}
	defer out.Close()
	_, _ = io.Copy(out, in)
}

func closeDocLog() {
	copyViceHookLog()
	docMu.Lock()
	defer docMu.Unlock()
	for _, f := range []*os.File{docText, docAI, docDlg} {
		if f != nil {
			f.Close()
		}
	}
	docText, docAI, docDlg = nil, nil, nil
}

func pruneDocLogs(dir string, keep int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	sessions := map[string]bool{}
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "session-") && len(n) >= 25 {
			sessions[n[:25]] = true
		}
	}
	var list []string
	for s := range sessions {
		list = append(list, s)
	}
	if len(list) <= keep {
		return
	}
	// names sort by time
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	for _, s := range list[:len(list)-keep] {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), s) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}
