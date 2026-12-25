// Package quake reports recent earthquakes from USGS (keyless).
package quake

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/cstroie/aprs/internal/aprs"
	"github.com/cstroie/aprs/internal/bot"
	"github.com/cstroie/aprs/internal/geo"
)

func init() { bot.Register(quake{}) }

type quake struct{}

func (quake) Names() []string { return []string{"quake", "eq"} }
func (quake) Help() string {
	return "quake [loc/big] [topN]: recent M3+ quakes within 1000km, or M6+ worldwide"
}

func (quake) Run(c *bot.Ctx) ([]string, error) {
	n, args := bot.TopN(c.Args, 2)
	q := url.Values{
		"format":    {"geojson"},
		"orderby":   {"time"},
		"limit":     {fmt.Sprint(n)},
		"starttime": {time.Now().UTC().Add(-7 * 24 * time.Hour).Format("2006-01-02T15:04:05")},
	}
	big := len(args) == 1 && strings.EqualFold(args[0], "big")
	var lat, lon float64
	haveRef := false
	if big {
		q.Set("minmagnitude", "6")
		if me, err := c.Bot.Loc.Station(c, c.From); err == nil {
			lat, lon, haveRef = me.Lat, me.Lon, true
		}
	} else {
		p, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(args, " "))
		if err != nil {
			return nil, err
		}
		lat, lon, haveRef = p.Lat, p.Lon, true
		q.Set("minmagnitude", c.Bot.Conf.String("quake.minmag", "3"))
		q.Set("latitude", fmt.Sprintf("%.3f", lat))
		q.Set("longitude", fmt.Sprintf("%.3f", lon))
		q.Set("maxradiuskm", c.Bot.Conf.String("quake.radius_km", "1000"))
	}
	var r struct {
		Features []struct {
			Properties struct {
				Mag   float64 `json:"mag"`
				Place string  `json:"place"`
				Time  int64   `json:"time"`
			} `json:"properties"`
			Geometry struct {
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	u := c.Bot.Conf.String("quake.url", "https://earthquake.usgs.gov/fdsnws/event/1/query") + "?" + q.Encode()
	if err := c.Bot.Web.GetJSON(c, u, 5*time.Minute, &r); err != nil {
		return nil, fmt.Errorf("usgs: %w", err)
	}
	if len(r.Features) == 0 {
		if big {
			return []string{"No M6+ quakes in the last 7 days"}, nil
		}
		return []string{"No M3+ quakes within 1000km in the last 7 days"}, nil
	}
	var items []string
	for _, f := range r.Features {
		p := f.Properties
		s := fmt.Sprintf("M%.1f %s %s ago", p.Mag, aprs.ASCII(p.Place), ago(time.UnixMilli(p.Time)))
		if co := f.Geometry.Coordinates; len(co) >= 3 {
			s += fmt.Sprintf(" %.0fkm deep", co[2])
			if haveRef {
				d := geo.Distance(lat, lon, co[1], co[0])
				s += fmt.Sprintf(", %.0fkm %s", d, geo.Compass(geo.Bearing(lat, lon, co[1], co[0])))
			}
		}
		items = append(items, s)
	}
	return items, nil
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
