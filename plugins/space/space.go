// Package space predicts amateur satellite passes (CelesTrak TLEs,
// SGP4), lists their frequencies (SatNOGS DB) and tracks radiosondes
// (SondeHub).
package space

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/sat"
)

func init() {
	bot.Register(passCmd{})
	bot.Register(passCmd{visible: true})
	bot.Register(freqCmd{})
	bot.RegisterService(refresher{})
}

const defaultTLE = "https://celestrak.org/NORAD/elements/gp.php?GROUP=amateur&FORMAT=tle, " +
	"https://celestrak.org/NORAD/elements/gp.php?GROUP=stations&FORMAT=tle, " +
	"https://celestrak.org/NORAD/elements/gp.php?GROUP=weather&FORMAT=tle"

// Transmitter is one SatNOGS DB transmitter.
type Transmitter struct {
	Desc     string   `json:"description"`
	Alive    bool     `json:"alive"`
	Type     string   `json:"type"`
	UpLow    *float64 `json:"uplink_low"`
	UpHigh   *float64 `json:"uplink_high"`
	DownLow  *float64 `json:"downlink_low"`
	DownHigh *float64 `json:"downlink_high"`
	Mode     string   `json:"mode"`
	Invert   bool     `json:"invert"`
	NORAD    int      `json:"norad_cat_id"`
	Status   string   `json:"status"`
}

type data struct {
	mu     sync.Mutex
	tles   []*sat.TLE
	tx     map[int][]Transmitter
	loaded time.Time
	busy   bool
	err    string
}

var db = &data{}

func cacheDir(b *bot.Bot) string { return b.Conf.String("store.dir", "") }

// readCache returns a cached file's bytes if it is younger than maxAge.
func readCache(b *bot.Bot, name string, maxAge time.Duration) ([]byte, bool) {
	dir := cacheDir(b)
	if dir == "" {
		return nil, false
	}
	p := filepath.Join(dir, name)
	fi, err := os.Stat(p)
	if err != nil || time.Since(fi.ModTime()) > maxAge {
		return nil, false
	}
	raw, err := os.ReadFile(p)
	return raw, err == nil
}

func writeCache(b *bot.Bot, name string, raw []byte) {
	if dir := cacheDir(b); dir != "" {
		tmp := filepath.Join(dir, name+".tmp")
		if os.WriteFile(tmp, raw, 0o640) == nil {
			os.Rename(tmp, filepath.Join(dir, name))
		}
	}
}

