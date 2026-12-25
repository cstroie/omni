package msg

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/aprs/internal/stats"
)

var mGiveUp = stats.NewCounter("omni_msg_giveup_total", "Outgoing messages never acknowledged")

// Outgoing is a message awaiting acknowledgement.
type Outgoing struct {
	To    string
	Text  string
	ID    string
	Tries int
	Next  time.Time
}

// Engine tracks seen incoming messages and pending outgoing ones.
// It does no I/O: callers transmit what it returns. Safe for concurrent use.
type Engine struct {
	mu      sync.Mutex
	seen    map[string]time.Time // from+"\x00"+id -> first seen
	pending map[string]*Outgoing // to+"\x00"+id
	counter uint64
	DupTTL  time.Duration
	Retries []time.Duration // delay before each retransmission
	now     func() time.Time
}

// NewEngine returns an engine with default timings:
// dedupe window 30 min, retries after 30s, 60s, 120s, 240s.
func NewEngine() *Engine {
	return &Engine{
		seen:    map[string]time.Time{},
		pending: map[string]*Outgoing{},
		DupTTL:  30 * time.Minute,
		Retries: []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second, 240 * time.Second},
		now:     time.Now,
		counter: uint64(time.Now().Unix() % 1000),
	}
}

func key(a, b string) string { return strings.ToUpper(a) + "\x00" + b }

// Incoming records a received message. It reports whether it is a
// duplicate (already processed: ack again, but do not act on it).
// Messages without an id are never treated as duplicates.
func (e *Engine) Incoming(from, id string) (dup bool) {
	if id == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	k := key(from, id)
	if t, ok := e.seen[k]; ok && now.Sub(t) < e.DupTTL {
		return true
	}
	e.seen[k] = now
	return false
}

// NextID returns a new message id (base36, at most 5 chars).
func (e *Engine) NextID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.counter = (e.counter + 1) % (36 * 36 * 36 * 36 * 36)
	return strings.ToUpper(strconv.FormatUint(e.counter, 36))
}

// Track registers an outgoing message for retransmission until acked.
func (e *Engine) Track(to, text, id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.Retries) == 0 {
		return
	}
	e.pending[key(to, id)] = &Outgoing{To: strings.ToUpper(to), Text: text, ID: id, Tries: 1, Next: e.now().Add(e.Retries[0])}
}

// Ack removes a pending message; it reports whether it was pending.
func (e *Engine) Ack(from, id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := key(from, id)
	_, ok := e.pending[k]
	delete(e.pending, k)
	return ok
}

// Due returns messages that must be retransmitted now, advances their
// schedule, drops those out of retries, and expires old dedupe entries.
func (e *Engine) Due() []Outgoing {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	var out []Outgoing
	for k, o := range e.pending {
		if now.Before(o.Next) {
			continue
		}
		if o.Tries > len(e.Retries) {
			delete(e.pending, k)
			mGiveUp.Inc()
			continue
		}
		out = append(out, *o)
		o.Tries++
		if o.Tries > len(e.Retries) {
			// Last transmission done; keep briefly to accept a late ack.
			o.Next = now.Add(e.Retries[len(e.Retries)-1])
		} else {
			o.Next = now.Add(e.Retries[o.Tries-1])
		}
	}
	for k, t := range e.seen {
		if now.Sub(t) >= e.DupTTL {
			delete(e.seen, k)
		}
	}
	return out
}

// Pending returns the number of messages awaiting ack.
func (e *Engine) Pending() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.pending)
}
