// Package metar provides METAR and TAF from aviationweather.gov (keyless).
package metar

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/cstroie/aprs/internal/bot"
	"github.com/cstroie/aprs/internal/geo"
)

func init() {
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
		return "taf [ICAO|call|grid|place]: TAF of airport or nearest one"
	}
	return "metar [ICAO|call|grid|place]: METAR of airport or nearest one"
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
	kind := "metar"
	if m.taf {
		kind = "taf"
	}
	base := c.Bot.Conf.String("metar.url", defaultURL) + "/" + kind
	if len(c.Args) == 1 && IsICAO(c.Args[0]) {
		var rs []report
		u := base + "?" + url.Values{"ids": {strings.ToUpper(c.Args[0])}, "format": {"json"}}.Encode()
		if err := c.Bot.Web.GetJSON(c, u, 5*time.Minute, &rs); err != nil {
			return nil, fmt.Errorf("%s: %w", kind, err)
		}
		if len(rs) == 0 || rs[0].text() == "" {
			return []string{"No " + strings.ToUpper(kind) + " for " + strings.ToUpper(c.Args[0])}, nil
		}
		return []string{clean(rs[0].text())}, nil
	}
	p, err := c.Bot.Loc.Resolve(c, c.From, c.Text)
	if err != nil {
		return nil, err
	}
	for _, span := range []float64{1, 3} {
		var rs []report
		bbox := fmt.Sprintf("%.2f,%.2f,%.2f,%.2f", p.Lat-span, p.Lon-span*1.5, p.Lat+span, p.Lon+span*1.5)
		u := base + "?" + url.Values{"bbox": {bbox}, "format": {"json"}}.Encode()
		if err := c.Bot.Web.GetJSON(c, u, 5*time.Minute, &rs); err != nil {
			return nil, fmt.Errorf("%s: %w", kind, err)
		}
		best, bd := -1, 0.0
		for i, r := range rs {
			if r.text() == "" {
				continue
			}
			if d := geo.Distance(p.Lat, p.Lon, r.Lat, r.Lon); best < 0 || d < bd {
				best, bd = i, d
			}
		}
		if best >= 0 {
			r := rs[best]
			brg := geo.Compass(geo.Bearing(p.Lat, p.Lon, r.Lat, r.Lon))
			return []string{fmt.Sprintf("%.0fkm %s: %s", bd, brg, clean(r.text()))}, nil
		}
	}
	return []string{"No " + strings.ToUpper(kind) + " station near " + p.Name}, nil
}

func clean(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "METAR ")
	s = strings.TrimPrefix(s, "SPECI ")
	return strings.Join(strings.Fields(s), " ")
}
