//go:build windows

package main

import (
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// The in-game UI overlay (1.15, VISE). VISE gives plugins no way to draw, so ViceNet.exe draws the text box,
// menus, subtitles, overhead lines, the phone and notices itself: a transparent, click-through, always-on-top
// window that covers the game window's client area and is shown only while the game is in front. It renders
// the same draw list ViceNet.asi used to draw (R rects, T text, I images, A overhead lines), with the
// overhead lines placed where ViceNet.asi says each ped's head is on screen. It's left out of screenshots
// (Omnisight sees the game, not the UI).

var (
	pRegisterClassExW         = user32.NewProc("RegisterClassExW")
	pCreateWindowExW          = user32.NewProc("CreateWindowExW")
	pDefWindowProcW           = user32.NewProc("DefWindowProcW")
	pShowWindow               = user32.NewProc("ShowWindow")
	pSetWindowPos             = user32.NewProc("SetWindowPos")
	pUpdateLayeredWindow      = user32.NewProc("UpdateLayeredWindow")
	pPeekMessageW             = user32.NewProc("PeekMessageW")
	pTranslateMessage         = user32.NewProc("TranslateMessage")
	pDispatchMessageW         = user32.NewProc("DispatchMessageW")
	pGetForegroundWindowO     = user32.NewProc("GetForegroundWindow")
	pSetWindowDisplayAffinity = user32.NewProc("SetWindowDisplayAffinity")
	pCreateDIBSection         = gdi32.NewProc("CreateDIBSection")
	pCreateFontW              = gdi32.NewProc("CreateFontW")
	pSetTextColor             = gdi32.NewProc("SetTextColor")
	pSetBkMode                = gdi32.NewProc("SetBkMode")
	pTextOutW                 = gdi32.NewProc("TextOutW")
	pGetTextExtentPoint32W    = gdi32.NewProc("GetTextExtentPoint32W")
	pGdiFlush                 = gdi32.NewProc("GdiFlush")
	pGetModuleHandleW         = syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

type ovCmd struct {
	t            byte
	x, y, w, h   float64
	rgba         uint32
	align        int
	text         string
	anchor       int
	up, dy, size float64
}

var (
	ovMu      sync.Mutex
	ovCmds    []ovCmd
	ovAnchors [][4]float64
	ovDirty   = true
	ovActive  bool // a frame has come in (the overlay is in use)
)

// overlaySetFrame: the draw list runUI sends to the plugin, kept here to draw.
func overlaySetFrame(fr string) {
	var cmds []ovCmd
	ids := map[string]int{}
	for _, l := range strings.Split(fr, "\n") {
		f := strings.Split(l, "\t")
		if len(f) == 0 || f[0] == "" {
			continue
		}
		num := func(i int) float64 {
			if i < len(f) {
				v, _ := strconv.ParseFloat(f[i], 64)
				return v
			}
			return 0
		}
		hex := func(i int) uint32 {
			if i < len(f) {
				v, _ := strconv.ParseUint(f[i], 16, 32)
				return uint32(v)
			}
			return 0
		}
		switch f[0] {
		case "R":
			cmds = append(cmds, ovCmd{t: 'R', x: num(1), y: num(2), w: num(3), h: num(4), rgba: hex(5)})
		case "T":
			if len(f) >= 7 {
				a, _ := strconv.Atoi(f[5])
				cmds = append(cmds, ovCmd{t: 'T', x: num(1), y: num(2), size: num(3), rgba: hex(4), align: a, text: strings.Join(f[6:], " ")})
			}
		case "I":
			if len(f) >= 7 {
				cmds = append(cmds, ovCmd{t: 'I', x: num(1), y: num(2), w: num(3), h: num(4), rgba: 0xFFFFFF00 | hex(5)&0xFF, text: strings.Join(f[6:], " ")})
			}
		case "A":
			if len(f) >= 7 {
				k, ok := ids[f[1]]
				if !ok {
					k = len(ids)
					ids[f[1]] = k
				}
				cmds = append(cmds, ovCmd{t: 'A', anchor: k, up: num(2), dy: num(3), size: num(4), rgba: hex(5), text: strings.Join(f[6:], " ")})
			}
		}
	}
	ovMu.Lock()
	ovCmds, ovDirty, ovActive = cmds, true, true
	ovMu.Unlock()
}

func overlaySetAnchors(a [][4]float64) {
	ovMu.Lock()
	ovAnchors, ovDirty = a, true
	ovMu.Unlock()
}

// ---------------------------------------------------------------- the window

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type ovSurface struct {
	w, h      int
	dc, bmp   uintptr
	pix       []uint32 // premultiplied BGRA, top-down
	mdc, mbmp uintptr
	mpix      []uint32 // the text mask
	fonts     map[int]uintptr
	efonts    map[int]uintptr // 1.26: Segoe UI Emoji
	ifonts    map[int]uintptr // 1.30: italic (roleplay)
}

func (s *ovSurface) free() {
	if s.dc != 0 {
		pDeleteDC.Call(s.dc)
		pDeleteObject.Call(s.bmp)
	}
	if s.mdc != 0 {
		pDeleteDC.Call(s.mdc)
		pDeleteObject.Call(s.mbmp)
	}
	for _, f := range s.fonts {
		pDeleteObject.Call(f)
	}
	*s = ovSurface{}
}

func newDIB(w, h int) (uintptr, uintptr, []uint32) {
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen)
	dc, _, _ := pCreateCompatibleDC.Call(screen)
	hdr := bitmapInfoHeader{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&hdr)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		pDeleteDC.Call(dc)
		return 0, 0, nil
	}
	pSelectObject.Call(dc, bmp)
	return dc, bmp, unsafe.Slice((*uint32)(bits), w*h)
}

