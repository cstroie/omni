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
