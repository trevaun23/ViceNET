//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// documentsDir: the real Documents folder (it can be moved, or redirected to OneDrive).
func documentsDir() string {
	shell32 := syscall.NewLazyDLL("shell32.dll")
	ole32 := syscall.NewLazyDLL("ole32.dll")
	get := shell32.NewProc("SHGetKnownFolderPath")
	free := ole32.NewProc("CoTaskMemFree")
	// FOLDERID_Documents {FDD39AD0-238F-46AF-ADB4-6C85480369C7}
	guid := [16]byte{0xD0, 0x9A, 0xD3, 0xFD, 0x8F, 0x23, 0xAF, 0x46, 0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7}
	var p uintptr
	if r, _, _ := get.Call(uintptr(unsafe.Pointer(&guid)), 0, 0, uintptr(unsafe.Pointer(&p))); r == 0 && p != 0 {
		defer free.Call(p)
		var s []uint16
		for i := uintptr(0); ; i += 2 {
			c := *(*uint16)(unsafe.Pointer(p + i))
			if c == 0 {
				break
			}
			s = append(s, c)
		}
		return syscall.UTF16ToString(s)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents")
}
