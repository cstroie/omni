// Package bottest builds a Bot for plugin tests with HTTP endpoints
// pointed at a local test server.
package bottest

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/store"
)

// New returns a bot whose config is conf with "{{URL}}" replaced by the
// URL of a test server running h.
func New(t *testing.T, conf string, h http.Handler) *bot.Bot {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := config.New()
	if err := c.Parse(strings.NewReader(strings.ReplaceAll(conf, "{{URL}}", srv.URL))); err != nil {
		t.Fatal(err)
	}
	if !c.Has("bot.rate_burst") {
		c.Set("bot.rate_burst", "1000")
	}
	st, _ := store.Open("")
	return bot.New(c, st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, "test")
}

// Heard feeds a TNC2 packet to the bot's position cache.
func Heard(t *testing.T, b *bot.Bot, line string) {
	t.Helper()
	p, err := aprs.Parse(line)
	if err != nil {
		t.Fatal(err)
	}
	b.Loc.Heard(p, timeNow())
	b.Heard(p.Src)
}

// Outbox records what the bot sends on its own (not replies).
type Outbox struct {
	mu   sync.Mutex
	msgs []string
	raw  []string
}

// Capture installs and returns an Outbox as b.Out.
func Capture(b *bot.Bot) *Outbox {
	o := &Outbox{}
	b.Out = o
	return o
}

func (o *Outbox) SendMessage(to, text string) {
	o.mu.Lock()
	o.msgs = append(o.msgs, to+": "+text)
	o.mu.Unlock()
}

func (o *Outbox) SendRaw(payload string) {
	o.mu.Lock()
	o.raw = append(o.raw, payload)
	o.mu.Unlock()
}

// Wait returns the messages sent once at least n arrived (or after 2 s).
func (o *Outbox) Wait(n int) []string {
	for i := 0; i < 200; i++ {
		o.mu.Lock()
		if len(o.msgs) >= n {
			l := append([]string(nil), o.msgs...)
			o.mu.Unlock()
			return l
		}
		o.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.msgs...)
}

// Take returns and clears the recorded messages and raw payloads.
func (o *Outbox) Take() (msgs, raw []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	msgs, raw = o.msgs, o.raw
	o.msgs, o.raw = nil, nil
	return
}

// Ask runs one command and returns the joined reply.
func Ask(b *bot.Bot, from, text string) string {
	return strings.Join(b.Handle(context.Background(), from, text), " | ")
}
