//go:build !windows

package main

import (
	"errors"
	"image"
	"image/png"
	"os"
)

var gamePID uint32

// Development stand-in: VICENET_TEST_IMAGE=<png> is used as the "screenshot".
func captureGame() (image.Image, error) {
	f, err := os.Open(os.Getenv("VICENET_TEST_IMAGE"))
	if err != nil {
		return nil, errors.New("screen capture needs Windows")
	}
	defer f.Close()
	return png.Decode(f)
}
