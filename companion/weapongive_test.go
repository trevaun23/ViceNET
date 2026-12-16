package main

import (
	"path/filepath"
	"testing"
)

func TestIsWeaponWordGameNames(t *testing.T) {
	old := baseDir
	baseDir, _ = filepath.Abs("..")
	defer func() { baseDir = old }()
	if !isWeaponWord("take my gun") {
		t.Fatal("generic words still count")
	}
	if isWeaponWord("take my sunglasses") {
		t.Fatal("not a weapon")
	}
	if runtimeDataDir() == "" {
		t.Skip("no runtime data here")
	}
	if !isWeaponWord("here, have my Duke 556") {
		t.Fatal("the game's own weapon name should count")
	}
}
