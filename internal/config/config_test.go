package config

import (
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	c := New()
	err := c.Parse(strings.NewReader(`
# comment
top = 1
[APRSIS]
Server = rotate.aprs2.net
port=14580
; other
[bot]
name = "OMNI bot"
debug = yes
retry = 30s
plugins = core, wx ,,metar
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Int(".top", 0) != 1 {
		t.Error("top")
	}
	if c.String("aprsis.server", "") != "rotate.aprs2.net" {
		t.Error("server")
	}
	if c.Int("aprsis.port", 0) != 14580 {
		t.Error("port")
	}
	if c.String("bot.name", "") != "OMNI bot" {
		t.Error("quoted")
	}
	if !c.Bool("bot.debug", false) {
		t.Error("bool")
	}
	if c.Duration("bot.retry", 0) != 30*time.Second {
		t.Error("duration")
	}
	if l := c.List("bot.plugins"); len(l) != 3 || l[1] != "wx" {
		t.Errorf("list %v", l)
	}
	if c.String("bot.missing", "d") != "d" {
		t.Error("default")
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"[bad", "novalue", " = x"} {
		if err := New().Parse(strings.NewReader(s)); err == nil {
			t.Errorf("%q: expected error", s)
		}
	}
}

func TestSections(t *testing.T) {
	c := New()
	c.Parse(strings.NewReader("[exec.wx]\ncmd = a\nhelp = b\n[exec.dx]\ncmd = c\n[execx]\nk = v\n"))
	if s := c.Sections("exec"); len(s) != 2 || s[0] != "dx" || s[1] != "wx" {
		t.Error(s)
	}
}

func TestReplace(t *testing.T) {
	c, n := New(), New()
	c.Parse(strings.NewReader("[a]\nx = 1\ny = 2\n"))
	n.Parse(strings.NewReader("[a]\nx = 1\ny = 3\nz = 4\n"))
	if got := strings.Join(c.Replace(n), ","); got != "a.y,a.z" {
		t.Errorf("changed %q", got)
	}
	n2 := New()
	n2.Parse(strings.NewReader("[a]\nx = 1\n"))
	if got := strings.Join(c.Replace(n2), ","); got != "a.y,a.z" || c.Has("a.z") {
		t.Errorf("removed %q", got)
	}
	// Readers may run during a replace.
	done := make(chan bool)
	go func() {
		for i := 0; i < 1000; i++ {
			c.String("a.x", "")
		}
		done <- true
	}()
	for i := 0; i < 100; i++ {
		c.Replace(n)
	}
	<-done
}