func (s *ovSurface) ensure(w, h int) bool {
	if s.w == w && s.h == h && s.dc != 0 {
		return true
	}
	s.free()
	s.dc, s.bmp, s.pix = newDIB(w, h)
	s.mdc, s.mbmp, s.mpix = newDIB(w, h)
	if s.pix == nil || s.mpix == nil {
		s.free()
		return false
	}
	s.w, s.h, s.fonts, s.efonts, s.ifonts = w, h, map[int]uintptr{}, nil, nil
	pSetBkMode.Call(s.mdc, 1)           // TRANSPARENT
	pSetTextColor.Call(s.mdc, 0xFFFFFF) // white on black: the mask
	return true
}

func (s *ovSurface) font(px int) uintptr {
	if px < 6 {
		px = 6
	}
	if f, ok := s.fonts[px]; ok {
		return f
	}
	face, _ := syscall.UTF16PtrFromString("Segoe UI Semibold")
	const antialiased = 4
	f, _, _ := pCreateFontW.Call(uintptr(-px), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, antialiased, 0, uintptr(unsafe.Pointer(face)))
	s.fonts[px] = f
	return f
}

// blend one premultiplied colour (r,g,b scaled by a) with coverage cov (0..255) at pixel i
func (s *ovSurface) blend(i int, r, g, b, a, cov uint32) {
	a = a * cov / 255
	if a == 0 {
		return
	}
	d := s.pix[i]
	inv := 255 - a
	db, dg, dr, da := d&0xFF, (d>>8)&0xFF, (d>>16)&0xFF, d>>24
	ob := (b*a)/255 + db*inv/255
	og := (g*a)/255 + dg*inv/255
	or := (r*a)/255 + dr*inv/255
	oa := a + da*inv/255
	s.pix[i] = oa<<24 | or<<16 | og<<8 | ob
}

func (s *ovSurface) rect(x, y, w, h float64, c uint32) {
	x0, y0 := int(math.Round(x*float64(s.w))), int(math.Round(y*float64(s.h)))
	x1, y1 := int(math.Round((x+w)*float64(s.w))), int(math.Round((y+h)*float64(s.h)))
	x0, y0, x1, y1 = max(0, x0), max(0, y0), min(s.w, x1), min(s.h, y1)
	r, g, b, a := c>>24, (c>>16)&0xFF, (c>>8)&0xFF, c&0xFF
	for yy := y0; yy < y1; yy++ {
		row := yy * s.w
		for xx := x0; xx < x1; xx++ {
			s.blend(row+xx, r, g, b, a, 255)
		}
	}
}

// emojiFont (1.26): Segoe UI Emoji, for emoji in phone messages and subtitles (GDI doesn't fall back to it by
// itself, so they came out as nothing). Drawn as a shape in the text colour.
func (s *ovSurface) emojiFont(px int) uintptr {
	if s.efonts == nil {
		s.efonts = map[int]uintptr{}
	}
	if px < 6 {
		px = 6
	}
	if f, ok := s.efonts[px]; ok {
		return f
	}
	face, _ := syscall.UTF16PtrFromString("Segoe UI Emoji")
	f, _, _ := pCreateFontW.Call(uintptr(-px), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
	s.efonts[px] = f
	return f
}

func isEmojiRune(r rune) bool {
	return r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x2B00 && r <= 0x2BFF) || (r >= 0x2190 && r <= 0x21FF) ||
		r == 0xFE0F || r == 0x200D || r == 0x20E3 || (r >= 0x2300 && r <= 0x23FF) || r == 0x00A9 || r == 0x00AE
}

