package server

import (
	"encoding/json"
	"sync"
	"sync/atomic"
)

type sseEvent struct {
	name string
	data []byte
}

type subscriber struct {
	ch     chan sseEvent
	lagged atomic.Bool // set when an event was dropped; the reader then resyncs with a snapshot
}

// hub fans events out to SSE clients. A slow client never blocks the server:
// when its buffer is full the event is dropped and the client is sent a fresh
// snapshot instead.
type hub struct {
	mu     sync.Mutex
	subs   map[*subscriber]struct{}
	closed bool
	done   chan struct{}
}

func newHub() *hub {
	return &hub{subs: map[*subscriber]struct{}{}, done: make(chan struct{})}
}

func (h *hub) subscribe() *subscriber {
	s := &subscriber{ch: make(chan sseEvent, 128)}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

func (h *hub) unsubscribe(s *subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

func (h *hub) publish(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	ev := sseEvent{name, data}
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		select {
		case s.ch <- ev:
		default:
			s.lagged.Store(true)
		}
	}
}

func (h *hub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		h.closed = true
		close(h.done)
	}
}

// count is how many clients are listening (0: no Fetchly window is open).
func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}
