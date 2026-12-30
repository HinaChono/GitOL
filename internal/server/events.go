package server

import (
	"encoding/json"
	"sync"
	"time"
)

// eventHub broadcasts JSON events to SSE subscribers (best-effort, non-blocking).
type eventHub struct {
	mu     sync.Mutex
	subs   map[chan []byte]struct{}
	nextID uint64
}

func newEventHub() *eventHub {
	return &eventHub{subs: map[chan []byte]struct{}{}}
}

func (h *eventHub) Subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 16)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	cancel := func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

// Broadcast emits {"type": event, "data": data} as an SSE data frame.
func (h *eventHub) Broadcast(event string, data any) {
	payload := map[string]any{"type": event, "data": data}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	h.mu.Lock()
	h.nextID++
	id := h.nextID
	msg := []byte("id: " + itoa(id) + "\ndata: " + string(b) + "\n\n")
	for ch := range h.subs {
		select {
		case ch <- msg:
		default:
		}
	}
	h.mu.Unlock()
}

func itoa(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// eventTime returns the UTC RFC3339 time for events (small helper).
func eventTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }
