package bot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/aprs/internal/config"
)

type echo struct{}

func (echo) Names() []string { return []string{"echo", "e"} }
func (echo) Help() string    { return "echo <text>: repeat text" }
func (echo) Run(c *Ctx) ([]string, error) {
	switch c.Text {
	case "fail":
		return nil, errors.New("boom")
	case "panic":
		panic("x")
	}
	return []string{c.From + " " + c.Text}, nil
}

func newBot(t *testing.T, conf string) *Bot {
	commands = nil
	Register(echo{})
	c := config.New()
	if err := c.Parse(strings.NewReader(conf)); err != nil {
		t.Fatal(err)
	}
	return New(c, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, "test")
}

func TestDispatch(t *testing.T) {
	b := newBot(t, "[bot]\nrate_burst=100")
	ctx := context.Background()
	if r := b.Handle(ctx, "yo6xxx", "E  hello  world"); len(r) != 1 || r[0] != "YO6XXX hello  world" {
		t.Errorf("%q", r)
	}
	if r := b.Handle(ctx, "A", "?"); !strings.Contains(r[0], "echo") {
		t.Errorf("%q", r)
	}
	if r := b.Handle(ctx, "A", "? e"); !strings.Contains(r[0], "aka e") {
		t.Errorf("%q", r)
	}
	if r := b.Handle(ctx, "A", "nope"); !strings.HasPrefix(r[0], "Unknown") {
		t.Errorf("%q", r)
	}
	b.Handle(ctx, "A", "nope")
	b.Handle(ctx, "A", "nope")
	if r := b.Handle(ctx, "A", "nope"); r != nil {
		t.Errorf("4th unknown should be silent: %q", r)
	}
	if r := b.Handle(ctx, "A", "e x imp"); r[0] != "A x" {
		t.Errorf("units suffix not stripped: %q", r)
	}
	if r := b.Handle(ctx, "A", "echo fail"); !strings.Contains(r[0], "boom") {
		t.Errorf("%q", r)
	}
	if r := b.Handle(ctx, "A", "echo panic"); !strings.Contains(r[0], "internal") {
		t.Errorf("%q", r)
	}
	if r := b.Handle(ctx, "A", "   "); r != nil {
		t.Errorf("%q", r)
	}
}

func TestDisable(t *testing.T) {
	b := newBot(t, "[bot]\ndisable=echo")
	if _, ok := b.Lookup("e"); ok {
		t.Error("disabled")
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(2, 10*time.Second)
	now := time.Unix(0, 0)
	seq := []limitResult{limitOK, limitOK, limitWarn, limitDrop}
	for i, want := range seq {
		if got := l.allow("A", now); got != want {
			t.Errorf("%d: %v want %v", i, got, want)
		}
	}
	if l.allow("B", now) != limitOK {
		t.Error("independent")
	}
	if l.allow("A", now.Add(10*time.Second)) != limitOK {
		t.Error("refill")
	}
}
