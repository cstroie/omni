package stats

import (
	"sort"
	"sync"
	"time"
)

const ringSize = 128

// TimerVec tracks call count, errors and latency per label value.
type TimerVec struct {
	Name, Help, Label string
	mu                sync.Mutex
	m                 map[string]*timer
}

type timer struct {
	count, errors int64
	sum           time.Duration
	ring          [ringSize]time.Duration
	n             int
	lastOK        time.Time
	lastErr       time.Time
	errText       string
}

// TimerRow is a snapshot of one label value.
type TimerRow struct {
	Key     string        `json:"key"`
	Count   int64         `json:"count"`
	Errors  int64         `json:"errors"`
	Sum     time.Duration `json:"-"`
	Avg     time.Duration `json:"avg_ns"`
	P95     time.Duration `json:"p95_ns"`
	LastOK  time.Time     `json:"last_ok,omitempty"`
	LastErr time.Time     `json:"last_err,omitempty"`
	ErrText string        `json:"err_text,omitempty"`
}

// NewTimerVec registers a labelled timer.
func (r *Registry) NewTimerVec(name, help, label string) *TimerVec {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.timers[name]; ok {
		return t
	}
	t := &TimerVec{Name: name, Help: help, Label: label, m: map[string]*timer{}}
	r.timers[name] = t
	return t
}

// NewTimerVec registers a labelled timer in Default.
func NewTimerVec(name, help, label string) *TimerVec { return Default.NewTimerVec(name, help, label) }

// Observe records one call. A non-nil err counts as an error.
func (v *TimerVec) Observe(key string, d time.Duration, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	t, ok := v.m[key]
	if !ok {
		if len(v.m) >= 500 {
			key = "other" // bound cardinality
			if t, ok = v.m[key]; !ok {
				t = &timer{}
				v.m[key] = t
			}
		} else {
			t = &timer{}
			v.m[key] = t
		}
	}
	t.count++
	t.sum += d
	t.ring[t.n%ringSize] = d
	t.n++
	now := time.Now()
	if err != nil {
		t.errors++
		t.lastErr = now
		t.errText = err.Error()
		if len(t.errText) > 200 {
			t.errText = t.errText[:200]
		}
	} else {
		t.lastOK = now
	}
}

// Rows returns snapshots sorted by key.
func (v *TimerVec) Rows() []TimerRow {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]TimerRow, 0, len(v.m))
	for k, t := range v.m {
		r := TimerRow{Key: k, Count: t.count, Errors: t.errors, Sum: t.sum,
			LastOK: t.lastOK, LastErr: t.lastErr, ErrText: t.errText}
		if t.count > 0 {
			r.Avg = t.sum / time.Duration(t.count)
		}
		n := t.n
		if n > ringSize {
			n = ringSize
		}
		if n > 0 {
			s := append([]time.Duration(nil), t.ring[:n]...)
			sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
			r.P95 = s[(n*95-1)/100]
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
