//go:build !windows

package main

import (
	"errors"
	"time"
)

const runtimeIsWindows = false

func loopbackRunning() bool                { return false }
func loopbackStart() error                 { return errors.New("loopback recording needs Windows") }
func loopbackStop()                        {}
func loopbackClip(from, to time.Time) *PCM { return nil }
