package main

import (
	"encoding/json"
	"sync"
	"time"
)

// Live feed for the dashboard (Server-Sent Events).

type FeedItem struct {
	ID   int64  `json:"id"`
	Time string `json:"time"`
	Kind string `json:"kind"` // event, speech, player, narration, action, system, ai
	Text string `json:"text"`
	Who  string `json:"who,omitempty"`
	Data any    `json:"data,omitempty"`
}

var (
	hubMu   sync.Mutex
	hubSubs = map[chan []byte]bool{}
	feed    []FeedItem
	feedID  int64
)

func publish(kind, who, text string, data any) {
	hubMu.Lock()
	feedID++
	it := FeedItem{ID: feedID, Time: time.Now().Format("15:04:05"), Kind: kind, Who: who, Text: text, Data: data}
	feed = append(feed, it)
	if len(feed) > 500 {
		feed = feed[len(feed)-500:]
	}
	if who != "" {
		docWrite(kind, who+": "+text)
	} else {
		docWrite(kind, text)
	}
	b, _ := json.Marshal(map[string]any{"type": "feed", "item": it})
	for ch := range hubSubs {
		select {
		case ch <- b:
		default:
		}
	}
	hubMu.Unlock()
}

// broadcast sends a non-feed message (e.g. "call" when an AI call is logged).
func broadcast(typ string, v any) {
	b, _ := json.Marshal(map[string]any{"type": typ, "data": v})
	hubMu.Lock()
	for ch := range hubSubs {
		select {
		case ch <- b:
		default:
		}
	}
	hubMu.Unlock()
}

func subscribe() chan []byte {
	ch := make(chan []byte, 64)
	hubMu.Lock()
	hubSubs[ch] = true
	hubMu.Unlock()
	return ch
}

func unsubscribe(ch chan []byte) {
	hubMu.Lock()
	delete(hubSubs, ch)
	hubMu.Unlock()
}

func feedSnapshot() []FeedItem {
	hubMu.Lock()
	defer hubMu.Unlock()
	out := make([]FeedItem, len(feed))
	copy(out, feed)
	return out
}
