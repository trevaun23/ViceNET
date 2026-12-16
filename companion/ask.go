package main

import (
	"sync"
	"time"
)

// A yes/no question in the text box (1.23): a follower asking permission (a brawl, going off on their own).
// It opens where the text box is, in its look: Enter or Y = yes, Backspace or N = no; no answer in 15 s = no.

var (
	askMu   sync.Mutex
	askText string
	askFn   func(bool)
	askID   int
)

func askPlayer(question string, f func(bool)) {
	askMu.Lock()
	if askFn != nil {
		askMu.Unlock()
		go f(false) // one question at a time
		return
	}
	askText, askFn = uiText(question), f
	askID++
	id := askID
	askMu.Unlock()
	if guiOK() && gameConnected() {
		// (2.0.91) a yes/no from someone is the game's own choice notice: the text box opens only with its key
		uiChoice("ViceNet", question, []string{"Yes", "No"}, 15, func(a int) {
			askMu.Lock()
			same := askID == id && askFn != nil
			askMu.Unlock()
			if same {
				answerAsk(a == 1)
			}
		})
		return
	}
	uiMu.Lock()
	menuOpen = true
	stack = []page{pgAsk}
	uiMu.Unlock()
	uiDirty()
	sendCmd("CAPTURE", "1")
	go func() {
		time.Sleep(15 * time.Second)
		askMu.Lock()
		same := askID == id && askFn != nil
		askMu.Unlock()
		if same {
			answerAsk(false)
		}
	}()
}

func answerAsk(yes bool) {
	askMu.Lock()
	f := askFn
	askFn, askText = nil, ""
	askMu.Unlock()
	uiMu.Lock()
	onAsk := menuOpen && len(stack) > 0 && stack[len(stack)-1] == pgAsk
	uiMu.Unlock()
	if onAsk { // (2.0.91) only the question's own page; never the text box you have open
		closeMenu()
	}
	if f != nil {
		go f(yes)
	}
}

func drawAsk(f *frame) {
	askMu.Lock()
	q := askText
	askMu.Unlock()
	bx, bw, by, bh := 0.17, 0.66, 0.905, 0.05
	f.rect(bx, by-0.032, bw, 0.03, 0x0E1117B0)
	f.text(bx+0.01, by-0.027, smallS, colDim, 0, "Enter or Y: yes  -  Backspace or N: no")
	f.rect(bx, by, bw, bh, 0x0E1117EE)
	f.rect(bx, by, 0.004, bh, colAccent)
	f.text(bx+0.012, by+0.013, txtSz, colAccent, 0, "Allow? ")
	f.text(bx+0.012+textW("Allow? ", txtSz), by+0.013, txtSz, colText, 0, truncate(q, 90))
}
