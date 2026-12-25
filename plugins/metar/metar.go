// Package metar provides METAR and TAF from aviationweather.gov (keyless).
package metar

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
)

func init() {
	bot.RegisterFallback(bot.Fallback{Name: "metar", Run: fallback})
	bot.Register(cmd{taf: false})
	bot.Register(cmd{taf: true})
}

const defaultURL = "https://aviationweather.gov/api/data"

var icaoRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{3}$`)

// IsICAO reports whether s looks like an ICAO airport code and not a grid.
func IsICAO(s string) bool {
	s = strings.ToUpper(s)
	return icaoRe.MatchString(s) && !geo.IsGrid(s)
}

type cmd struct{ taf bool }

func (m cmd) Names() []string {
	if m.taf {
		return []string{"taf"}
	}
	return []string{"metar", "mtr"}
}

func (m cmd) Help() string {
	if m.taf {
		return "taf [ICAO/loc] [full]: TAF of airport or nearest one"
	}
	return "metar [ICAO/loc] [full] [topN]: METAR (full: +TAF) of airport or nearest"
}

type report struct {
	ICAO string  `json:"icaoId"`
	Raw  string  `json:"rawOb"`
	TAF  string  `json:"rawTAF"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
}

func (r report) text() string {
	if r.TAF != "" {
		return r.TAF
	}
	return r.Raw
}

// MaxParts gives taf its own limit (taf.max_parts, default 4): a TAF
// has more change groups than fit in three messages.
func (m cmd) MaxParts(b *bot.Bot, def int) int {
	if m.taf {
		return b.Conf.Int("taf.max_parts", 4)
	}
	return def
}

func (m cmd) Run(c *bot.Ctx) ([]string, error) {
	n, args := bot.TopN(c.Args, 1)
	full := false
	var rest []string
	for _, a := range args {
		if strings.EqualFold(a, "full") {
			full = true
		} else {
			rest = append(rest, a)
		}
	}
	kinds := []string{"metar"}
	if m.taf {
		kinds = []string{"taf"}
	}
	if full {
		kinds = []string{"metar", "taf"}
	}
	if len(rest) == 1 && IsICAO(rest[0]) {
		var out []string
		for _, k := range kinds {
			r, err := byID(c, k, strings.ToUpper(rest[0]))
			if err != nil {
				return nil, err
			}
			if r == "" {
				out = append(out, "No "+strings.ToUpper(k)+" for "+strings.ToUpper(rest[0]))
				continue
			}
			out = append(out, lines(r)...)
		}
		return out, nil
	}
	p, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(rest, " "))
	if err != nil {
		return nil, err
	}
	near, err := nearest(c, kinds[0], p.Lat, p.Lon, n)
	if err != nil {
		return nil, err
	}
	if len(near) == 0 {
		return []string{"No " + strings.ToUpper(kinds[0]) + " station near " + p.Name}, nil
	}
	var out []string
	for _, r := range near {
		brg := geo.Compass(geo.Bearing(p.Lat, p.Lon, r.Lat, r.Lon))
		out = append(out, lines(fmt.Sprintf("%.0fkm %s: %s", geo.Distance(p.Lat, p.Lon, r.Lat, r.Lon), brg, clean(r.text())))...)
		if full {
			if t, err := byID(c, "taf", r.ICAO); err == nil && t != "" {
				out = append(out, lines(t)...)
			}
		}
	}
	return out, nil
}

// changeRe starts a TAF change group or a METAR trend/remarks section.
var changeRe = regexp.MustCompile(`^(TEMPO|BECMG|NOSIG|RMK|PROB\d\d|FM\d{6})$`)

// lines splits a report into messages before its change groups, so a
// group (TEMPO 2512/2514 5000 -RA BR) is never cut across two messages.
// TAF groups that are already over are left out; short groups share a
// message when they fit.
func lines(report string) []string { return linesAt(report, time.Now().UTC()) }

func linesAt(report string, now time.Time) []string {
	var groups []string
	cur := ""
	for _, w := range strings.Fields(report) {
		// PROB30 TEMPO is one group: only split before the first.
		if changeRe.MatchString(w) && cur != "" && !strings.HasPrefix(lastWord(cur), "PROB") {
			groups = append(groups, cur)
			cur = w
			continue
		}
		if cur != "" {
			cur += " "
		}
		cur += w
	}
	if cur != "" {
		groups = append(groups, cur)
	}
	var items []string
	for _, g := range current(groups, now) {
		items = append(items, breakGroup(g, 67)...)
	}
	return bot.Pack(items, " ", 67)
}

// tempRe is the METAR temperature/dew point group (02/M03).
var tempRe = regexp.MustCompile(`^M?\d\d/(M?\d\d)?$`)

// breakGroup cuts a group longer than width: before the temperature
// group when both halves fit (wind, visibility and clouds; then
// temperature, pressure and the rest), otherwise between words.
func breakGroup(g string, width int) []string {
	if len([]rune(g)) <= width {
		return []string{g}
	}
	ws := strings.Fields(g)
	for i, w := range ws {
		if i > 0 && tempRe.MatchString(w) {
			a, b := strings.Join(ws[:i], " "), strings.Join(ws[i:], " ")
			if len([]rune(a)) <= width && len([]rune(b)) <= width {
				return []string{a, b}
			}
			break
		}
	}
	return bot.Pack(ws, " ", width)
}

