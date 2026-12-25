package msg

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSplit(t *testing.T) {
	if p := Split("hello world", 67, 3); len(p) != 1 || p[0] != "hello world" {
		t.Errorf("%q", p)
	}
	long := strings.Repeat("abcd ", 40) // 200 chars
	p := Split(long, 67, 0)
	for _, s := range p {
		if utf8.RuneCountInString(s) > 67 {
			t.Errorf("too long: %d", len(s))
		}
	}
	if strings.Join(p, " ") != strings.TrimSpace(long) {
		t.Error("content lost")
	}
	p = Split(long, 67, 2)
	if len(p) != 2 || !strings.HasSuffix(p[1], "..") || len(p[1]) > 67 {
		t.Errorf("%q", p)
	}
	p = Split(strings.Repeat("x", 150), 67, 0)
	if len(p) != 3 || len(p[0]) != 67 || len(p[2]) != 16 {
		t.Errorf("%q", p)
	}
	if p := Split("   ", 67, 3); len(p) != 0 {
		t.Errorf("%q", p)
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestDedupe(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	e := NewEngine()
	e.now = c.now
	if e.Incoming("A", "1") {
		t.Error("first")
	}
	if !e.Incoming("a", "1") {
		t.Error("dup")
	}
	if e.Incoming("A", "") || e.Incoming("A", "") {
		t.Error("no id")
	}
	c.t = c.t.Add(31 * time.Minute)
	e.Due()
	if e.Incoming("A", "1") {
		t.Error("expired")
	}
}

func TestRetry(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	e := NewEngine()
	e.now = c.now
	e.Retries = []time.Duration{10 * time.Second, 20 * time.Second}
	e.Track("B", "hi", "1")
	if len(e.Due()) != 0 {
		t.Error("early")
	}
	c.t = c.t.Add(10 * time.Second)
	if d := e.Due(); len(d) != 1 || d[0].Text != "hi" {
		t.Errorf("%v", d)
	}
	c.t = c.t.Add(20 * time.Second)
	if d := e.Due(); len(d) != 1 {
		t.Errorf("second %v", d)
	}
	c.t = c.t.Add(20 * time.Second)
	if d := e.Due(); len(d) != 0 || e.Pending() != 0 {
		t.Errorf("gave up %v %d", d, e.Pending())
	}
}

func TestAck(t *testing.T) {
	e := NewEngine()
	id := e.NextID()
	e.Track("b", "hi", id)
	if !e.Ack("B", id) || e.Pending() != 0 {
		t.Error("ack")
	}
	if e.Ack("B", id) {
		t.Error("double ack")
	}
	if a, b := e.NextID(), e.NextID(); a == b || len(a) > 5 {
		t.Error("ids")
	}
}

func TestSplitLines(t *testing.T) {
	p := SplitLines([]string{"a", "b", "c", "d"}, 67, 3)
	if len(p) != 3 || p[2] != "c.." {
		t.Errorf("%q", p)
	}
	if p := SplitLines([]string{"a", "b"}, 67, 3); len(p) != 2 {
		t.Errorf("%q", p)
	}
}
