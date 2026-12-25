// Package cwop reports APRS/CWOP weather station data: a named station,
// or the one nearest to a location (findu.com search, aprs.fi data).
package cwop

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/locate"
)

func init() { bot.Register(cmd{}) }

type cmd struct{}

func (cmd) Names() []string { return []string{"cwop", "wxs"} }
func (cmd) Help() string {
	return "cwop [station/loc]: APRS/CWOP weather station report, nearest by default"
}

var callRe = regexp.MustCompile(`(?i)wx\.cgi\?call=([A-Z0-9-]{3,12})`)

func (cmd) Run(c *bot.Ctx) ([]string, error) {
	if key, _ := c.Bot.Loc.APRSfi(); key == "" {
		return nil, fmt.Errorf("cwop needs an aprs.fi key")
	}
	arg := strings.TrimSpace(c.Text)
	var station string
	var ref *locate.Pos
	if arg != "" && locate.LooksLikeCall(arg) {
		// A station id: try it directly.
		station = strings.ToUpper(arg)
	} else {
		p, err := c.Bot.Loc.Resolve(c, c.From, arg)
		if err != nil {
			return nil, err
		}
		ref = &p
		if station, err = nearest(c, p.Lat, p.Lon); err != nil {
			return nil, err
		}
		if station == "" {
			return []string{"No weather station found near " + p.Name}, nil
		}
	}
	w, err := report(c, station)
	if err != nil {
		return nil, err
	}
	if w == "" {
		return []string{"No weather data for " + station}, nil
	}
	if ref != nil {
		if sp, err := c.Bot.Loc.Station(c, station); err == nil {
			w += fmt.Sprintf(" (%.0fkm %s)", geo.Distance(ref.Lat, ref.Lon, sp.Lat, sp.Lon),
				geo.Compass(geo.Bearing(ref.Lat, ref.Lon, sp.Lat, sp.Lon)))
		}
	}
	return []string{w}, nil
}

func nearest(c *bot.Ctx, lat, lon float64) (string, error) {
	u := c.Bot.Conf.String("cwop.near_url", "http://www.findu.com/cgi-bin/wxnear.cgi") + "?" + url.Values{
		"lat": {fmt.Sprintf("%.4f", lat)}, "lon": {fmt.Sprintf("%.4f", lon)}, "noold": {"1"}, "limits": {"1"},
	}.Encode()
	body, err := c.Bot.Web.Get(c, u, 15*time.Minute)
	if err != nil {
		return "", fmt.Errorf("findu: %w", err)
	}
	if m := callRe.FindSubmatch(body); m != nil {
		return strings.ToUpper(string(m[1])), nil
	}
	return "", nil
}

func report(c *bot.Ctx, station string) (string, error) {
	key, base := c.Bot.Loc.APRSfi()
	u := base + "?" + url.Values{
		"name": {station}, "what": {"wx"}, "apikey": {key}, "format": {"json"},
	}.Encode()
	var r struct {
		Result      string `json:"result"`
		Description string `json:"description"`
		Entries     []struct {
			Name     string `json:"name"`
			Time     string `json:"time"`
			Temp     string `json:"temp"`
			Pressure string `json:"pressure"`
			Humidity string `json:"humidity"`
			WindDir  string `json:"wind_direction"`
			Wind     string `json:"wind_speed"`
			Gust     string `json:"wind_gust"`
			Rain1h   string `json:"rain_1h"`
			Rain24h  string `json:"rain_24h"`
		} `json:"entries"`
	}
	if err := c.Bot.Web.GetJSON(c, u, 5*time.Minute, &r); err != nil {
		return "", fmt.Errorf("aprs.fi: %w", err)
	}
	if r.Result != "ok" {
		return "", fmt.Errorf("aprs.fi: %s", r.Description)
	}
	if len(r.Entries) == 0 {
		return "", nil
	}
	e := r.Entries[0]
	f := func(s string) (float64, bool) {
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil
	}
	parts := []string{e.Name}
	if t, err := strconv.ParseInt(e.Time, 10, 64); err == nil {
		parts = append(parts, ago(time.Unix(t, 0))+":")
	}
	if v, ok := f(e.Temp); ok {
		if c.Imperial {
			parts = append(parts, fmt.Sprintf("%.0fF", v*9/5+32))
		} else {
			parts = append(parts, fmt.Sprintf("%.1fC", v))
		}
	}
	if v, ok := f(e.Humidity); ok {
		parts = append(parts, fmt.Sprintf("RH%.0f%%", v))
	}
	if v, ok := f(e.Wind); ok {
		dir := ""
		if d, ok := f(e.WindDir); ok && v > 0 {
			dir = geo.Compass(d) + " "
		}
		s := fmt.Sprintf("wind %s%.0f", dir, v*3.6)
		unit := "km/h"
		if c.Imperial {
			s, unit = fmt.Sprintf("wind %s%.0f", dir, v*2.23694), "mph"
		}
		if g, ok := f(e.Gust); ok && g > v+1 {
			if c.Imperial {
				s += fmt.Sprintf("g%.0f", g*2.23694)
			} else {
				s += fmt.Sprintf("g%.0f", g*3.6)
			}
		}
		parts = append(parts, s+unit)
	}
	if v, ok := f(e.Pressure); ok && v > 0 {
		parts = append(parts, fmt.Sprintf("%.0fhPa", v))
	}
	if v, ok := f(e.Rain24h); ok && v > 0 {
		parts = append(parts, fmt.Sprintf("rain24h %.1fmm", v))
	} else if v, ok := f(e.Rain1h); ok && v > 0 {
		parts = append(parts, fmt.Sprintf("rain1h %.1fmm", v))
	}
	if len(parts) <= 2 {
		return "", nil
	}
	return strings.Join(parts, " "), nil
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