// periodRe is a TAF validity period: DDHH/DDHH.
var periodRe = regexp.MustCompile(`^(\d{2})(\d{2})/(\d{2})(\d{2})$`)

// current drops change groups that no longer apply: TEMPO and PROB
// groups whose period is over, and FM groups replaced by a later FM that
// has started. BECMG groups stay: once their period ends, their
// conditions are the ones in force. The first group is always kept.
func current(groups []string, now time.Time) []string {
	out := groups[:1:1]
	for i, g := range groups[1:] {
		f := strings.Fields(g)
		if strings.HasPrefix(f[0], "FM") {
			if next := laterFM(groups[i+2:], now); !next.IsZero() && !now.Before(next) {
				continue
			}
		} else if f[0] != "BECMG" && len(f) > 1 {
			p := f[1]
			if len(f) > 2 && strings.HasPrefix(f[0], "PROB") && !periodRe.MatchString(p) {
				p = f[2] // PROB30 TEMPO DDHH/DDHH
			}
			if m := periodRe.FindStringSubmatch(p); m != nil {
				if end := dayHour(now, m[3], m[4]); !end.IsZero() && !now.Before(end) {
					continue
				}
			}
		}
		out = append(out, g)
	}
	return out
}

// laterFM is the start of the first FM group in gs, zero if none.
func laterFM(gs []string, now time.Time) time.Time {
	for _, g := range gs {
		if w := strings.Fields(g)[0]; len(w) == 8 && strings.HasPrefix(w, "FM") {
			return dayHourMin(now, w[2:4], w[4:6], w[6:8])
		}
	}
	return time.Time{}
}

func dayHour(now time.Time, dd, hh string) time.Time { return dayHourMin(now, dd, hh, "00") }

// dayHourMin places day DD, HH:MM in the month nearest to now (a TAF
// spans at most 30 hours, so it may cross a month end). HH may be 24.
func dayHourMin(now time.Time, dd, hh, mm string) time.Time {
	d, err1 := strconv.Atoi(dd)
	h, err2 := strconv.Atoi(hh)
	m, err3 := strconv.Atoi(mm)
	if err1 != nil || err2 != nil || err3 != nil || d < 1 || d > 31 || h > 24 || m > 59 {
		return time.Time{}
	}
	best := time.Time{}
	for _, off := range []int{-1, 0, 1} {
		first := time.Date(now.Year(), now.Month()+time.Month(off), 1, 0, 0, 0, 0, time.UTC)
		if d > first.AddDate(0, 1, -1).Day() {
			continue // no such day in that month
		}
		// time.Date turns hour 24 into 00 of the next day.
		t := time.Date(first.Year(), first.Month(), d, h, m, 0, 0, time.UTC)
		if best.IsZero() || abs(t.Sub(now)) < abs(best.Sub(now)) {
			best = t
		}
	}
	return best
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func lastWord(s string) string { return s[strings.LastIndexByte(s, ' ')+1:] }

func base(c *bot.Ctx, kind string) string {
	return c.Bot.Conf.String("metar.url", defaultURL) + "/" + kind
}

// byID returns the cleaned report of one station, "" if none.
func byID(c *bot.Ctx, kind, id string) (string, error) {
	var rs []report
	u := base(c, kind) + "?" + url.Values{"ids": {id}, "format": {"json"}}.Encode()
	if err := c.Bot.Web.GetJSON(c, u, 5*time.Minute, &rs); err != nil {
		return "", fmt.Errorf("%s: %w", kind, err)
	}
	if len(rs) == 0 || rs[0].text() == "" {
		return "", nil
	}
	return clean(rs[0].text()), nil
}

// nearest returns up to n stations with reports, closest first.
func nearest(c *bot.Ctx, kind string, lat, lon float64, n int) ([]report, error) {
	for _, span := range []float64{1, 3} {
		var rs []report
		bbox := fmt.Sprintf("%.2f,%.2f,%.2f,%.2f", lat-span, lon-span*1.5, lat+span, lon+span*1.5)
		u := base(c, kind) + "?" + url.Values{"bbox": {bbox}, "format": {"json"}}.Encode()
		if err := c.Bot.Web.GetJSON(c, u, 5*time.Minute, &rs); err != nil {
			return nil, fmt.Errorf("%s: %w", kind, err)
		}
		var ok []report
		for _, r := range rs {
			if r.text() != "" {
				ok = append(ok, r)
			}
		}
		if len(ok) == 0 {
			continue
		}
		sort.Slice(ok, func(i, j int) bool {
			return geo.Distance(lat, lon, ok[i].Lat, ok[i].Lon) < geo.Distance(lat, lon, ok[j].Lat, ok[j].Lon)
		})
		if len(ok) > n {
			ok = ok[:n]
		}
		return ok, nil
	}
	return nil, nil
}

// fallback: a bare 4-letter ICAO code returns its METAR, if one exists.
func fallback(c *bot.Ctx) ([]string, bool, error) {
	if len(c.Args) != 1 || !IsICAO(c.Args[0]) || !isLetters(c.Args[0]) {
		return nil, false, nil
	}
	r, err := byID(c, "metar", strings.ToUpper(c.Args[0]))
	if err != nil || r == "" {
		return nil, false, nil
	}
	return lines(r), true, nil
}

func isLetters(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

func clean(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "METAR ")
	s = strings.TrimPrefix(s, "SPECI ")
	return strings.Join(strings.Fields(s), " ")
}
