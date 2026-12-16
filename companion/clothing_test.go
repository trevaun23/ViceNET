package main

import "testing"

func TestClothingItems(t *testing.T) {
	old := baseDir
	baseDir = ".."
	defer func() { baseDir = old }()
	l := clothingItems()
	if len(l) < 4800 {
		t.Fatalf("%d pieces", len(l))
	}
	if n := clothingName("00233EB5"); n != "Leonida Cocktail T-Shirt, Light Blue" {
		t.Fatalf("name: %q", n)
	}
	if n := clothingName("0x0008a1ae"); n != "Retro Zipped Windbreaker, Earthy Green" {
		t.Fatalf("name: %q", n)
	}
}
