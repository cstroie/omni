package stats

import (
	"sync"
	"time"
)

// Event is one handled request.
type Event struct {
	Time  time.Time     `json:"time"`
	From  string        `json:"from"`
	Cmd   string        `json:"cmd"`
	Args  string        `json:"args,omitempty"`
	Dur   time.Duration `json:"dur_ns"`
	Error string        `json:"error,omitempty"`
}

// Ring keeps the last N events.
type Ring struct {
	mu  sync.Mutex
	buf []Event
	n   int
}

// NewRing returns a ring of size n.
func NewRing(n int) *Ring { return &Ring{buf: make([]Event, n)} }

// Add appends an event, overwriting the oldest.
func (r *Ring) Add(e Event) {
	r.mu.Lock()
	r.buf[r.n%len(r.buf)] = e
	r.n++
	r.mu.Unlock()
}

// List returns events newest first.
func (r *Ring) List() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.n
	if n > len(r.buf) {
		n = len(r.buf)
	}
	out := make([]Event, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, r.buf[(r.n-i)%len(r.buf)])
	}
	return out
}

// Recent is the process-wide request log.
var Recent = NewRing(50)
