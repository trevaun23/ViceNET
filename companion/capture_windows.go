//go:build windows

package main

import (
	"errors"
	"image"
	"sync"
	"syscall"
	"unsafe"
)

// captureGame copies the game window's client area from the screen (BitBlt from the desktop DC). It works in
// borderless / windowed mode, which is also what ViceHook's overlay needs. The game window is the biggest
// visible top-level window of the process that started ViceNet (the game).

var (
	user32                    = syscall.NewLazyDLL("user32.dll")
	gdi32                     = syscall.NewLazyDLL("gdi32.dll")
	pEnumWindows              = user32.NewProc("EnumWindows")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pIsIconic                 = user32.NewProc("IsIconic")
	pGetClientRect            = user32.NewProc("GetClientRect")
	pClientToScreen           = user32.NewProc("ClientToScreen")
	pGetDC                    = user32.NewProc("GetDC")
	pReleaseDC                = user32.NewProc("ReleaseDC")
	pCreateCompatibleDC       = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap   = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject             = gdi32.NewProc("SelectObject")
	pBitBlt                   = gdi32.NewProc("BitBlt")
	pGetDIBits                = gdi32.NewProc("GetDIBits")
	pDeleteObject             = gdi32.NewProc("DeleteObject")
	pDeleteDC                 = gdi32.NewProc("DeleteDC")
)

var gamePID uint32

type rect struct{ L, T, R, B int32 }
type point struct{ X, Y int32 }

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// One callback for the process lifetime: Go can only create a limited number of them.
var (
	enumMu       sync.Mutex
	enumBest     uintptr
	enumBestArea int32
	enumCB       = syscall.NewCallback(func(h uintptr, _ uintptr) uintptr {
		var pid uint32
		pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
		if pid != gamePID {
			return 1
		}
		if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
			return 1
		}
		var r rect
		pGetClientRect.Call(h, uintptr(unsafe.Pointer(&r)))
		if a := (r.R - r.L) * (r.B - r.T); a > enumBestArea {
			enumBest, enumBestArea = h, a
		}
		return 1
	})
)

func findGameWindow() uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumBest, enumBestArea = 0, 0
	pEnumWindows.Call(enumCB, 0)
	return enumBest
}

func captureGame() (image.Image, error) {
	if gamePID == 0 {
		return nil, errors.New("game process unknown")
	}
	hwnd := findGameWindow()
	if hwnd == 0 {
		return nil, errors.New("game window not found")
	}
	if ic, _, _ := pIsIconic.Call(hwnd); ic != 0 {
		return nil, errors.New("game window is minimised")
	}
	// (2.0.64) only when the game is the window in front: it copies the screen, so with Discord or anything else
	// over the game it sent that (your desktop) to the vision model instead
	if fg, _, _ := pGetForegroundWindowO.Call(); fg != hwnd && fg != ovHwndNow() {
		return nil, errors.New("the game isn't the window in front")
	}
	var r rect
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	w, h := int(r.R-r.L), int(r.B-r.T)
	if w < 64 || h < 64 {
		return nil, errors.New("game window too small")
	}
	var pt point
	pClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	back := func() {} // (2.0.77) ViceNet's HUD is in Omnisight's pictures too now (as in any screenshot)
	defer back()
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen)
	mem, _, _ := pCreateCompatibleDC.Call(screen)
	defer pDeleteDC.Call(mem)
	bmp, _, _ := pCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(mem, bmp)
	const srccopy, captureblt = 0x00CC0020, 0x40000000
	ok, _, _ := pBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(pt.X), uintptr(pt.Y), srccopy|captureblt)
	pSelectObject.Call(mem, old)
	if ok == 0 {
		return nil, errors.New("screen copy failed")
	}
	hdr := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	buf := make([]byte, w*h*4)
	if n, _, _ := pGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&hdr)), 0); n == 0 {
		return nil, errors.New("reading the screen copy failed")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[i*4+0] = buf[i*4+2]
		img.Pix[i*4+1] = buf[i*4+1]
		img.Pix[i*4+2] = buf[i*4+0]
		img.Pix[i*4+3] = 255
	}
	return img, nil
}
