//go:build windows

package main

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// WASAPI process loopback recording (the game's audio only), for the Voice Sample Harvester. The last 40 s are
// kept in a ring buffer; harvestEnd cuts one NPC's vanilla line out of it. Raw COM through syscall: no cgo.

const runtimeIsWindows = true

var (
	ole32             = syscall.NewLazyDLL("ole32.dll")
	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance = ole32.NewProc("CoCreateInstance")
	pCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	pCoUninitialize   = ole32.NewProc("CoUninitialize")
)

type comGUID struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

func mkGUID(s string) comGUID {
	var g comGUID
	var b [16]byte
	j := 0
	for i := 0; i < len(s) && j < 32; i++ {
		c := s[i]
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		default:
			continue
		}
		if j%2 == 0 {
			b[j/2] = v << 4
		} else {
			b[j/2] |= v
		}
		j++
	}
	g.d1 = uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	g.d2 = uint16(b[4])<<8 | uint16(b[5])
	g.d3 = uint16(b[6])<<8 | uint16(b[7])
	copy(g.d4[:], b[8:])
	return g
}

func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

var (
	lbMu      sync.Mutex
	lbRing    []float32
	lbPos     int   // next write index
	lbTotal   int64 // samples written ever
	lbEndAt   time.Time
	lbRate    int
	lbStop    chan struct{}
	lbRunning bool
)

func loopbackRunning() bool {
	lbMu.Lock()
	defer lbMu.Unlock()
	return lbRunning
}

func loopbackStop() {
	lbMu.Lock()
	if lbStop != nil {
		close(lbStop)
		lbStop = nil
	}
	lbMu.Unlock()
}

func loopbackStart() error {
	lbMu.Lock()
	if lbRunning {
		lbMu.Unlock()
		return nil
	}
	stop := make(chan struct{})
	lbStop = stop
	lbRunning = true
	lbMu.Unlock()
	errCh := make(chan error, 1)
	go func() {
		err := loopbackLoop(stop, errCh)
		lbMu.Lock()
		lbRunning = false
		lbMu.Unlock()
		if err != nil {
			select {
			case errCh <- err:
			default:
			}
		}
	}()
	select {
	case err := <-errCh:
		return err
	case <-time.After(1500 * time.Millisecond):
		return nil
	}
}

func hrErr(what string, hr uintptr) error {
	return fmt.Errorf("%s failed (0x%08X)", what, uint32(hr))
}

// The completion handler ActivateAudioInterfaceAsync calls back: a tiny COM object built by hand (it must also
// answer IAgileObject, or Windows refuses it).
type activateHandler struct {
	vtbl *[4]uintptr
	done chan uintptr
}

var (
	iidUnknown       = mkGUID("00000000-0000-0000-C000-000000000046")
	iidAgile         = mkGUID("94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90")
	iidActivateDone  = mkGUID("41D949AB-9862-444A-80F6-C261334DA5EB")
	activateVtbl     [4]uintptr
	activateVtblOnce sync.Once
	activeHandler    *activateHandler // kept reachable while Windows holds it
	mmdevapi         = syscall.NewLazyDLL("mmdevapi.dll")
	pActivateAsync   = mmdevapi.NewProc("ActivateAudioInterfaceAsync")
	pCreateEventW    = syscall.NewLazyDLL("kernel32.dll").NewProc("CreateEventW")
)

func handlerVtbl() *[4]uintptr {
	activateVtblOnce.Do(func() {
		activateVtbl[0] = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
			g := *(*comGUID)(unsafe.Pointer(riid))
			if g == iidUnknown || g == iidAgile || g == iidActivateDone {
				*(*uintptr)(unsafe.Pointer(ppv)) = this
				return 0
			}
			*(*uintptr)(unsafe.Pointer(ppv)) = 0
			return 0x80004002 // E_NOINTERFACE
		})
		activateVtbl[1] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		activateVtbl[2] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		activateVtbl[3] = syscall.NewCallback(func(this, op uintptr) uintptr {
			h := (*activateHandler)(unsafe.Pointer(this))
			select {
			case h.done <- op:
			default:
			}
			return 0
		})
	})
	return &activateVtbl
}

