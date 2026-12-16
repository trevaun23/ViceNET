package main

import (
	"fmt"
	"sync"
	"time"
)

// Car controls, for a passenger (2.0.8): the real control that opens the game's own radio wheel can't be made
// to open that wheel for anyone but the driver - there's no native here that reaches into the game's own
// driver-only input handling to force it. So instead, when a passenger presses it, vicenet.cpp reports how
// many radio stations are unlocked and which one is playing (the "radiomenu" line, handled in game.go) and
// ViceNet draws its OWN small menu here, covering the same ground a passenger can actually use: radio
// stations (jump to one - worked out as a number of forward skips, since that's still the only way there is
// to reach a station), windows, lights. Up/Down to choose, Enter to apply, Esc to back out - same as every
// other ViceNet menu, drawn over the game regardless of whether ViceNet's own menu/text box is open.

var (
	carMenuMu  sync.Mutex
	carMenuOn  bool
	carMenuN   int // radio stations unlocked, as of when the menu opened
	carMenuCur int // which one was playing, as of when the menu opened (-1 if unknown)
	carMenuSel int // row under the cursor
)

const carMenuFixedRows = 4 // Windows down/up, Lights on/off

func carMenuRows() []string {
	rows := []string{"Windows: roll down", "Windows: roll up", "Lights: on", "Lights: off"}
	carMenuMu.Lock()
	n, cur := carMenuN, carMenuCur
	carMenuMu.Unlock()
	for i := 0; i < n; i++ {
		label := fmt.Sprintf("Radio: station %d", i+1)
		if i == cur {
			label += " (playing)"
		}
		rows = append(rows, label)
	}
	if n == 0 {
		rows = append(rows, "Radio: (no stations found)")
	}
	return rows
}

// openCarMenu: the plugin just reported a "radiomenu" press (companion/game.go's "radiomenu" case).
func openCarMenu(n, cur int) {
	carMenuMu.Lock()
	carMenuOn = true
	carMenuN = n
	carMenuCur = cur
	sel := 0
	if cur >= 0 && n > 0 {
		sel = carMenuFixedRows + cur
	}
	carMenuSel = sel
	carMenuMu.Unlock()
	uiDirty()
}

func closeCarMenu() {
	carMenuMu.Lock()
	wasOn := carMenuOn
	carMenuOn = false
	carMenuMu.Unlock()
	if wasOn {
		uiDirty()
	}
}

func carMenuIsOn() bool {
	carMenuMu.Lock()
	defer carMenuMu.Unlock()
	return carMenuOn
}

// carMenuKey: called first, from uiKey, ahead of ViceNet's own menu/text box handling - the car-control menu
// works whether or not that menu is open, same as it would for the game's own radio wheel.
func carMenuKey(vk int) bool {
	if !carMenuIsOn() {
		return false
	}
	rows := carMenuRows()
	switch vk {
	case vkUp, vkDown:
		carMenuMu.Lock()
		d := 1
		if vk == vkUp {
			d = -1
		}
		carMenuSel = (carMenuSel + d + len(rows)) % len(rows)
		carMenuMu.Unlock()
		uiDirty()
	case vkReturn:
		carMenuMu.Lock()
		sel := carMenuSel
		carMenuMu.Unlock()
		applyCarMenu(sel)
		closeCarMenu()
	case vkEscape, vkBack:
		closeCarMenu()
	}
	return true
}

func applyCarMenu(sel int) {
	switch sel {
	case 0:
		sendCmd("VEHCTL", "windows_down")
	case 1:
		sendCmd("VEHCTL", "windows_up")
	case 2:
		sendCmd("VEHCTL", "lights_on")
	case 3:
		sendCmd("VEHCTL", "lights_off")
	default:
		carMenuMu.Lock()
		n, cur := carMenuN, carMenuCur
		carMenuMu.Unlock()
		target := sel - carMenuFixedRows
		if n <= 0 || target < 0 || target >= n {
			return
		}
		delta := target - cur
		if cur < 0 {
			delta = target + 1 // current station unknown: just move toward it from wherever it is
		}
		delta = ((delta % n) + n) % n
		if delta > 0 {
			sendCmd("VEHCTL", "radio_set", fmt.Sprintf("%d", delta))
		}
	}
}

func drawCarMenu(f *frame, now time.Time) {
	if !carMenuIsOn() {
		return
	}
	rows := carMenuRows()
	carMenuMu.Lock()
	sel := carMenuSel
	carMenuMu.Unlock()
	x, w := 0.37, 0.26
	rowH := 0.032
	y := 0.28
	f.rect(x, y, w, 0.034, 0x0E1117F2)
	f.text(x+0.012, y+0.007, 0.022, colAccent, 0, "Car controls")
	y += 0.038
	listH := float64(len(rows))*rowH + 0.01
	f.rect(x, y, w, listH, 0x0E1117D8)
	for i, r := range rows {
		ry := y + 0.005 + float64(i)*rowH
		if i == sel {
			f.rect(x+0.004, ry, w-0.008, rowH-0.004, colSel)
		}
		f.text(x+0.014, ry+0.007, 0.019, colText, 0, r)
	}
	y += listH + 0.006
	f.rect(x, y, w, 0.026, 0x0E1117C0)
	f.text(x+0.012, y+0.005, 0.016, colDim, 0, "Up/Down: choose  -  Enter: apply  -  Esc: close")
}
