package main

// (2.2.51) The dashboard's "open in File Explorer" buttons: the actions and triggers YAML folders, or one YAML file
// in them (selected). Only those folders: nothing else on the PC can be opened this way.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func openFolderPath(what, name string) (string, bool, error) {
	var dir string
	switch what {
	case "actions":
		dir = actionsDir()
	case "triggers":
		dir = triggersDir()
	case "saves":
		dir = chainDir()
	default:
		return "", false, errors.New("unknown folder")
	}
	_ = os.MkdirAll(dir, 0o755)
	if name = strings.TrimSpace(name); name != "" {
		if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
			return "", false, errors.New("a file name only")
		}
		if !strings.HasSuffix(strings.ToLower(name), ".yaml") {
			name += ".yaml"
		}
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p, true, nil
		}
	}
	return dir, false, nil
}

func apiOpenFolder(h func(string, func(http.ResponseWriter, *http.Request))) {
	h("POST /api/v1/open-folder", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ What, Name string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		p, file, err := openFolderPath(in.What, in.Name)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		if runtime.GOOS != "windows" {
			fail(w, 400, "File Explorer is only on Windows: the folder is "+p)
			return
		}
		args := []string{p}
		if file {
			args = []string{"/select," + p}
		}
		if err := exec.Command("explorer.exe", args...).Start(); err != nil {
			fail(w, 500, err.Error())
			return
		}
		ok(w, map[string]any{"opened": p})
	})
}
