package space

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
)

func init() { bot.Register(sondeCmd{}) }

type telemetry struct {
	Serial   string  `json:"serial"`
	Type     string  `json:"type"`
	Time     string  `json:"datetime"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Alt      float64 `json:"alt"`
	VelV     float64 `json:"vel_v"`
	Freq     float64 `json:"frequency"`
	Uploader string  `json:"uploader_callsign"`
}

type prediction struct {
	Vehicle    string  `json:"vehicle"`
	Time       string  `json:"time"`
	Lat        float64 `json:"latitude"`
	Lon        float64 `json:"longitude"`
	Alt        float64 `json:"altitude"`
	Descending bool    `json:"descending"`
	Landed     bool    `json:"landed"`
	Data       string  `json:"data"` // JSON: [{time,lat,lon,alt}]
}

type sondeCmd struct{}

func (sondeCmd) Names() []string { return []string{"sonde", "radiosonde"} }
func (sondeCmd) Help() string {
	return "sonde [serial] [loc]: nearest flying radiosonde or one by serial"
}

func (sondeCmd) Run(c *bot.Ctx) ([]string, error) {
	base := strings.TrimRight(c.Bot.Conf.String("sonde.url", "https://api.v2.sondehub.org"), "/")
	var serial string
	args := c.Args
	if len(args) > 0 && len(args[0]) >= 6 && strings.IndexFunc(args[0], func(r rune) bool { return r >= '0' && r <= '9' }) >= 0 &&
		!geo.IsGrid(args[0]) {
		serial, args = strings.ToUpper(args[0]), args[1:]
	}
	me, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(args, " "))
	if err != nil {
		return nil, err
	}
	var tel *telemetry
	if serial == "" {
		q := url.Values{"lat": {fmt.Sprintf("%.4f", me.Lat)}, "lon": {fmt.Sprintf("%.4f", me.Lon)},
			"distance": {fmt.Sprint(c.Bot.Conf.Int("sonde.radius_km", 300) * 1000)}, "last": {"3600"}}
		var m map[string]telemetry
		if err := c.Bot.Web.GetJSON(c, base+"/sondes?"+q.Encode(), time.Minute, &m); err != nil {
			return nil, fmt.Errorf("sondehub: %w", err)
		}
		var l []telemetry
		for k, t := range m {
			if t.Serial == "" {
				t.Serial = k
			}
			l = append(l, t)
		}
		if len(l) == 0 {
			return []string{fmt.Sprintf("No radiosonde heard within %dkm in the last hour", c.Bot.Conf.Int("sonde.radius_km", 300))}, nil
		}
		sort.Slice(l, func(i, j int) bool {
			return geo.Distance(me.Lat, me.Lon, l[i].Lat, l[i].Lon) < geo.Distance(me.Lat, me.Lon, l[j].Lat, l[j].Lon)
		})
		tel, serial = &l[0], l[0].Serial
	} else {
		// By serial: the latest frame of every sonde heard in the last 3 h
		// (a few hundred worldwide, small).
		var m map[string]telemetry
		if err := c.Bot.Web.GetJSON(c, base+"/sondes?last=10800", time.Minute, &m); err != nil {
			return nil, fmt.Errorf("sondehub: %w", err)
		}
		for k, t := range m {
			if strings.EqualFold(k, serial) {
				t := t
				if t.Serial == "" {
					t.Serial = k
				}
				tel = &t
			}
		}
	}
	// Landing forecast: SondeHub limits predictor access for third-party
	// apps (HTTP 403), so it is opt-in and never fails the reply.
	var pr *prediction
	if c.Bot.Conf.Bool("sonde.predictions", false) {
		var preds []prediction
		if err := c.Bot.Web.GetJSON(c, base+"/predictions?"+url.Values{"vehicles": {serial}}.Encode(), time.Minute, &preds); err != nil {
			c.Bot.Log.Warn("sonde prediction", "serial", serial, "err", err)
		}
		for i := range preds {
			if strings.EqualFold(preds[i].Vehicle, serial) {
				pr = &preds[i]
			}
		}
	}
	if tel == nil && pr == nil {
		return []string{"No recent data for sonde " + serial}, nil
	}
	// Current state: telemetry if we have it, else the prediction's start.
	lat, lon, alt, vv, when := 0.0, 0.0, 0.0, math.NaN(), time.Time{}
	if tel != nil {
		lat, lon, alt, vv = tel.Lat, tel.Lon, tel.Alt, tel.VelV
		when, _ = time.Parse(time.RFC3339, tel.Time)
	} else {
		lat, lon, alt = pr.Lat, pr.Lon, pr.Alt
		when, _ = time.Parse(time.RFC3339, pr.Time)
	}
	s := fmt.Sprintf("%s %.0fm", serial, alt)
	if !math.IsNaN(vv) {
		s += fmt.Sprintf(" %+.0fm/s", vv)
	}
	if tel != nil && tel.Freq > 0 {
		s += fmt.Sprintf(" %.2fMHz", tel.Freq)
	}
	s += fmt.Sprintf(" %s %.0fkm %s", geo.ToGrid(lat, lon, 6), geo.Distance(me.Lat, me.Lon, lat, lon),
		geo.Compass(geo.Bearing(me.Lat, me.Lon, lat, lon)))
	if !when.IsZero() {
		s += fmt.Sprintf(" %dm ago", int(time.Since(when).Minutes()))
	}
	out := []string{s}
	if pr != nil && !pr.Landed {
		var traj []struct {
			Time int64   `json:"time"`
			Lat  float64 `json:"lat"`
			Lon  float64 `json:"lon"`
			Alt  float64 `json:"alt"`
		}
		if json.Unmarshal([]byte(pr.Data), &traj) == nil && len(traj) > 0 {
			l := traj[len(traj)-1]
			out = append(out, fmt.Sprintf("Landing %s %s %.0fkm %s", time.Unix(l.Time, 0).UTC().Format("15:04Z"),
				geo.ToGrid(l.Lat, l.Lon, 6), geo.Distance(me.Lat, me.Lon, l.Lat, l.Lon),
				geo.Compass(geo.Bearing(me.Lat, me.Lon, l.Lat, l.Lon))))
		}
	}
	return out, nil
}
