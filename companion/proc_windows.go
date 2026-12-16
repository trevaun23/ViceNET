//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// Child processes (whisper-server) live in a job object that closes with ViceNet.exe, so they never
// outlive it, even if ViceNet crashes.

var (
	k32                      = syscall.NewLazyDLL("kernel32.dll")
	pCreateJobObjectW        = k32.NewProc("CreateJobObjectW")
	pSetInformationJobObject = k32.NewProc("SetInformationJobObject")
	pAssignProcessToJob      = k32.NewProc("AssignProcessToJobObject")
	pOpenProcess             = k32.NewProc("OpenProcess")
	jobHandle                uintptr
)

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func bindToViceNet(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if jobHandle == 0 {
		h, _, _ := pCreateJobObjectW.Call(0, 0)
		if h == 0 {
			return
		}
		// JOBOBJECT_EXTENDED_LIMIT_INFORMATION (144 bytes on x64); LimitFlags at offset 16
		var info [144]byte
		*(*uint32)(unsafe.Pointer(&info[16])) = 0x2000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		pSetInformationJobObject.Call(h, 9, uintptr(unsafe.Pointer(&info[0])), uintptr(len(info)))
		jobHandle = h
	}
	ph, _, _ := pOpenProcess.Call(0x0001|0x0100, 0, uintptr(cmd.Process.Pid)) // PROCESS_TERMINATE | PROCESS_SET_QUOTA
	if ph != 0 {
		pAssignProcessToJob.Call(jobHandle, ph)
		syscall.CloseHandle(syscall.Handle(ph))
	}
}