// fetch returns the cached file, or downloads urls (concatenated).
func fetch(ctx context.Context, b *bot.Bot, name string, urls []string) ([]byte, error) {
	if raw, ok := readCache(b, name, 24*time.Hour); ok {
		return raw, nil
	}
	var all bytes.Buffer
	var errs []string
	for _, u := range urls {
		raw, err := b.Web.Download(ctx, u, 32<<20)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		all.Write(raw)
		all.WriteByte('\n')
	}
	if all.Len() == 0 {
		if raw, ok := readCache(b, name, 30*24*time.Hour); ok { // stale is better than nothing
			return raw, nil
		}
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	writeCache(b, name, all.Bytes())
	return all.Bytes(), nil
}

func (d *data) load(ctx context.Context, b *bot.Bot) {
	d.mu.Lock()
	if d.busy || time.Since(d.loaded) < 12*time.Hour {
		d.mu.Unlock()
		return
	}
	d.busy = true
	d.mu.Unlock()
	defer func() { d.mu.Lock(); d.busy = false; d.mu.Unlock() }()

	var tles []*sat.TLE
	var errs []string
	if raw, err := fetch(ctx, b, "tle.txt", tleURLs(b)); err != nil {
		errs = append(errs, "tle: "+err.Error())
	} else {
		tles = parseTLEs(raw)
	}
	tx := map[int][]Transmitter{}
	if u := b.Conf.String("sat.satnogs_url", "https://db.satnogs.org/api/transmitters/?format=json"); u != "" {
		if raw, err := fetch(ctx, b, "satnogs.json", []string{u}); err != nil {
			errs = append(errs, "satnogs: "+err.Error())
		} else {
			var l []Transmitter
			if err := json.Unmarshal(bytes.TrimSpace(raw), &l); err != nil {
				errs = append(errs, "satnogs: "+err.Error())
			}
			for _, t := range l {
				tx[t.NORAD] = append(tx[t.NORAD], t)
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err = strings.Join(errs, "; ")
	if len(tles) > 0 {
		d.tles, d.loaded = tles, time.Now()
	}
	if len(tx) > 0 {
		d.tx = tx
	}
	b.Log.Info("satellite data", "tles", len(d.tles), "transmitters", len(d.tx), "err", d.err)
}

// parseTLEs reads 3-line (name + 2) or bare 2-line sets, deduplicated by
// catalog number (first wins).
func parseTLEs(raw []byte) []*sat.TLE {
	var out []*sat.TLE
	seen := map[int]bool{}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		if l := strings.TrimRight(sc.Text(), " \r"); l != "" {
			lines = append(lines, l)
		}
	}
	for i := 0; i+1 < len(lines); i++ {
		if lines[i][0] != '1' || !strings.HasPrefix(lines[i+1], "2 ") || len(lines[i]) < 64 {
			continue
		}
		name := ""
		if i > 0 && lines[i-1][0] != '1' && lines[i-1][0] != '2' {
			name = lines[i-1]
		}
		t, err := sat.ParseTLE(name, lines[i], lines[i+1])
		if err == nil && !seen[t.NORAD] {
			seen[t.NORAD] = true
			out = append(out, t)
		}
		i++
	}
	return out
}

func tleURLs(b *bot.Bot) []string {
	if b.Conf.Has("sat.tle_urls") {
		return b.Conf.List("sat.tle_urls")
	}
	var out []string
	for _, u := range strings.Split(defaultTLE, ",") {
		out = append(out, strings.TrimSpace(u))
	}
	return out
}

type refresher struct{}

func (refresher) Name() string { return "satellites" }
func (refresher) Offline()     {}
func (refresher) Start(ctx context.Context, b *bot.Bot) error {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		db.load(ctx, b)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func norm(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, s)
}

// names returns the match keys of a TLE name: "AO-91 (FOX-1B)" gives
// AO91, FOX1B, AO91FOX1B.
func names(n string) []string {
	out := []string{norm(n)}
	for _, part := range strings.FieldsFunc(n, func(r rune) bool { return r == '(' || r == ')' || r == '&' || r == '/' }) {
		if k := norm(part); k != "" {
			out = append(out, k)
		}
	}
	return out
}

// find returns the best TLE for a query (name or catalog number).
func find(q string) (*sat.TLE, error) {
	db.mu.Lock()
	tles := db.tles
	e := db.err
	db.mu.Unlock()
	if len(tles) == 0 {
		if e != "" {
			return nil, fmt.Errorf("satellite data unavailable: %s", e)
		}
		return nil, fmt.Errorf("satellite data is loading, try again in a minute")
	}
	if n, err := strconv.Atoi(q); err == nil {
		for _, t := range tles {
			if t.NORAD == n {
				return t, nil
			}
		}
		return nil, fmt.Errorf("no satellite %d", n)
	}
	k := norm(q)
	if k == "" {
		return nil, fmt.Errorf("which satellite?")
	}
	var prefix, contains *sat.TLE
	for _, t := range tles {
		for _, n := range names(t.Name) {
			switch {
			case n == k:
				return t, nil
			case prefix == nil && strings.HasPrefix(n, k):
				prefix = t
			case contains == nil && strings.Contains(n, k):
				contains = t
			}
		}
	}
	if prefix != nil {
		return prefix, nil
	}
	if contains != nil {
		return contains, nil
	}
	return nil, fmt.Errorf("unknown satellite %q", q)
}

// short names a satellite as the operator would: the first name part.
func short(t *sat.TLE) string {
	n := t.Name
	if i := strings.Index(n, " ("); i > 0 {
		n = n[:i]
	}
	if n == "" {
		n = strconv.Itoa(t.NORAD)
	}
	return n
}

type passCmd struct{ visible bool }

func (p passCmd) Names() []string {
	if p.visible {
		return []string{"vispass", "vis"}
	}
	return []string{"satpass", "pass", "sat"}
}
func (p passCmd) Help() string {
	if p.visible {
		return "vispass <sat> [topN] [loc]: visible passes (sat sunlit, sky dark), 7 days"
	}
	return "satpass <sat> [topN] [loc]: next passes over 10 deg, UTC"
}

func (p passCmd) Run(c *bot.Ctx) ([]string, error) {
	n, args := bot.TopN(c.Args, 3)
	if len(args) == 0 {
		return nil, fmt.Errorf("usage: %s <sat> [topN] [loc]", p.Names()[0])
	}
	go db.load(context.Background(), c.Bot)
	t, err := find(args[0])
	if err != nil {
		return nil, err
	}
	s, err := sat.New(t)
	if err == sat.ErrDeepSpace {
		return []string{short(t) + ": high orbit, no pass prediction"}, nil
	} else if err != nil {
		return nil, err
	}
	pos, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(args[1:], " "))
	if err != nil {
		return nil, err
	}
	alt := 0.0
	if pos.HasAlt {
		alt = pos.Alt / 1000
	}
	o := sat.Observer{Lat: pos.Lat, Lon: pos.Lon, Alt: alt}
	minEl := c.Bot.Conf.Float("sat.min_el", 10)
	span, limit := 48*time.Hour, n
	if p.visible {
		span, minEl, limit = 7*24*time.Hour, c.Bot.Conf.Float("sat.vis_min_el", 20), 100
	}
	passes := s.Passes(o, time.Now().UTC(), span, minEl, limit)
	var items []string
	for _, ps := range passes {
		if p.visible && !ps.Visible {
			continue
		}
		dur := ps.LOS.Sub(ps.AOS).Round(time.Minute)
		items = append(items, fmt.Sprintf("%s %s %dm %.0fdeg %s-%s", ps.AOS.Format("Mon"), ps.AOS.Format("15:04"),
			int(dur.Minutes()), ps.Max, geo.Compass(ps.AOSAz), geo.Compass(ps.LOSAz)))
		if len(items) == n {
			break
		}
	}
	head := fmt.Sprintf("%s over %s UTC:", short(t), pos.Grid())
	if len(items) == 0 {
		if p.visible {
			return []string{head + " no visible pass in 7 days"}, nil
		}
		return []string{head + fmt.Sprintf(" no pass over %.0f deg in 48h", minEl)}, nil
	}
	if age := time.Since(t.Epoch); age > 14*24*time.Hour {
		items = append(items, fmt.Sprintf("(TLE %dd old)", int(age.Hours()/24)))
	}
	return bot.Pack(append([]string{head}, items...), " ", 67), nil
}

type freqCmd struct{}

func (freqCmd) Names() []string { return []string{"satfreq", "sf"} }
func (freqCmd) Help() string {
	return "satfreq <sat> [page]: active amateur uplink/downlink frequencies (SatNOGS)"
}
func (freqCmd) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) == 0 {
		return nil, fmt.Errorf("usage: satfreq <sat> [page]")
	}
	go db.load(context.Background(), c.Bot)
	// A trailing number is a page, unless it is part of the name
	// (satfreq 25544, satfreq ao 7): the whole query is tried first.
	query, page := strings.Join(c.Args, " "), 1
	t, err := find(query)
	if err != nil && len(c.Args) > 1 {
		if n, e := strconv.Atoi(c.Args[len(c.Args)-1]); e == nil && n > 0 && n < 100 {
			q := strings.Join(c.Args[:len(c.Args)-1], " ")
			if t2, e2 := find(q); e2 == nil {
				t, err, query, page = t2, nil, q, n
			}
		}
	}
	if err != nil {
		return nil, err
	}
	db.mu.Lock()
	txs := db.tx[t.NORAD]
	db.mu.Unlock()
	items := freqItems(txs)
	if len(items) == 0 {
		return []string{short(t) + ": no active transmitters listed"}, nil
	}
	return freqPage(short(t), query, items, page, c.Bot.Conf.Int("bot.max_parts", 3)), nil
}

