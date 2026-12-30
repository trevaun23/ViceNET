//go:build windows

package main

import (
	"errors"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Audio out and microphone in through winmm (waveOut / waveIn). Buffers and headers live in memory
// from VirtualAlloc, so the Go garbage collector never touches what the driver is using.

var (
	winmm             = syscall.NewLazyDLL("winmm.dll")
	pWaveOutOpen      = winmm.NewProc("waveOutOpen")
	pWaveOutPrepare   = winmm.NewProc("waveOutPrepareHeader")
	pWaveOutWrite     = winmm.NewProc("waveOutWrite")
	pWaveOutUnprepare = winmm.NewProc("waveOutUnprepareHeader")
	pWaveOutReset     = winmm.NewProc("waveOutReset")
	pWaveOutPause     = winmm.NewProc("waveOutPause")
	pWaveOutRestart   = winmm.NewProc("waveOutRestart")
	pWaveOutClose     = winmm.NewProc("waveOutClose")
	pWaveInOpen       = winmm.NewProc("waveInOpen")
	pWaveInPrepare    = winmm.NewProc("waveInPrepareHeader")
	pWaveInAddBuffer  = winmm.NewProc("waveInAddBuffer")
	pWaveInStart      = winmm.NewProc("waveInStart")
	pWaveInReset      = winmm.NewProc("waveInReset")
	pWaveInUnprepare  = winmm.NewProc("waveInUnprepareHeader")
	pWaveInClose      = winmm.NewProc("waveInClose")
	pVirtualAlloc     = kernel32.NewProc("VirtualAlloc")
	pVirtualFree      = kernel32.NewProc("VirtualFree")
)

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	CbSize         uint16
}

