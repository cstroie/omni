// Package status serves the bot's web pages: a public command reference
// and health check, and a private technical status page, JSON and
// Prometheus metrics.
package status

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/aprsis"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/stats"
)

//go:embed tmpl/*.html
var tmplFS embed.FS

// Info is the APRS-specific state the daemon reports.
type Info struct {
	APRSIS      aprsis.Status `json:"aprsis"`
	Tracked     int           `json:"tracked_stations"`
	Positions   int           `json:"cached_positions"`
	PendingAcks int           `json:"pending_acks"`
	TxQueue     int           `json:"tx_queue"`
	StoreDir    string        `json:"-"`
}

// Snapshot is everything shown on the status page.
type Snapshot struct {
	Name       string              `json:"name"`
	Owner      string              `json:"owner"`
	Version    string              `json:"version"`
	GoVersion  string              `json:"go_version"`
	Started    time.Time           `json:"started"`
	Now        time.Time           `json:"now"`
	MemBytes   uint64              `json:"mem_bytes"`
	Goroutines int                 `json:"goroutines"`
	StoreBytes int64               `json:"store_bytes"`
	Info       Info                `json:"info"`
	Counters   []stats.Sample      `json:"counters"`
	Commands   []stats.TimerRow    `json:"commands"`
	Upstreams  []Upstream          `json:"upstreams"`
	Recent     []stats.Event       `json:"recent"`
	Sections   []bot.StatusSection `json:"sections"`
}

// Upstream is one external HTTP service.
type Upstream struct {
	stats.TimerRow
	CacheHits int64 `json:"cache_hits"`
}

// Server builds the handlers.
type Server struct {
	Bot     *bot.Bot
	Info    func() Info
	Healthy func() bool
	Log     *slog.Logger

	tmpl *template.Template
}

var funcs = template.FuncMap{
	"ms": func(d time.Duration) string {
		if d == 0 {
			return "-"
		}
		if d < 10*time.Millisecond {
			return fmt.Sprintf("%.1fms", float64(d)/1e6)
		}
		return fmt.Sprintf("%dms", d.Milliseconds())
	},
	"ago": func(t time.Time) string {
		if t.IsZero() {
			return "-"
		}
		return age(time.Since(t)) + " ago"
	},
	"utc": func(t time.Time) string {
		if t.IsZero() {
			return "-"
		}
		return t.UTC().Format("2006-01-02 15:04:05Z")
	},
	"hms": func(t time.Time) string { return t.UTC().Format("15:04:05Z") },
	"age": func(t time.Time) string { return age(time.Since(t)) },
	"bytes": func(n any) string {
		var v float64
		switch x := n.(type) {
		case int64:
			v = float64(x)
		case uint64:
			v = float64(x)
		case int:
			v = float64(x)
		}
		switch {
		case v >= 1<<20:
			return fmt.Sprintf("%.1f MiB", v/(1<<20))
		case v >= 1<<10:
			return fmt.Sprintf("%.1f KiB", v/(1<<10))
		}
		return fmt.Sprintf("%.0f B", v)
	},
	"num": func(f float64) string {
		return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.2f", f), "0"), ".0")
	},
	"join": strings.Join,
}

func age(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd%02dh", int(d.Hours())/24, int(d.Hours())%24)
}

func (s *Server) init() {
	if s.tmpl == nil {
		s.tmpl = template.Must(template.New("").Funcs(funcs).ParseFS(tmplFS, "tmpl/*.html"))
	}
}

// Snapshot collects the current state.
func (s *Server) Snapshot() Snapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	snap := Snapshot{
		Name: s.Bot.Name, Owner: s.Bot.Owner, Version: s.Bot.Version, GoVersion: runtime.Version(),
		Started: s.Bot.Started, Now: time.Now(),
		MemBytes: ms.Sys, Goroutines: runtime.NumGoroutine(),
		Counters: stats.Default.Scalars(),
		Recent:   stats.Recent.List(),
		Sections: s.Bot.StatusSections(),
	}
	if s.Info != nil {
		snap.Info = s.Info()
		snap.StoreBytes = dirSize(snap.Info.StoreDir)
	}
	if t := stats.Default.Timer("omni_command"); t != nil {
		snap.Commands = t.Rows()
	}
	var hits map[string]int64
	if v := stats.Default.Vec("omni_upstream_cache_hits_total"); v != nil {
		hits = v.Values()
	}
	if t := stats.Default.Timer("omni_upstream"); t != nil {
		for _, r := range t.Rows() {
			snap.Upstreams = append(snap.Upstreams, Upstream{TimerRow: r, CacheHits: hits[r.Key]})
		}
	}
	return snap
}

func dirSize(dir string) int64 {
	if dir == "" {
		return 0
	}
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	s.init()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil && s.Log != nil {
		s.Log.Warn("template", "name", name, "err", err)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

func (s *Server) commands(w http.ResponseWriter, r *http.Request) {
	s.render(w, "commands.html", struct {
		Name, Owner, Version string
		Commands             []bot.CommandInfo
		MaxParts, TrackDays  int
	}{s.Bot.Name, s.Bot.Owner, s.Bot.Version, s.Bot.CommandList(), s.Bot.Conf.Int("bot.max_parts", 3),
		int(s.Bot.Conf.Duration("aprsis.track_keep", 14*24*time.Hour).Hours() / 24)})
}

func (s *Server) commandsJSON(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Bot.CommandList())
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	if s.Healthy != nil && !s.Healthy() {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintln(w, "not connected")
		return
	}
	fmt.Fprintln(w, "ok")
}

func get(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	}
}

// Public serves /commands, /commands.json and /healthz.
func (s *Server) Public() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/commands", get(s.commands))
	m.HandleFunc("/commands.json", get(s.commandsJSON))
	m.HandleFunc("/healthz", get(s.healthz))
	m.HandleFunc("/", get(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/commands", http.StatusFound)
	}))
	return m
}

// Private serves everything: the public pages plus /, /status.json and /metrics.
func (s *Server) Private() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/commands", get(s.commands))
	m.HandleFunc("/commands.json", get(s.commandsJSON))
	m.HandleFunc("/healthz", get(s.healthz))
	m.HandleFunc("/status.json", get(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.Snapshot()) }))
	m.HandleFunc("/metrics", get(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		stats.Default.WritePrometheus(w)
	}))
	m.HandleFunc("/", get(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		s.render(w, "status.html", s.Snapshot())
	}))
	return m
}

// Serve runs h on addr until ctx ends.
func Serve(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	log.Info("http listening", "addr", ln.Addr().String())
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