// loopbackLoop records the game's audio only: WASAPI process loopback (Windows 10 2004 / 11 and newer) of the
// game process and its children. Music, videos and calls from other programs, and ViceNet's own voices, are
// not in it.
func loopbackLoop(stop chan struct{}, started chan error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
	defer pCoUninitialize.Call()

	pid := gamePID
	if pid == 0 {
		return errors.New("the game's process id isn't known yet (start the game with ViceNet installed)")
	}
	if pActivateAsync.Find() != nil {
		return errors.New("recording only the game's audio needs Windows 10 version 2004 or newer")
	}
	iidClient := mkGUID("1CB9AD4C-DBFA-4C32-B178-C2F568A703B2")
	iidCapture := mkGUID("C8ADBD64-E71E-48A0-A4DE-185C395CD317")
	// AUDIOCLIENT_ACTIVATION_PARAMS {PROCESS_LOOPBACK, {pid, INCLUDE_TARGET_PROCESS_TREE}} in a VT_BLOB PROPVARIANT
	params := [3]uint32{1, pid, 0}
	var pv [24]byte
	*(*uint16)(unsafe.Pointer(&pv[0])) = 65 // VT_BLOB
	*(*uint32)(unsafe.Pointer(&pv[8])) = uint32(unsafe.Sizeof(params))
	*(*uintptr)(unsafe.Pointer(&pv[16])) = uintptr(unsafe.Pointer(&params))
	path, _ := syscall.UTF16PtrFromString(`VAD\Process_Loopback`)
	h := &activateHandler{vtbl: handlerVtbl(), done: make(chan uintptr, 1)}
	activeHandler = h
	var op uintptr
	hr, _, _ := pActivateAsync.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&iidClient)), uintptr(unsafe.Pointer(&pv)),
		uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&op)))
	if hr != 0 {
		return hrErr("ActivateAudioInterfaceAsync (game audio only)", hr)
	}
	defer comRelease(op)
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		return errors.New("Windows didn't open the game's audio stream (needs Windows 10 version 2004 or newer)")
	}
	runtime.KeepAlive(&params)
	runtime.KeepAlive(&pv)
	runtime.KeepAlive(path)
	var actHr, client uintptr
	if hr = comCall(op, 3, uintptr(unsafe.Pointer(&actHr)), uintptr(unsafe.Pointer(&client))); hr != 0 || actHr != 0 || client == 0 { // GetActivateResult
		if hr == 0 {
			hr = actHr
		}
		return hrErr("activating the game's audio stream", hr)
	}
	defer comRelease(client)
	// Process loopback has no mix format: ask for 48 kHz stereo 16-bit and let Windows convert.
	wf := waveFormatEx{FormatTag: 1, Channels: 2, SamplesPerSec: 48000, BitsPerSample: 16, BlockAlign: 4, AvgBytesPerSec: 48000 * 4}
	const loopbackFlags = 0x00020000 | 0x00040000 | 0x80000000 | 0x08000000                              // LOOPBACK | EVENTCALLBACK | AUTOCONVERTPCM | SRC_DEFAULT_QUALITY
	if hr = comCall(client, 3, 0, loopbackFlags, 2000000, 0, uintptr(unsafe.Pointer(&wf)), 0); hr != 0 { // Initialize (200 ms)
		return hrErr("IAudioClient.Initialize (game audio)", hr)
	}
	ev, _, _ := pCreateEventW.Call(0, 0, 0, 0)
	if ev != 0 {
		defer syscall.CloseHandle(syscall.Handle(ev))
		comCall(client, 13, ev) // SetEventHandle (we still poll)
	}
	var capture uintptr
	if hr = comCall(client, 14, uintptr(unsafe.Pointer(&iidCapture)), uintptr(unsafe.Pointer(&capture))); hr != 0 { // GetService
		return hrErr("GetService(IAudioCaptureClient)", hr)
	}
	defer comRelease(capture)
	if hr = comCall(client, 10); hr != 0 { // Start
		return hrErr("IAudioClient.Start", hr)
	}
	defer comCall(client, 11) // Stop
	isFloat := false
	ch := int(wf.Channels)
	if ch < 1 {
		ch = 1
	}
	lbMu.Lock()
	lbRate = int(wf.SamplesPerSec)
	lbRing = make([]float32, lbRate*40)
	lbPos, lbTotal = 0, 0
	lbMu.Unlock()
	logf("voice harvester: recording the game's audio only (process %d, %d Hz, %d ch)", pid, wf.SamplesPerSec, ch)
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return nil
		case <-tick.C:
		}
		for {
			var packet uint32
			if comCall(capture, 5, uintptr(unsafe.Pointer(&packet))) != 0 || packet == 0 { // GetNextPacketSize
				break
			}
			var data uintptr
			var frames, flags uint32
			if hr := comCall(capture, 3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)), 0, 0); hr != 0 {
				return hrErr("GetBuffer", hr)
			}
			mono := make([]float32, frames)
			if flags&2 == 0 && data != 0 { // not AUDCLNT_BUFFERFLAGS_SILENT
				if isFloat {
					src := unsafe.Slice((*float32)(unsafe.Pointer(data)), int(frames)*ch)
					for f := 0; f < int(frames); f++ {
						var s float32
						for c := 0; c < ch; c++ {
							s += src[f*ch+c]
						}
						mono[f] = s / float32(ch)
					}
				} else {
					src := unsafe.Slice((*int16)(unsafe.Pointer(data)), int(frames)*ch)
					for f := 0; f < int(frames); f++ {
						var s float32
						for c := 0; c < ch; c++ {
							s += float32(src[f*ch+c]) / 32768
						}
						mono[f] = s / float32(ch)
					}
				}
			}
			comCall(capture, 4, uintptr(frames)) // ReleaseBuffer
			lbMu.Lock()
			for _, v := range mono {
				lbRing[lbPos] = v
				lbPos = (lbPos + 1) % len(lbRing)
			}
			lbTotal += int64(len(mono))
			lbEndAt = time.Now()
			lbMu.Unlock()
		}
	}
}

// loopbackClip: what played between from and to (if still in the ring buffer).
func loopbackClip(from, to time.Time) *PCM {
	lbMu.Lock()
	defer lbMu.Unlock()
	if lbRate == 0 || len(lbRing) == 0 || lbEndAt.IsZero() {
		return nil
	}
	back := func(t time.Time) int { return int(lbEndAt.Sub(t).Seconds() * float64(lbRate)) }
	a, b := back(from), back(to)
	if b < 0 {
		b = 0
	}
	if a > len(lbRing) || a > int(lbTotal) || a <= b {
		return nil
	}
	n := a - b
	out := &PCM{Rate: lbRate, Data: make([]int16, n)}
	start := (lbPos - a + len(lbRing)*2) % len(lbRing)
	for i := 0; i < n; i++ {
		v := lbRing[(start+i)%len(lbRing)] * 32767
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		out.Data[i] = int16(v)
	}
	return out
}

var _ = errors.New