// freqItems lists the amateur transmitters, uplinks first; transmitters
// on the same frequencies are merged (dn 437.8 FSK/SSTV).
func freqItems(txs []Transmitter) []string {
	txs = append([]Transmitter(nil), txs...)
	sort.SliceStable(txs, func(i, j int) bool { return txs[i].UpLow != nil && txs[j].UpLow == nil })
	var keys []string
	modes := map[string][]string{}
	for _, x := range txs {
		if !x.Alive || (x.Status != "" && x.Status != "active") || x.DownLow == nil {
			continue
		}
		// Amateur frequencies only: SatNOGS also lists telemetry, voice and
		// data links outside the ham bands, which nobody here can use.
		if !hamBand(*x.DownLow) || (x.UpLow != nil && !hamBand(*x.UpLow)) {
			continue
		}
		k := ""
		if x.UpLow != nil {
			k = "up " + mhz(*x.UpLow, x.UpHigh) + " "
		}
		k += "dn " + mhz(*x.DownLow, x.DownHigh)
		if x.Invert {
			k += " inv"
		}
		if _, ok := modes[k]; !ok {
			keys = append(keys, k)
			modes[k] = nil
		}
		if x.Mode != "" && !slices.Contains(modes[k], x.Mode) {
			modes[k] = append(modes[k], x.Mode)
		}
	}
	items := make([]string, len(keys))
	for i, k := range keys {
		items[i] = k
		if m := modes[k]; len(m) > 0 {
			// Mode goes before "inv": up .. dn .. USB inv.
			if base, ok := strings.CutSuffix(k, " inv"); ok {
				items[i] = base + " " + strings.Join(m, "/") + " inv"
			} else {
				items[i] = k + " " + strings.Join(m, "/")
			}
		}
	}
	return items
}

