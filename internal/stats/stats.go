// Package stats is a tiny metrics registry: counters, labelled timers,
// gauge functions and a ring of recent events. It renders the Prometheus
// text format without external dependencies.
package stats

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Registry holds named metrics.
type Registry struct {
	mu       sync.Mutex
	counters map[string]*Counter
	vecs     map[string]*CounterVec
	timers   map[string]*TimerVec
	gauges   map[string]*gauge
}

// Default is the process-wide registry.
var Default = NewRegistry()

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{counters: map[string]*Counter{}, vecs: map[string]*CounterVec{},
		timers: map[string]*TimerVec{}, gauges: map[string]*gauge{}}
}

// Counter is a monotonically increasing value.
type Counter struct {
	Name, Help string
	v          atomic.Int64
}

// Inc adds one.
func (c *Counter) Inc() { c.v.Add(1) }

// Add adds n.
func (c *Counter) Add(n int64) { c.v.Add(n) }

// Value returns the current value.
func (c *Counter) Value() int64 { return c.v.Load() }

// NewCounter registers (or returns the existing) counter.
func (r *Registry) NewCounter(name, help string) *Counter {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.counters[name]; ok {
		return c
	}
	c := &Counter{Name: name, Help: help}
	r.counters[name] = c
	return c
}

// NewCounter registers a counter in Default.
func NewCounter(name, help string) *Counter { return Default.NewCounter(name, help) }

// CounterVec is a counter with one label.
type CounterVec struct {
	Name, Help, Label string
	mu                sync.Mutex
	m                 map[string]*Counter
}

// With returns the counter for a label value.
func (v *CounterVec) With(val string) *Counter {
	v.mu.Lock()
	defer v.mu.Unlock()
	c, ok := v.m[val]
	if !ok {
		c = &Counter{Name: v.Name}
		v.m[val] = c
	}
	return c
}

// Values returns label value -> count.
func (v *CounterVec) Values() map[string]int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]int64, len(v.m))
	for k, c := range v.m {
		out[k] = c.Value()
	}
	return out
}

// NewCounterVec registers a labelled counter.
func (r *Registry) NewCounterVec(name, help, label string) *CounterVec {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.vecs[name]; ok {
		return v
	}
	v := &CounterVec{Name: name, Help: help, Label: label, m: map[string]*Counter{}}
	r.vecs[name] = v
	return v
}

// NewCounterVec registers a labelled counter in Default.
func NewCounterVec(name, help, label string) *CounterVec {
	return Default.NewCounterVec(name, help, label)
}

type gauge struct {
	name, help string
	f          func() float64
}

// GaugeFunc registers a gauge evaluated on read.
func (r *Registry) GaugeFunc(name, help string, f func() float64) {
	r.mu.Lock()
	r.gauges[name] = &gauge{name, help, f}
	r.mu.Unlock()
}

// GaugeFunc registers a gauge in Default.
func GaugeFunc(name, help string, f func() float64) { Default.GaugeFunc(name, help, f) }

// Sample is one scalar metric value.
type Sample struct {
	Name  string  `json:"name"`
	Help  string  `json:"help"`
	Value float64 `json:"value"`
}

// Scalars returns all unlabelled counters and gauges, sorted by name.
func (r *Registry) Scalars() []Sample {
	r.mu.Lock()
	var out []Sample
	for _, c := range r.counters {
		out = append(out, Sample{c.Name, c.Help, float64(c.Value())})
	}
	gs := make([]*gauge, 0, len(r.gauges))
	for _, g := range r.gauges {
		gs = append(gs, g)
	}
	r.mu.Unlock()
	for _, g := range gs {
		out = append(out, Sample{g.name, g.help, g.f()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Timer returns the named timer vector, if registered.
func (r *Registry) Timer(name string) *TimerVec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.timers[name]
}

// Vec returns the named counter vector, if registered.
func (r *Registry) Vec(name string) *CounterVec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.vecs[name]
}

func esc(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

func num(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprintf("%g", f)
}

// WritePrometheus writes all metrics in Prometheus text format.
func (r *Registry) WritePrometheus(w io.Writer) {
	for _, s := range r.Scalars() {
		typ := "gauge"
		if strings.HasSuffix(s.Name, "_total") {
			typ = "counter"
		}
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s %s\n", s.Name, s.Help, s.Name, typ, s.Name, num(s.Value))
	}
	r.mu.Lock()
	vecs := make([]*CounterVec, 0, len(r.vecs))
	for _, v := range r.vecs {
		vecs = append(vecs, v)
	}
	timers := make([]*TimerVec, 0, len(r.timers))
	for _, t := range r.timers {
		timers = append(timers, t)
	}
	r.mu.Unlock()
	sort.Slice(vecs, func(i, j int) bool { return vecs[i].Name < vecs[j].Name })
	sort.Slice(timers, func(i, j int) bool { return timers[i].Name < timers[j].Name })
	for _, v := range vecs {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", v.Name, v.Help, v.Name)
		vals := v.Values()
		keys := make([]string, 0, len(vals))
		for k := range vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "%s{%s=\"%s\"} %d\n", v.Name, v.Label, esc(k), vals[k])
		}
	}
	for _, t := range timers {
		rows := t.Rows()
		fmt.Fprintf(w, "# HELP %s_seconds %s\n# TYPE %s_seconds summary\n", t.Name, t.Help, t.Name)
		for _, r := range rows {
			l := fmt.Sprintf("{%s=\"%s\"}", t.Label, esc(r.Key))
			fmt.Fprintf(w, "%s_seconds_sum%s %g\n%s_seconds_count%s %d\n", t.Name, l, r.Sum.Seconds(), t.Name, l, r.Count)
		}
		fmt.Fprintf(w, "# HELP %s_errors_total %s (errors)\n# TYPE %s_errors_total counter\n", t.Name, t.Help, t.Name)
		for _, r := range rows {
			fmt.Fprintf(w, "%s_errors_total{%s=\"%s\"} %d\n", t.Name, t.Label, esc(r.Key), r.Errors)
		}
	}
}