type ovRun struct {
	u     []uint16
	emoji bool
	rp    bool // (1.30) *roleplay*: italic, light pink
	w, h  int32
}

// italicFont (1.30): the same face, italic, for *roleplay* in lines.
func (s *ovSurface) italicFont(px int) uintptr {
	if s.ifonts == nil {
		s.ifonts = map[int]uintptr{}
	}
	if px < 6 {
		px = 6
	}
	if f, ok := s.ifonts[px]; ok {
		return f
	}
	face, _ := syscall.UTF16PtrFromString("Segoe UI Semibold")
	f, _, _ := pCreateFontW.Call(uintptr(-px), 0, 0, 0, 600, 1, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(face)))
	s.ifonts[px] = f
	return f
}

const ovRoleplayRGB = 0xF7B2D2 // light pink

func (s *ovSurface) runFont(r ovRun, px int) uintptr {
	switch {
	case r.emoji:
		return s.emojiFont(px)
	case r.rp:
		return s.italicFont(px)
	}
	return s.font(px)
}

func (s *ovSurface) text(x, y, size float64, c uint32, align int, txt string) {
	if c&0xFF == 0 || strings.TrimSpace(txt) == "" {
		return
	}
	px := int(math.Round(size * float64(s.h)))
	// runs of ordinary text, emoji and *roleplay* (the asterisks themselves aren't drawn)
	var runs []ovRun
	cur, curE, rp := []rune{}, false, false
	flush := func() {
		if len(cur) == 0 {
			return
		}
		runs = append(runs, ovRun{u: utf16.Encode(cur), emoji: curE, rp: rp})
		cur = cur[:0]
	}
	// (1.31) only a complete pair is roleplay: an asterisk opens one only if another closes it later
	rs := []rune(txt)
	raw := len(rs) > 0 && rs[0] == 0x02 // (2.0.23) typed text: asterisks are drawn as they are
	if raw {
		rs = rs[1:]
	}
	for i, r := range rs {
		if r == '*' && !raw {
			if rp || strings.ContainsRune(string(rs[i+1:]), '*') {
				flush()
				rp = !rp
			}
			continue // a stray asterisk isn't drawn
		}
		e := isEmojiRune(r)
		if (r == 0xFE0F || r == 0x200D) && len(cur) > 0 {
			e = curE
		}
		if e != curE {
			flush()
			curE = e
		}
		cur = append(cur, r)
	}
	flush()
	var tw, th int32
	for i := range runs {
		pSelectObject.Call(s.mdc, s.runFont(runs[i], px))
		var sz struct{ cx, cy int32 }
		pGetTextExtentPoint32W.Call(s.mdc, uintptr(unsafe.Pointer(&runs[i].u[0])), uintptr(len(runs[i].u)), uintptr(unsafe.Pointer(&sz)))
		runs[i].w, runs[i].h = sz.cx, sz.cy
		tw += sz.cx
		if sz.cy > th {
			th = sz.cy
		}
	}
	ix, iy := int(math.Round(x*float64(s.w))), int(math.Round(y*float64(s.h)))
	switch align {
	case 1:
		ix -= int(tw) / 2
	case 2:
		ix -= int(tw)
	}
	// a shadow pass (dark colour) stays dark; the text itself is pink where it's roleplay
	r0, g0, b0, a0 := c>>24, (c>>16)&0xFF, (c>>8)&0xFF, c&0xFF
	dark := r0+g0+b0 < 0x60
	cx := ix
	for _, r := range runs {
		x0, y0, x1, y1 := max(0, cx-1), max(0, iy-1), min(s.w, cx+int(r.w)+2), min(s.h, iy+int(th)+2)
		if x1 > x0 && y1 > y0 {
			for yy := y0; yy < y1; yy++ {
				row := s.mpix[yy*s.w+x0 : yy*s.w+x1]
				for i := range row {
					row[i] = 0
				}
			}
			pSelectObject.Call(s.mdc, s.runFont(r, px))
			pTextOutW.Call(s.mdc, uintptr(cx), uintptr(iy+int(th-r.h)/2), uintptr(unsafe.Pointer(&r.u[0])), uintptr(len(r.u)))
			pGdiFlush.Call()
			cr, cg, cb := r0, g0, b0
			if r.rp && !dark {
				cr, cg, cb = ovRoleplayRGB>>16, (ovRoleplayRGB>>8)&0xFF, ovRoleplayRGB&0xFF
			}
			for yy := y0; yy < y1; yy++ {
				base := yy * s.w
				for xx := x0; xx < x1; xx++ {
					if cov := (s.mpix[base+xx] >> 8) & 0xFF; cov != 0 {
						s.blend(base+xx, cr, cg, cb, a0, cov)
					}
				}
			}
		}
		cx += int(r.w)
	}
}

