package status

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/aprsis"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/stats"
	"github.com/cstroie/omni/internal/store"
)

type hello struct{}

func (hello) Names() []string                { return []string{"hello", "hi"} }
func (hello) Help() string                   { return "hello: say <hello>" }
func (hello) Run(*bot.Ctx) ([]string, error) { return []string{"hi"}, nil }

func newServer(t *testing.T, healthy bool) *Server {
	bot.Register(hello{})
	c := config.New()
	c.Set("bot.owner", "YO6XXX")
	c.Set("bot.rate_burst", "100")
	st, _ := store.Open("")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := bot.New(c, st, log, nil, "1.2.3")
	b.Handle(context.Background(), "YO6XXX-9", "hello secret text")
	stats.NewTimerVec("omni_upstream", "x", "host").Observe("api.example", 120*time.Millisecond, errors.New("HTTP 500"))
	return &Server{Bot: b, Log: log, Healthy: func() bool { return healthy },
		Info: func() Info {
			return Info{APRSIS: aprsis.Status{Server: "t2test:14580", Connected: true, Verified: true,
				Since: time.Now().Add(-time.Hour), Filter: "g/OMNI b/YO6XXX-9"}, Tracked: 1}
		}}
}

func fetch(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec.Code, rec.Body.String()
}

func TestPublic(t *testing.T) {
	h := newServer(t, true).Public()
	code, body := fetch(t, h, "/commands")
	if code != 200 || !strings.Contains(body, "<code>hello</code>") || !strings.Contains(body, "say &lt;hello&gt;") ||
		!strings.Contains(body, "operated by YO6XXX") {
		t.Errorf("commands %d %s", code, body)
	}
	if code, body := fetch(t, h, "/commands.json"); code != 200 || !strings.Contains(body, `"aliases": [`) {
		t.Errorf("json %d %s", code, body)
	}
	if code, _ := fetch(t, h, "/healthz"); code != 200 {
		t.Error("healthz", code)
	}
	for _, p := range []string{"/status.json", "/metrics", "/x"} {
		if code, _ := fetch(t, h, p); code != 404 {
			t.Errorf("%s exposed publicly: %d", p, code)
		}
	}
	if code, _ := fetch(t, h, "/"); code != 302 {
		t.Error("root redirect", code)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/commands", nil))
	if rec.Code != 405 {
		t.Error("POST allowed")
	}
}

func TestPrivate(t *testing.T) {
	bot.RegisterStatus(func(*bot.Bot) bot.StatusSection {
		return bot.StatusSection{Title: "Test section", Columns: []string{"Col"}, Rows: [][]string{{"cell<1>"}}}
	})
	h := newServer(t, false).Private()
	code, body := fetch(t, h, "/")
	for _, want := range []string{"verified", "t2test:14580", "g/OMNI b/YO6XXX-9", "<code>hello</code>",
		"api.example", "HTTP 500", "YO6XXX-9", "omni_rate_limited_total",
		"<h2>Test section</h2>", "<td>cell&lt;1&gt;</td>"} {
		if !strings.Contains(body, want) {
			t.Errorf("status page missing %q", want)
		}
	}
	if code != 200 || strings.Contains(body, "secret text") {
		t.Error("arguments must be masked by default")
	}
	if code, body := fetch(t, h, "/metrics"); code != 200 || !strings.Contains(body, `omni_command_seconds_count{cmd="hello"}`) {
		t.Errorf("metrics %d %s", code, body)
	}
	if code, body := fetch(t, h, "/status.json"); code != 200 || !strings.Contains(body, `"tracked_stations": 1`) {
		t.Errorf("json %d", code)
	}
	if code, _ := fetch(t, h, "/healthz"); code != 503 {
		t.Error("healthz should fail when disconnected", code)
	}
}
