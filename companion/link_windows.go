//go:build windows

package main

import (
	"bytes"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procCreateNamedPipeW = kernel32.NewProc("CreateNamedPipeW")
	procConnectNamedPipe = kernel32.NewProc("ConnectNamedPipe")
	procDisconnectPipe   = kernel32.NewProc("DisconnectNamedPipe")
	procPeekNamedPipe    = kernel32.NewProc("PeekNamedPipe")
	procCreateMutexW     = kernel32.NewProc("CreateMutexW")
	procOpenProcess      = kernel32.NewProc("OpenProcess")
	procWaitForSingleObj = kernel32.NewProc("WaitForSingleObject")
)

const (
	pipeAccessDuplex   = 0x3
	pipeTypeByte       = 0x0
	pipeReadModeByte   = 0x0
	pipeWait           = 0x0
	errorPipeConnected = 535
	errorAlreadyExists = 183
)

// runGameLink serves \\.\pipe\ViceNet. One goroutine does all pipe I/O and never blocks on a read
// (it peeks first): a synchronous pipe handle serializes reads and writes, so a blocking read would
// hold up commands to the game.
func runGameLink() {
	name, _ := syscall.UTF16PtrFromString(`\\.\pipe\ViceNet`)
	for {
		h, _, err := procCreateNamedPipeW.Call(uintptr(unsafe.Pointer(name)), pipeAccessDuplex,
			pipeTypeByte|pipeReadModeByte|pipeWait, 1, 1<<20, 1<<20, 0, 0)
		if syscall.Handle(h) == syscall.InvalidHandle {
			logf("can't create the game pipe: %v", err)
			time.Sleep(3 * time.Second)
			continue
		}
		r, _, err := procConnectNamedPipe.Call(h, 0)
		if r == 0 && err.(syscall.Errno) != errorPipeConnected {
			syscall.CloseHandle(syscall.Handle(h))
			time.Sleep(time.Second)
			continue
		}
		servePipe(syscall.Handle(h))
		procDisconnectPipe.Call(h)
		syscall.CloseHandle(syscall.Handle(h))
		onGameDisconnected()
	}
}

func servePipe(h syscall.Handle) {
	// Drop commands queued while no game was connected.
	for len(cmdCh) > 0 {
		<-cmdCh
	}
	var acc []byte
	buf := make([]byte, 256*1024)
	for {
		busy := false
		var avail uint32
		r, _, _ := procPeekNamedPipe.Call(uintptr(h), 0, 0, 0, uintptr(unsafe.Pointer(&avail)), 0)
		if r == 0 {
			return
		}
		if avail > 0 {
			n := avail
			if n > uint32(len(buf)) {
				n = uint32(len(buf))
			}
			var got uint32
			if err := syscall.ReadFile(h, buf[:n], &got, nil); err != nil {
				return
			}
			acc = append(acc, buf[:got]...)
			for {
				i := bytes.IndexByte(acc, '\n')
				if i < 0 {
					break
				}
				line := append([]byte(nil), acc[:i]...)
				queueGameLine(line)
				acc = acc[i+1:]
			}
			if len(acc) > 8<<20 {
				acc = nil
			}
			busy = true
		}
		var out bytes.Buffer
		for len(cmdCh) > 0 && out.Len() < 512*1024 {
			out.WriteString(<-cmdCh)
			out.WriteByte('\n')
		}
		if out.Len() > 0 {
			var w uint32
			if err := syscall.WriteFile(h, out.Bytes(), &w, nil); err != nil {
				return
			}
			busy = true
		}
		if !busy {
			time.Sleep(4 * time.Millisecond)
		}
	}
}

func singleInstance() bool {
	name, _ := syscall.UTF16PtrFromString(`Local\ViceNetCompanion`)
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return true
	}
	if e, ok := err.(syscall.Errno); ok && e == errorAlreadyExists {
		return false
	}
	return true // keep the handle open for the process lifetime
}

func waitForProcessExit(pid int) {
	const synchronize = 0x00100000
	h, _, _ := procOpenProcess.Call(synchronize, 0, uintptr(pid))
	if h == 0 {
		// Can't watch it: poll for the pipe going quiet instead.
		for {
			time.Sleep(10 * time.Second)
			worldMu.RLock()
			gone := !connected && time.Since(lastSnapAt) > 60*time.Second && !lastSnapAt.IsZero()
			worldMu.RUnlock()
			if gone {
				return
			}
		}
	}
	procWaitForSingleObj.Call(h, 0xFFFFFFFF)
}