var (
	ovImgMu sync.Mutex
	ovImgs  = map[string]*image.NRGBA{}
)

func ovImage(path string) *image.NRGBA {
	ovImgMu.Lock()
	defer ovImgMu.Unlock()
	if im, ok := ovImgs[path]; ok {
		return im
	}
	var out *image.NRGBA
	if f, err := os.Open(path); err == nil {
		if src, _, err := image.Decode(f); err == nil {
			out = image.NewNRGBA(src.Bounds())
			draw.Draw(out, out.Bounds(), src, src.Bounds().Min, draw.Src)
		}
		f.Close()
	}
	if len(ovImgs) > 64 {
		ovImgs = map[string]*image.NRGBA{}
	}
	ovImgs[path] = out
	return out
}

func (s *ovSurface) image(x, y, w, h float64, opacity uint32, path string) {
	im := ovImage(path)
	if im == nil {
		return
	}
	iw, ih := im.Bounds().Dx(), im.Bounds().Dy()
	dw := int(math.Round(w * float64(s.w)))
	dh := int(math.Round(h * float64(s.h)))
	if h <= 0 && iw > 0 {
		dh = dw * ih / iw
	}
	ix, iy := int(math.Round(x*float64(s.w))), int(math.Round(y*float64(s.h)))
	for yy := 0; yy < dh; yy++ {
		py := iy + yy
		if py < 0 || py >= s.h {
			continue
		}
		sy := yy * ih / max(1, dh)
		for xx := 0; xx < dw; xx++ {
			px := ix + xx
			if px < 0 || px >= s.w {
				continue
			}
			sx := xx * iw / max(1, dw)
			o := im.PixOffset(sx+im.Rect.Min.X, sy+im.Rect.Min.Y)
			p := im.Pix[o : o+4]
			s.blend(py*s.w+px, uint32(p[0]), uint32(p[1]), uint32(p[2]), uint32(p[3])*opacity/255, 255)
		}
	}
}

func (s *ovSurface) render(cmds []ovCmd, anchors [][4]float64) {
	for i := range s.pix {
		s.pix[i] = 0
	}
	for _, c := range cmds {
		switch c.t {
		case 'R':
			s.rect(c.x, c.y, c.w, c.h, c.rgba)
		case 'T':
			s.text(c.x, c.y, c.size, c.rgba, c.align, c.text)
		case 'I':
			s.image(c.x, c.y, c.w, c.h, c.rgba&0xFF, c.text)
		case 'A':
			if c.anchor >= len(anchors) || anchors[c.anchor][0] == 0 {
				continue
			}
			ax, ay, fade := anchors[c.anchor][1], anchors[c.anchor][2], anchors[c.anchor][3]
			a := uint32(float64(c.rgba&0xFF) * fade)
			s.text(ax+0.0011, ay+c.dy+0.0016, c.size, uint32(176*fade), 1, c.text)
			s.text(ax, ay+c.dy, c.size, c.rgba&0xFFFFFF00|a, 1, c.text)
		}
	}
}

