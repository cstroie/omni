// Package metar provides METAR and TAF from aviationweather.gov (keyless).
package metar

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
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
func lines(report string) []string {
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
	return bot.Pack(groups, " ", 67)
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
	return []string{r}, true, nil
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