// freqPage returns page n: one transmitter (up/down pair) per message,
// at most max messages; a page with more after it ends with the command
// for the next one, on its last line when it fits, else on its own.
func freqPage(name, query string, items []string, n, parts int) []string {
	parts = max(parts, 1)
	head := func(p int) string {
		if p == 1 {
			return name + ": "
		}
		return fmt.Sprintf("%s %d: ", name, p)
	}
	more := func(p, left int) string {
		return fmt.Sprintf("(+%d: sf %s %d)", left, strings.ToLower(query), p+1)
	}
	for i, p := 0, 1; i < len(items); p++ {
		j := min(i+parts, len(items))
		page := append([]string(nil), items[i:j]...)
		page[0] = head(p) + page[0]
		if j < len(items) {
			if last := page[len(page)-1] + " " + more(p, len(items)-j); len([]rune(last)) <= 67 {
				page[len(page)-1] = last
			} else if len(page) > 1 {
				j--
				page[len(page)-1] = more(p, len(items)-j)
			}
		}
		if p == n {
			return page
		}
		i = j
	}
	return []string{fmt.Sprintf("%s: no page %d", name, n)}
}

// hamBands are amateur band edges in MHz (widest of the three ITU
// regions) from 15 m up, where amateur satellites work.
var hamBands = [][2]float64{
	{21, 21.45}, {28, 29.7}, {50, 54}, {144, 148}, {222, 225}, {420, 450}, {902, 928},
	{1240, 1300}, {2300, 2450}, {3300, 3500}, {5650, 5925}, {10000, 10500},
	{24000, 24250}, {47000, 47200}, {76000, 81000},
}

// hamBand reports whether hz is in an amateur band.
func hamBand(hz float64) bool {
	f := hz / 1e6
	for _, b := range hamBands {
		if f >= b[0] && f <= b[1] {
			return true
		}
	}
	return false
}

func mhz(lo float64, hi *float64) string {
	s := strconv.FormatFloat(lo/1e6, 'f', -1, 64)
	if hi != nil && *hi > lo {
		s += "-" + strconv.FormatFloat(*hi/1e6, 'f', -1, 64)
	}
	return s
}