func runOverlay() {
	runtime.LockOSThread()
	inst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("ViceNetOverlay")
	wc := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		r, _, _ := pDefWindowProcW.Call(h, m, w, l)
		return r
	}), Instance: inst, ClassName: cls}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	const (
		wsExLayered, wsExTransparent, wsExTopmost, wsExToolwindow, wsExNoactivate = 0x80000, 0x20, 0x8, 0x80, 0x08000000
		wsPopup                                                                   = 0x80000000
	)
	title, _ := syscall.UTF16PtrFromString("ViceNet")
	hwnd, _, _ := pCreateWindowExW.Call(wsExLayered|wsExTransparent|wsExTopmost|wsExToolwindow|wsExNoactivate,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), wsPopup, 0, 0, 16, 16, 0, 0, inst, 0)
	ovHwndVal.Store(uint64(hwnd)) // (2.0.64) for captureGame: the overlay in front counts as the game
	if hwnd == 0 {
		logf("overlay: couldn't create the window")
		return
	}
	// (2.0.62) no WDA_EXCLUDEFROMCAPTURE any more: it kept the subtitles, the text box and the phone out of every
	// screenshot (Print Screen, Game Bar, OBS), not just Omnisight's. Omnisight now hides the overlay for the
	// moment it copies the screen instead (overlayHideForCapture).
	_ = pSetWindowDisplayAffinity
	var surf ovSurface
	var game uintptr
	var lastFind time.Time
	shown := false
	var lastPos rect
	var lastDraw, lastContent time.Time
	for {
		var m winMsg
		for {
			r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1)
			if r == 0 {
				break
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		time.Sleep(16 * time.Millisecond)
		ovMu.Lock()
		active := ovActive
		ovMu.Unlock()
		if !active || gamePID == 0 {
			continue
		}
		if game == 0 || time.Since(lastFind) > 2*time.Second {
			game, lastFind = findGameWindow(), time.Now()
		}
		fg, _, _ := pGetForegroundWindowO.Call()
		visible := game != 0 && (fg == game || fg == hwnd) && gameState() != "paused" // the pause menu / map: no overlay
		// (2.0.14) nothing to draw: no window. A full-screen layered window over the game, even an empty one, keeps
		// Windows compositing every game frame (no direct flip), which made the game's own phone and the map
		// transition slow. It's only up while there's text on screen.
		ovMu.Lock()
		empty := len(ovCmds) == 0
		ovMu.Unlock()
		// (2.0.15) hidden only after half a second of nothing (no blinking between two lines)
		if !empty {
			lastContent = time.Now()
		} else if time.Since(lastContent) > 500*time.Millisecond {
			visible = false
		}
		if ic, _, _ := pIsIconic.Call(game); ic != 0 {
			visible = false
		}
		if ovCaptureReq.Load() > 0 { // (2.0.62) Omnisight is copying the screen
			visible = false
		}
		if !visible {
			if shown {
				pShowWindow.Call(hwnd, 0)
				shown = false
				ovMu.Lock()
				ovDirty = true // redraw when it comes back
				ovMu.Unlock()
			}
			ovShown.Store(false)
			continue
		}
		ovShown.Store(true)
		var cr rect
		pGetClientRect.Call(game, uintptr(unsafe.Pointer(&cr)))
		var pt point
		pClientToScreen.Call(game, uintptr(unsafe.Pointer(&pt)))
		w, h := int(cr.R-cr.L), int(cr.B-cr.T)
		if w < 64 || h < 64 || !surf.ensure(w, h) {
			continue
		}
		pos := rect{pt.X, pt.Y, int32(w), int32(h)}
		// (2.0.12) at most ~30 redraws a second: every redraw makes Windows re-blend this full-screen window over
		// the game on the GPU, and text doesn't need 60. (A change waits for the next slot; it isn't lost.)
		if shown && pos == lastPos && time.Since(lastDraw) < 33*time.Millisecond {
			continue
		}
		ovMu.Lock()
		dirty := ovDirty || pos != lastPos || !shown
		cmds, anchors := ovCmds, ovAnchors
		ovDirty = false
		ovMu.Unlock()
		if !dirty {
			continue
		}
		lastPos = pos
		lastDraw = time.Now()
		surf.render(cmds, anchors)
		screen, _, _ := pGetDC.Call(0)
		dst := point{pt.X, pt.Y}
		size := struct{ cx, cy int32 }{int32(w), int32(h)}
		src := point{0, 0}
		blendFn := uint32(0) | 0<<8 | 255<<16 | 1<<24 // AC_SRC_OVER, 0, 255, AC_SRC_ALPHA
		pUpdateLayeredWindow.Call(hwnd, screen, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&size)), surf.dc,
			uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blendFn)), 2 /* ULW_ALPHA */)
		pReleaseDC.Call(0, screen)
		if !shown {
			pShowWindow.Call(hwnd, 4) // SW_SHOWNOACTIVATE
			pSetWindowPos.Call(hwnd, ^uintptr(0) /* HWND_TOPMOST */, 0, 0, 0, 0, 0x0001|0x0002|0x0010)
			shown = true
		}
	}
}

// (2.0.62) overlay out of the way while Omnisight copies the screen (it reads the screen, not the game's frame,
// so a visible overlay would be in its picture). Returns the function that brings it back.
var (
	ovCaptureReq atomic.Int32
	ovShown      atomic.Bool
)

func overlayHideForCapture() func() {
	if !ovShown.Load() {
		return func() {}
	}
	ovCaptureReq.Add(1)
	for i := 0; i < 15 && ovShown.Load(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond) // a frame for the desktop to drop it
	return func() { ovCaptureReq.Add(-1) }
}

var ovHwndVal atomic.Uint64

func ovHwndNow() uintptr { return uintptr(ovHwndVal.Load()) }
