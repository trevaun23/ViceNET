//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func documentsDir() string {
	if d := os.Getenv("VICENET_DOCS"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents")
}
