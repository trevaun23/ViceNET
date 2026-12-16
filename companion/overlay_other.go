//go:build !windows

package main

// The overlay window is Windows-only; elsewhere (tests) the frames are only kept.
var ovLast string
var ovAnch [][4]float64

func overlaySetFrame(fr string)        { ovLast = fr }
func overlaySetAnchors(a [][4]float64) { ovAnch = a }
func runOverlay()                      {}
