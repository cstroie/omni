package main

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/store"
)

// tracker remembers stations that used the bot and keeps them in the
// APRS-IS budlist filter (b/CALL1/CALL2) so their positions are heard.
type tracker struct {
	mu     sync.Mutex
	users  *store.Bucket
	last   map[string]int64 // call -> unix time last used
	base   string
	max    int
	keep   time.Duration
	update func(string) error
	sent   string
}

func newTracker(conf *config.Config, st *store.Store, base string, update func(string) error) (*tracker, error) {
	b, err := st.Bucket("users")
	if err != nil {
		return nil, err
	}
	t := &tracker{users: b, last: map[string]int64{}, base: base, update: update,
		max:  conf.Int("aprsis.track_max", 100),
		keep: conf.Duration("aprsis.track_keep", 14*24*time.Hour)}
	for _, k := range b.Keys() {
		var ts int64
		if ok, _ := b.Get(k, &ts); ok {
			t.last[k] = ts
		}
	}
	t.sent = t.Filter()
	return t, nil
}

// Touch records use by call and refreshes the server filter if the
// tracked set changed.
func (t *tracker) Touch(call string) {
	call = strings.ToUpper(call)
	now := time.Now().Unix()
	t.mu.Lock()
	prev, had := t.last[call]
	t.last[call] = now
	t.mu.Unlock()
	if !had || now-prev > 3600 {
		t.users.Put(call, now)
	}
	if f := t.Filter(); f != t.sent && t.update != nil {
		t.sent = f
		t.update(f)
	}
}

// Count returns the number of tracked stations.
func (t *tracker) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	cut := time.Now().Add(-t.keep).Unix()
	n := 0
	for _, ts := range t.last {
		if ts >= cut {
			n++
		}
	}
	if t.max > 0 && n > t.max {
		n = t.max
	}
	return n
}

// Filter returns base plus a budlist of the most recent users.
func (t *tracker) Filter() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.max <= 0 {
		return t.base
	}
	cut := time.Now().Add(-t.keep).Unix()
	calls := make([]string, 0, len(t.last))
	for c, ts := range t.last {
		if ts >= cut {
			calls = append(calls, c)
		}
	}
	sort.Slice(calls, func(i, j int) bool { return t.last[calls[i]] > t.last[calls[j]] })
	if len(calls) > t.max {
		calls = calls[:t.max]
	}
	if len(calls) == 0 {
		return t.base
	}
	sort.Strings(calls)
	return t.base + " b/" + strings.Join(calls, "/")
}
