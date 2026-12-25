// Package repeater finds nearby amateur repeaters from HearHam and
// repeatermap.de data, downloaded daily and searched locally.
package repeater

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/ham"
)

// Repeater is a normalised repeater record.
type Repeater struct {
	Call   string  `json:"c"`
	Freq   float64 `json:"f"` // output (listen) frequency, MHz
	Shift  float64 `json:"s"` // input minus output, MHz
	Tone   string  `json:"t,omitempty"`
	Mode   string  `json:"m"`
	Lat    float64 `json:"la"`
	Lon    float64 `json:"lo"`
	City   string  `json:"q,omitempty"`
	Source string  `json:"src"`
}

type db struct {
	mu      sync.Mutex
	list    []Repeater
	loaded  time.Time
	loading bool
	lastErr string
}

var data = &db{}

func init() {
	bot.Register(cmd{})
	bot.RegisterService(svc{})
}

const maxDownload = 64 << 20

func dataFile(b *bot.Bot) string {
	dir := b.Conf.String("store.dir", "")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "repeaters.json")
}

// load reads the cached file, refreshing it from the network if older
// than a day. Safe to call concurrently; only one load runs.
func (d *db) load(ctx context.Context, b *bot.Bot) {
	d.mu.Lock()
	if d.loading {
		d.mu.Unlock()
		return
	}
	d.loading = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.loading = false
		d.mu.Unlock()
	}()

	path := dataFile(b)
	if path != "" && len(d.snapshot()) == 0 {
		if raw, err := os.ReadFile(path); err == nil {
			var l []Repeater
			if json.Unmarshal(raw, &l) == nil && len(l) > 0 {
				fi, _ := os.Stat(path)
				d.set(l, fi.ModTime(), "")
			}
		}
	}
	d.mu.Lock()
	fresh := time.Since(d.loaded) < 24*time.Hour
	d.mu.Unlock()
	if fresh {
		return
	}
	var all []Repeater
	var errs []string
	if u := b.Conf.String("repeater.hearham_url", "https://hearham.com/api/repeaters/v1"); u != "" {
		if l, err := hearham(ctx, b, u); err == nil {
			all = append(all, l...)
		} else {
			errs = append(errs, "hearham: "+err.Error())
		}
	}
	if u := b.Conf.String("repeater.repeatermap_url", "https://www.repeatermap.de/apinew.php"); u != "" {
		if l, err := repeatermap(ctx, b, u); err == nil {
			all = append(all, l...)
		} else {
			errs = append(errs, "repeatermap: "+err.Error())
		}
	}
	if len(all) == 0 {
		d.mu.Lock()
		d.lastErr = strings.Join(errs, "; ")
		d.mu.Unlock()
		b.Log.Warn("repeater data download failed", "err", strings.Join(errs, "; "))
		return
	}
	all = dedupe(all)
	d.set(all, time.Now(), strings.Join(errs, "; "))
	b.Log.Info("repeater data loaded", "count", len(all))
	if path != "" {
		if raw, err := json.Marshal(all); err == nil {
			tmp := path + ".tmp"
			if os.WriteFile(tmp, raw, 0o640) == nil {
				os.Rename(tmp, path)
			}
		}
	}
}

func (d *db) set(l []Repeater, t time.Time, e string) {
	d.mu.Lock()
	d.list, d.loaded, d.lastErr = l, t, e
	d.mu.Unlock()
}

func (d *db) snapshot() []Repeater {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.list
}