type waveHdr struct {
	Data          uintptr
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

const (
	waveMapper = 0xFFFFFFFF
	whdrDone   = 1
	hdrSize    = uint32(unsafe.Sizeof(waveHdr{}))
)

func valloc(n int) uintptr {
	p, _, _ := pVirtualAlloc.Call(0, uintptr(n), 0x3000, 0x04) // MEM_COMMIT|MEM_RESERVE, PAGE_READWRITE
	return p
}
func vfree(p uintptr) { pVirtualFree.Call(p, 0, 0x8000) }

func hdrAt(base uintptr, i int) *waveHdr {
	return (*waveHdr)(unsafe.Pointer(base + uintptr(i)*uintptr(hdrSize)))
}

func i16slice(p uintptr, n int) []int16 { return unsafe.Slice((*int16)(unsafe.Pointer(p)), n) }

var audioMu sync.Mutex // one voice at a time

// playPositional plays mono audio in stereo, re-aiming it every 40 ms at where the speaker is right now
// (pan, distance volume and muffling).
func playPositional(pcm *PCM, pedID string, volume float64) {
	audioMu.Lock()
	defer audioMu.Unlock()
	if err := playWave(pcm, func() (float64, float64, float64) { return spatialFor(pedID, volume) }, true); err != nil {
		logf("audio: %v", err)
		time.Sleep(pcm.Duration())
	}
}

// playTest plays a dashboard test line: centred, and it doesn't wait for the game.
func playTest(pcm *PCM, volume float64) {
	audioMu.Lock()
	defer audioMu.Unlock()
	if err := playWave(pcm, func() (float64, float64, float64) { return volume, volume, 0 }, false); err != nil {
		logf("audio: %v", err)
	}
}

// playWave plays the audio; with pausable, it pauses while the game is paused or in the background and
// resumes where it stopped (and gives up if the game is gone for a minute).
func playWave(pcm *PCM, gains func() (float64, float64, float64), pausable bool) error {
	// Keep speaker output (including its tail) out of hands-free recognition.
	autoMuteUntil.Store(1<<63 - 1)
	defer func() { autoMuteUntil.Store(time.Now().Add(350 * time.Millisecond).UnixNano()) }()
	if pcm == nil || (len(pcm.Data) == 0 && pcm.Stream == nil) {
		return nil
	}
	// (2.1.65) a line still being made: its samples are read as they arrive; a short head start (0.25 s, or all of
	// it) first, so the speaker doesn't stutter while the rest is made
	data := pcm.Data
	streamDone := true
	if pcm.Stream != nil {
		for t0 := time.Now(); time.Since(t0) < 10*time.Second; time.Sleep(10 * time.Millisecond) {
			d, done := pcm.Stream.view()
			if done || len(d) >= pcm.Rate/4 {
				break
			}
		}
		data, streamDone = pcm.Stream.view()
	}
	more := func() {
		if !streamDone {
			data, streamDone = pcm.Stream.view()
		}
	}
	f := waveFormatEx{FormatTag: 1, Channels: 2, SamplesPerSec: uint32(pcm.Rate), BitsPerSample: 16, BlockAlign: 4, AvgBytesPerSec: uint32(pcm.Rate) * 4}
	var h uintptr
	if r, _, _ := pWaveOutOpen.Call(uintptr(unsafe.Pointer(&h)), waveMapper, uintptr(unsafe.Pointer(&f)), 0, 0, 0); r != 0 {
		return errors.New("waveOutOpen failed (no audio device?)")
	}
	defer pWaveOutClose.Call(h)
	const nbuf = 4
	chunk := pcm.Rate / 25 // 40 ms: about 120 ms from a move in game to the ears
	mem := valloc(nbuf*int(hdrSize) + nbuf*chunk*4)
	if mem == 0 {
		return errors.New("out of memory")
	}
	defer vfree(mem)
	bufBase := mem + uintptr(nbuf)*uintptr(hdrSize)
	pos := 0
	var mx spatialMixer
	fill := func(i int) bool {
		more()
		for !streamDone && pos+chunk > len(data) { // the next piece isn't made yet: wait for it (up to 5 s)
			t0 := time.Now()
			for !streamDone && pos+chunk > len(data) && time.Since(t0) < 5*time.Second {
				time.Sleep(5 * time.Millisecond)
				more()
			}
			if time.Since(t0) >= 5*time.Second {
				streamDone = true // given up on the rest
			}
		}
		if pos >= len(data) {
			return false
		}
		n := chunk
		if pos+n > len(data) {
			n = len(data) - pos
		}
		l, r, m := gains()
		out := i16slice(bufBase+uintptr(i*chunk*4), n*2)
		mx.mix(data[pos:pos+n], out, l, r, m)
		pos += n
		hd := hdrAt(mem, i)
		*hd = waveHdr{Data: bufBase + uintptr(i*chunk*4), BufferLength: uint32(n * 4)}
		pWaveOutPrepare.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
		pWaveOutWrite.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
		return true
	}
	cut := speechCut.Load() // (2.1.35) the player spoke: this line stops
	queued := [nbuf]bool{}
	for i := 0; i < nbuf; i++ {
		queued[i] = fill(i)
	}
	deadline := time.Now().Add(time.Duration(float64(len(data))/float64(pcm.Rate)*float64(time.Second)) + 5*time.Second)
	for {
		if !streamDone { // still arriving: the end moves with it
			deadline = time.Now().Add(time.Duration(float64(len(data)-pos)/float64(pcm.Rate)*float64(time.Second)) + 6*time.Second)
		}
		any := false
		for i := 0; i < nbuf; i++ {
			if !queued[i] {
				continue
			}
			any = true
			hd := hdrAt(mem, i)
			if hd.Flags&whdrDone != 0 {
				pWaveOutUnprepare.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
				queued[i] = fill(i)
			}
		}
		if !any {
			break
		}
		if pausable && !gameActive() {
			pWaveOutPause.Call(h)
			t0 := time.Now()
			gone := time.Time{}
			for !gameActive() {
				st := gameState()
				if st == "not running" {
					if gone.IsZero() {
						gone = time.Now()
					} else if time.Since(gone) > time.Minute {
						break
					}
				} else {
					gone = time.Time{}
				}
				time.Sleep(50 * time.Millisecond)
			}
			deadline = deadline.Add(time.Since(t0))
			if !gameActive() {
				deadline = time.Now() // gave up: stop below
			} else {
				pWaveOutRestart.Call(h)
			}
		}
		if pausable && speechCut.Load() != cut {
			deadline = time.Now()
		}
		if time.Now().After(deadline) {
			pWaveOutReset.Call(h)
			for i := 0; i < nbuf; i++ {
				pWaveOutUnprepare.Call(h, uintptr(unsafe.Pointer(hdrAt(mem, i))), uintptr(hdrSize))
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil
}

// ---------------------------------------------------------------- microphone

type micRec struct {
	h    uintptr
	mem  uintptr
	stop chan struct{}
	done chan []int16
}

// micStart and micStop are serialized by inputMu, including device teardown.
var micCur *micRec

func micStart(auto *autoMic) error {
	if micCur != nil {
		return nil
	}
	f := waveFormatEx{FormatTag: 1, Channels: 1, SamplesPerSec: micRate, BitsPerSample: 16, BlockAlign: 2, AvgBytesPerSec: micRate * 2}
	var h uintptr
	if r, _, _ := pWaveInOpen.Call(uintptr(unsafe.Pointer(&h)), waveMapper, uintptr(unsafe.Pointer(&f)), 0, 0, 0); r != 0 {
		return errors.New("no microphone (waveInOpen failed)")
	}
	nbuf := 8
	chunk := micRate / 4 // 250 ms
	if auto != nil {
		nbuf, chunk = 16, speechFrame
	}
	mem := valloc(nbuf*int(hdrSize) + nbuf*chunk*2)
	if mem == 0 {
		pWaveInClose.Call(h)
		return errors.New("could not allocate microphone buffers")
	}
	bufBase := mem + uintptr(nbuf)*uintptr(hdrSize)
	for i := 0; i < nbuf; i++ {
		hd := hdrAt(mem, i)
		*hd = waveHdr{Data: bufBase + uintptr(i*chunk*2), BufferLength: uint32(chunk * 2)}
		pWaveInPrepare.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
		pWaveInAddBuffer.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
	}
	if r, _, _ := pWaveInStart.Call(h); r != 0 {
		pWaveInReset.Call(h)
		for i := 0; i < nbuf; i++ {
			pWaveInUnprepare.Call(h, uintptr(unsafe.Pointer(hdrAt(mem, i))), uintptr(hdrSize))
		}
		pWaveInClose.Call(h)
		vfree(mem)
		return errors.New("could not start microphone")
	}
	m := &micRec{h: h, mem: mem, stop: make(chan struct{}), done: make(chan []int16, 1)}
	micCur = m
	go func() {
		var all []int16
		next := 0 // buffers complete in order
		collect := func(requeue bool) {
			for k := 0; k < nbuf; k++ {
				hd := hdrAt(mem, next)
				if hd.Flags&whdrDone == 0 {
					return
				}
				n := int(hd.BytesRecorded / 2)
				if auto == nil {
					all = append(all, i16slice(hd.Data, n)...)
				} else if requeue && n == speechFrame {
					auto.frame(i16slice(hd.Data, n))
				}
				pWaveInUnprepare.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
				if requeue {
					hd.Flags, hd.BytesRecorded = 0, 0
					pWaveInPrepare.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
					pWaveInAddBuffer.Call(h, uintptr(unsafe.Pointer(hd)), uintptr(hdrSize))
				}
				next = (next + 1) % nbuf
			}
		}
		limit := time.Now().Add(30 * time.Second)
	loop:
		for auto != nil || time.Now().Before(limit) {
			select {
			case <-m.stop:
				break loop
			case <-time.After(30 * time.Millisecond):
				collect(true)
			}
		}
		pWaveInReset.Call(h) // marks pending buffers done
		collect(false)
		for i := 0; i < nbuf; i++ {
			pWaveInUnprepare.Call(h, uintptr(unsafe.Pointer(hdrAt(mem, i))), uintptr(hdrSize))
		}
		pWaveInClose.Call(h)
		vfree(mem)
		m.done <- all
	}()
	return nil
}

func micStop() *PCM {
	m := micCur
	micCur = nil
	if m == nil {
		return nil
	}
	close(m.stop)
	select {
	case data := <-m.done:
		return &PCM{Rate: micRate, Data: data}
	case <-time.After(5 * time.Second):
		return nil
	}
}
