package bot

import (
	"sync"
	"time"
)

type limitResult int

const (
	limitOK limitResult = iota
	limitWarn
	limitDrop
)

// limiter is a per-station token bucket. When a station runs out it gets
// one warning, then is silently ignored until tokens refill.
type limiter struct {
	mu     sync.Mutex
	burst  float64
	every  time.Duration
	bucket map[string]*tokens
}

type tokens struct {
	n      float64
	last   time.Time
	warned bool
}

func newLimiter(burst int, every time.Duration) *limiter {
	l := &limiter{bucket: map[string]*tokens{}}
	l.set(burst, every)
	return l
}

// set changes the burst and refill period; stations keep their buckets.
func (l *limiter) set(burst int, every time.Duration) {
	if burst < 1 {
		burst = 1
	}
	if every <= 0 {
		every = time.Second
	}
	l.mu.Lock()
	l.burst, l.every = float64(burst), every
	for _, t := range l.bucket {
		t.n = min(t.n, l.burst)
	}
	l.mu.Unlock()
}

func (l *limiter) allow(key string, now time.Time) limitResult {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.bucket[key]
	if !ok {
		t = &tokens{n: l.burst, last: now}
		l.bucket[key] = t
		if len(l.bucket) > 10000 {
			l.gc(now)
		}
	}
	t.n += float64(now.Sub(t.last)) / float64(l.every)
	if t.n > l.burst {
		t.n = l.burst
	}
	t.last = now
	if t.n >= 1 {
		t.n--
		t.warned = false
		return limitOK
	}
	if !t.warned {
		t.warned = true
		return limitWarn
	}
	return limitDrop
}

func (l *limiter) gc(now time.Time) {
	full := time.Duration(l.burst) * l.every
	for k, t := range l.bucket {
		if now.Sub(t.last) > full {
			delete(l.bucket, k)
		}
	}
}
