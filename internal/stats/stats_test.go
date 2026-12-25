package stats

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	c := r.NewCounter("rx_total", "received")
	c.Inc()
	c.Add(2)
	if r.NewCounter("rx_total", "") != c || c.Value() != 3 {
		t.Error("counter")
	}
	r.GaugeFunc("queue", "depth", func() float64 { return 4 })
	v := r.NewCounterVec("hits_total", "hits", "host")
	v.With("a").Inc()
	tm := r.NewTimerVec("cmd", "commands", "cmd")
	for i := 1; i <= 100; i++ {
		tm.Observe("wx", time.Duration(i)*time.Millisecond, nil)
	}
	tm.Observe("wx", time.Second, errors.New("boom"))
	rows := tm.Rows()
	if len(rows) != 1 || rows[0].Count != 101 || rows[0].Errors != 1 || rows[0].ErrText != "boom" {
		t.Fatalf("%+v", rows)
	}
	if rows[0].P95 < 90*time.Millisecond || rows[0].P95 > time.Second {
		t.Errorf("p95 %v", rows[0].P95)
	}
	var b strings.Builder
	r.WritePrometheus(&b)
	out := b.String()
	for _, want := range []string{"rx_total 3", "# TYPE rx_total counter", "queue 4", `hits_total{host="a"} 1`,
		`cmd_seconds_count{cmd="wx"} 101`, `cmd_errors_total{cmd="wx"} 1`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestRing(t *testing.T) {
	r := NewRing(3)
	for i := 0; i < 5; i++ {
		r.Add(Event{Cmd: string(rune('a' + i))})
	}
	l := r.List()
	if len(l) != 3 || l[0].Cmd != "e" || l[2].Cmd != "c" {
		t.Errorf("%+v", l)
	}
}
