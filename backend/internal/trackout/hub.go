package trackout

import "sync"

// Hub fans out task updates to Server-Sent Events subscribers.
type Hub struct {
	mu   sync.Mutex
	subs map[chan Task]struct{}
}

// NewHub creates an empty subscription hub.
func NewHub() *Hub {
	return &Hub{subs: make(map[chan Task]struct{})}
}

// Subscribe returns a buffered channel of task updates.
func (h *Hub) Subscribe() chan Task {
	ch := make(chan Task, 256)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe removes a channel when its client disconnects.
func (h *Hub) Unsubscribe(ch chan Task) {
	h.mu.Lock()
	delete(h.subs, ch)
	h.mu.Unlock()
}

// Publish sends an update to every subscriber without blocking workers.
func (h *Hub) Publish(task Task) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- task:
		default:
			// A slow client can miss an intermediate update; it can always
			// refresh the full task list on reconnect.
		}
	}
}