// dedupe drops entries with the same call, frequency (10 kHz) and ~1 km.
func dedupe(l []Repeater) []Repeater {
	seen := map[string]bool{}
	out := l[:0]
	for _, r := range l {
		k := fmt.Sprintf("%s|%.2f|%.2f|%.2f", strings.ToUpper(r.Call), r.Freq, r.Lat, r.Lon)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out
}

func normMode(m string) string {
	m = strings.ToUpper(strings.TrimSpace(m))
	switch {
	case strings.HasPrefix(m, "YSF"), strings.HasPrefix(m, "C4FM"), m == "FUSION":
		return "C4FM"
	case strings.HasPrefix(m, "D-STAR"), strings.HasPrefix(m, "DSTAR"):
		return "DSTAR"
	case strings.HasPrefix(m, "DMR"):
		return "DMR"
	case m == "FM", m == "NFM", m == "ANALOG", m == "":
		return "FM"
	}
	return m
}

func hearham(ctx context.Context, b *bot.Bot, u string) ([]Repeater, error) {
	raw, err := b.Web.Download(ctx, u, maxDownload)
	if err != nil {
		return nil, err
	}
	var l []struct {
		Call        string  `json:"callsign"`
		Lat         float64 `json:"latitude"`
		Lon         float64 `json:"longitude"`
		City        string  `json:"city"`
		Mode        string  `json:"mode"`
		Encode      string  `json:"encode"`
		Frequency   float64 `json:"frequency"`
		Offset      float64 `json:"offset"`
		Operational *int    `json:"operational"`
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, err
	}
	out := make([]Repeater, 0, len(l))
	for _, r := range l {
		if r.Operational != nil && *r.Operational == 0 || r.Frequency <= 0 || math.Abs(r.Lat) > 90 || math.Abs(r.Lon) > 180 {
			continue
		}
		out = append(out, Repeater{Call: strings.ToUpper(r.Call), Freq: r.Frequency / 1e6, Shift: r.Offset / 1e6,
			Tone: tone(r.Encode), Mode: normMode(r.Mode), Lat: r.Lat, Lon: r.Lon, City: r.City, Source: "hearham"})
	}
	return out, nil
}

func repeatermap(ctx context.Context, b *bot.Bot, u string) ([]Repeater, error) {
	raw, err := b.Web.Download(ctx, u, maxDownload)
	if err != nil {
		return nil, err
	}
	var r struct {
		Relais []struct {
			Call    string  `json:"call"`
			Mode    string  `json:"mode"`
			RX      float64 `json:"rx"`
			TX      float64 `json:"tx"`
			Lat     float64 `json:"lat"`
			Lon     float64 `json:"lon"`
			QTH     string  `json:"qth"`
			Locator string  `json:"locator"`
			Remarks string  `json:"remarks"`
		} `json:"relais"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	out := make([]Repeater, 0, len(r.Relais))
	for _, x := range r.Relais {
		if x.RX <= 0 {
			continue
		}
		lat, lon := x.Lat, x.Lon
		if lat == 0 && lon == 0 && geo.IsGrid(x.Locator) {
			lat, lon, _ = geo.FromGrid(x.Locator)
		}
		if lat == 0 && lon == 0 {
			continue
		}
		sh := 0.0
		if x.TX > 0 {
			sh = math.Round((x.TX-x.RX)*1000) / 1000
		}
		out = append(out, Repeater{Call: strings.ToUpper(x.Call), Freq: x.RX, Shift: sh, Mode: normMode(x.Mode),
			Tone: tone(x.Remarks), Lat: lat, Lon: lon, City: x.QTH, Source: "repeatermap"})
	}
	return out, nil
}

// tone extracts a CTCSS tone ("88.5", "CTCSS 88.5 Hz", "T88.5") or "".
func tone(s string) string {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '/' }) {
		w = strings.TrimSuffix(strings.TrimPrefix(strings.ToUpper(w), "T"), "HZ")
		if f, err := strconv.ParseFloat(w, 64); err == nil && f >= 67 && f <= 254.1 {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	return ""
}

type svc struct{}

func (svc) Name() string { return "repeater" }
func (svc) Offline()     {}
func (svc) Start(ctx context.Context, b *bot.Bot) error {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		data.load(ctx, b)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

type cmd struct{}

func (cmd) Names() []string { return []string{"rpt", "repeater", "rptr"} }
func (cmd) Help() string {
	return "rpt [2m/70cm/...] [fm/dmr/c4fm/dstar] [topN] [loc]: nearest repeaters"
}

func (cmd) Run(c *bot.Ctx) ([]string, error) {
	list := data.snapshot()
	if len(list) == 0 {
		go data.load(context.Background(), c.Bot)
		data.mu.Lock()
		e := data.lastErr
		data.mu.Unlock()
		if e != "" {
			return nil, fmt.Errorf("repeater data unavailable: %s", e)
		}
		return []string{"Repeater data is loading, try again in a minute."}, nil
	}
	n, args := bot.TopN(c.Args, 1)
	var band, mode string
	var rest []string
	for _, a := range args {
		switch {
		case ham.ParseBand(a) != "" && strings.HasSuffix(strings.ToLower(a), "m"):
			band = ham.ParseBand(a)
		case ham.ParseMode(a) != "":
			mode = ham.ParseMode(a)
		default:
			rest = append(rest, a)
		}
	}
	p, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(rest, " "))
	if err != nil {
		return nil, err
	}
	type hit struct {
		r Repeater
		d float64
	}
	var hits []hit
	for _, r := range list {
		if band != "" && ham.Band(r.Freq*1000) != band {
			continue
		}
		if mode != "" && r.Mode != mode {
			continue
		}
		if math.Abs(r.Lat-p.Lat) > 3 { // cheap prefilter (~330 km)
			continue
		}
		hits = append(hits, hit{r, geo.Distance(p.Lat, p.Lon, r.Lat, r.Lon)})
	}
	if len(hits) == 0 {
		return []string{"No matching repeater within ~300 km"}, nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].d < hits[j].d })
	if len(hits) > n {
		hits = hits[:n]
	}
	var out []string
	for _, h := range hits {
		r := h.r
		s := fmt.Sprintf("%s %s", r.Call, strconv.FormatFloat(r.Freq, 'f', -1, 64))
		if r.Shift != 0 {
			s += fmt.Sprintf("%+g", r.Shift)
		}
		if r.Tone != "" {
			s += " T" + r.Tone
		}
		s += fmt.Sprintf(" %s %.0fkm %s", r.Mode, h.d, geo.Compass(geo.Bearing(p.Lat, p.Lon, r.Lat, r.Lon)))
		if r.City != "" {
			s += " " + r.City
		}
		out = append(out, aprs.ASCII(s))
	}
	return out, nil
}
