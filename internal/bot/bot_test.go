package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/config"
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

func TestReloadWhileHandling(t *testing.T) {
	b := newBot(t, "[bot]\nrate_burst = 1000")
	off, on := config.New(), config.New()
	off.Parse(strings.NewReader("[bot]\nrate_burst = 1000\ndisable = echo"))
	on.Parse(strings.NewReader("[bot]\nrate_burst = 1000"))
	done := make(chan bool)
	go func() {
		for i := 0; i < 200; i++ {
			b.Handle(context.Background(), "YO6XXX", "e hi")
			b.CommandList()
		}
		done <- true
	}()
	for i := 0; i < 50; i++ {
		b.Conf.Replace(off)
		b.Reload()
		b.Conf.Replace(on)
		b.Reload()
	}
	<-done
	b.Conf.Replace(off)
	b.Reload()
	if got := b.Handle(context.Background(), "YO6NEW", "e hi"); len(got) != 1 || !strings.HasPrefix(got[0], "Unknown command") {
		t.Errorf("disabled after reload: %q", got)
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

func TestPack(t *testing.T) {
	got := Pack([]string{"aaaa", "bbbb", "cccc"}, " | ", 11)
	if len(got) != 2 || got[0] != "aaaa | bbbb" || got[1] != "cccc" {
		t.Errorf("%q", got)
	}
	n, rest := TopN([]string{"top3", "20m"}, 5)
	if n != 3 || len(rest) != 1 || rest[0] != "20m" {
		t.Error(n, rest)
	}
	if n, _ := TopN([]string{"top99"}, 5); n != 10 {
		t.Error(n)
	}
}

type named string

func (n named) Names() []string            { return []string{string(n)} }
func (n named) Help() string               { return string(n) }
func (n named) Run(*Ctx) ([]string, error) { return nil, nil }

func TestHelpOverflow(t *testing.T) {
	commands = nil
	for i := 0; i < 60; i++ {
		Register(named(fmt.Sprintf("command%02d", i)))
	}
	c := config.New()
	c.Set("bot.help_url", "https://omni.example/commands")
	c.Set("bot.rate_burst", "100")
	b := New(c, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, "t")
	r := b.Handle(context.Background(), "A", "?")
	if len(r) != 3 || !strings.HasSuffix(r[2], "More: ? 2") {
		t.Errorf("%q", r)
	}
	// All pages together list every command exactly once.
	seen := map[string]int{}
	for p := 1; p < 10; p++ {
		page := b.Handle(context.Background(), "A", fmt.Sprintf("? %d", p))
		if strings.HasPrefix(page[0], "No help page") {
			break
		}
		if len(page) > 3 {
			t.Errorf("page %d has %d parts", p, len(page))
		}
		for _, l := range page {
			for _, w := range strings.Fields(l) {
				if strings.HasPrefix(w, "command") {
					seen[w]++
				}
			}
		}
		if strings.HasSuffix(page[len(page)-1], "All: https://omni.example/commands") && len(seen) != 60 {
			t.Errorf("last page %d, %d commands seen", p, len(seen))
		}
	}
	for k, v := range seen {
		if v != 1 {
			t.Errorf("%s listed %d times", k, v)
		}
	}
	if len(seen) != 60 {
		t.Errorf("%d commands listed", len(seen))
	}
	for _, l := range r {
		if len(l) > 67 {
			t.Errorf("part too long: %d", len(l))
		}
	}
}

func TestSourcesDefaults(t *testing.T) {
	b := newBot(t, "[aprsfi]\nkey = k\nurl =\n[geo]\nurl =")
	if k, u := b.Loc.APRSfi(); k != "k" || u == "" {
		t.Errorf("empty aprsfi.url must keep the default: %q %q", k, u)
	}
	if _, err := b.Loc.Geocode(context.Background(), "paris"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("empty geo.url must turn geocoding off: %v", err)
	}
}
