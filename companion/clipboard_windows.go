//go:build windows

package main

// (2.2.45) Windows' clipboard for the text boxes (Ctrl+C / Ctrl+X / Ctrl+V): Unicode text only.

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32clip    = syscall.NewLazyDLL("kernel32.dll")
	pOpenClipboard  = user32.NewProc("OpenClipboard")
	pCloseClipboard = user32.NewProc("CloseClipboard")
	pEmptyClipboard = user32.NewProc("EmptyClipboard")
	pGetClipData    = user32.NewProc("GetClipboardData")
	pSetClipData    = user32.NewProc("SetClipboardData")
	pIsFormatAvail  = user32.NewProc("IsClipboardFormatAvailable")
	pGlobalAlloc    = kernel32clip.NewProc("GlobalAlloc")
	pGlobalFree     = kernel32clip.NewProc("GlobalFree")
	pGlobalLock     = kernel32clip.NewProc("GlobalLock")
	pGlobalUnlock   = kernel32clip.NewProc("GlobalUnlock")
	pRtlMoveMemory  = kernel32clip.NewProc("RtlMoveMemory")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

func openClip() bool {
	for i := 0; i < 10; i++ { // another program may hold it a moment
		if r, _, _ := pOpenClipboard.Call(0); r != 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func clipboardGet() string {
	if r, _, _ := pIsFormatAvail.Call(cfUnicodeText); r == 0 {
		return ""
	}
	if !openClip() {
		return ""
	}
	defer pCloseClipboard.Call()
	h, _, _ := pGetClipData.Call(cfUnicodeText)
	if h == 0 {
		return ""
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return ""
	}
	defer pGlobalUnlock.Call(h)
	var u []uint16
	for i := 0; i < 1<<16; i++ { // at most 64k letters
		c := *(*uint16)(unsafe.Pointer(p + uintptr(i)*2))
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return syscall.UTF16ToString(u)
}

func clipboardSet(s string) {
	u, err := syscall.UTF16FromString(s)
	if err != nil || !openClip() {
		return
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	n := uintptr(len(u) * 2)
	h, _, _ := pGlobalAlloc.Call(gmemMoveable, n)
	if h == 0 {
		return
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return
	}
	pRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&u[0])), n)
	pGlobalUnlock.Call(h)
	if r, _, _ := pSetClipData.Call(cfUnicodeText, h); r == 0 {
		pGlobalFree.Call(h) // not taken: still ours
	}
}
