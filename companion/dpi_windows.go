//go:build windows

package main

import "syscall"

// (2.0.65) ViceNet.exe draws its overlay (subtitles, the F3 text box, the F2 phone) in real screen pixels.
// Without saying it's DPI aware, Windows gave it a scaled-down picture of the screen on a display with scaling
// above 100% and stretched the overlay back up: blurry, pixelated letters. Per-monitor aware (v2), else system
// aware on older Windows.
func init() {
	user32 := syscall.NewLazyDLL("user32.dll")
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		const perMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
		if r, _, _ := p.Call(perMonitorV2); r != 0 {
			return
		}
	}
	if p := user32.NewProc("SetProcessDPIAware"); p.Find() == nil {
		p.Call()
	}
}
