// Package wx provides weather commands via Open-Meteo (keyless).
package wx

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/locate"
	"github.com/cstroie/omni/internal/when"
)

func init() {
	bot.RegisterFallback(bot.Fallback{Name: "wx", Run: fallback})
	bot.Register(current{})
	bot.Register(forecast{})
	bot.Register(oneDay{0})
	bot.Register(oneDay{1})
}

const defaultURL = "https://api.open-meteo.com/v1/forecast"

// WMO weather interpretation codes, short.
var wmo = map[int]string{
	0: "Clear", 1: "Mostly clear", 2: "Partly cloudy", 3: "Overcast",
	45: "Fog", 48: "Rime fog",
	51: "Lt drizzle", 53: "Drizzle", 55: "Hvy drizzle", 56: "Frz drizzle", 57: "Frz drizzle",
	61: "Lt rain", 63: "Rain", 65: "Hvy rain", 66: "Frz rain", 67: "Hvy frz rain",
	71: "Lt snow", 73: "Snow", 75: "Hvy snow", 77: "Snow grains",
	80: "Lt showers", 81: "Showers", 82: "Hvy showers", 85: "Snow showers", 86: "Hvy snow showers",
	95: "T-storm", 96: "T-storm hail", 99: "Hvy T-storm hail",
}

// Code returns the WMO code description.
func Code(c int) string {
	if s, ok := wmo[c]; ok {
		return s
	}
	return fmt.Sprintf("wx%d", c)
}

type units struct {
	imperial bool
	t, w, p  string
}

func getUnits(c *bot.Ctx) units {
	if c.Imperial {
		return units{true, "F", "mph", "in"}
	}
	return units{false, "C", "km/h", "mm"}
}

func query(c *bot.Ctx, lat, lon float64, u units, extra url.Values) string {
	q := url.Values{
		"latitude":  {fmt.Sprintf("%.4f", lat)},
		"longitude": {fmt.Sprintf("%.4f", lon)},
		"timezone":  {"GMT"},
	}
	if u.imperial {
		q.Set("temperature_unit", "fahrenheit")
		q.Set("wind_speed_unit", "mph")
		q.Set("precipitation_unit", "inch")
	}
	for k, v := range extra {
		q[k] = v
	}
	return c.Bot.Conf.String("wx.url", defaultURL) + "?" + q.Encode()
}

func r0(f float64) int { return int(math.Round(f)) }

type current struct{}

func (current) Names() []string { return []string{"wx", "weather"} }
func (current) Help() string {
	return "wx [loc] [today/tomorrow/tonight/mon..sun/1d..7d]: weather now or for a day"
}
func (current) Run(c *bot.Ctx) ([]string, error) {
	w, rest := when.Extract(c.Args, time.Now())
	if w.Set {
		return forDay(c, strings.Join(rest, " "), w)
	}
	return now(c, c.Text)
}

func now(c *bot.Ctx, loc string) ([]string, error) {
	p, err := c.Bot.Loc.Resolve(c, c.From, loc)
	if err != nil {
		return nil, err
	}
	u := getUnits(c)
	var r struct {
		Current struct {
			Temp     float64 `json:"temperature_2m"`
			Feels    float64 `json:"apparent_temperature"`
			RH       float64 `json:"relative_humidity_2m"`
			Code     int     `json:"weather_code"`
			Wind     float64 `json:"wind_speed_10m"`
			WindDir  float64 `json:"wind_direction_10m"`
			Gust     float64 `json:"wind_gusts_10m"`
			Pressure float64 `json:"pressure_msl"`
			Precip   float64 `json:"precipitation"`
		} `json:"current"`
	}
	url := query(c, p.Lat, p.Lon, u, url.Values{"current": {
		"temperature_2m,apparent_temperature,relative_humidity_2m,weather_code," +
			"wind_speed_10m,wind_direction_10m,wind_gusts_10m,pressure_msl,precipitation"}})
	if err := c.Bot.Web.GetJSON(c, url, 10*time.Minute, &r); err != nil {
		return nil, fmt.Errorf("weather: %w", err)
	}
	w := r.Current
	// Whole items, so a long place name moves wind or pressure to the
	// next message instead of splitting a value.
	wind := fmt.Sprintf("wind %s %d", geo.Compass(w.WindDir), r0(w.Wind))
	if w.Gust > w.Wind+5 {
		wind += fmt.Sprintf("g%d", r0(w.Gust))
	}
	items := []string{
		fmt.Sprintf("%s: %s %d%s feels %d", p.Label(), Code(w.Code), r0(w.Temp), u.t, r0(w.Feels)),
		fmt.Sprintf("RH%d%%", r0(w.RH)), wind + u.w, fmt.Sprintf("%dhPa", r0(w.Pressure)),
	}
	if p := fmt.Sprintf("%.1f", w.Precip); w.Precip > 0 && p != "0.0" {
		items = append(items, "pcp "+p+u.p)
	}
	return bot.Pack(items, " ", 67), nil
}

type forecast struct{}

func (forecast) Names() []string { return []string{"wxf", "forecast", "fc"} }
func (forecast) Help() string    { return "wxf [loc]: 3-day forecast" }
func (forecast) Run(c *bot.Ctx) ([]string, error) {
	p, days, err := daily(c, c.Text, 3)
	if err != nil {
		return nil, err
	}
	return []string{p.Name + ": " + strings.Join(days, "; ")}, nil
}

type oneDay struct{ i int }

func (d oneDay) Names() []string {
	if d.i == 0 {
		return []string{"today"}
	}
	return []string{"tomorrow", "tmrw"}
}
func (d oneDay) Help() string { return d.Names()[0] + " [loc]: forecast for " + d.Names()[0] }
func (d oneDay) Run(c *bot.Ctx) ([]string, error) {
	return forDay(c, c.Text, when.When{Days: d.i, Set: true})
}

// forDay returns the forecast for one day, or the night for "tonight".
func forDay(c *bot.Ctx, loc string, w when.When) ([]string, error) {
	if w.Night {
		return tonight(c, loc)
	}
	p, days, err := daily(c, loc, w.Days+1)
	if err != nil {
		return nil, err
	}
	if w.Days >= len(days) {
		return nil, fmt.Errorf("forecast: no data for that day")
	}
	return []string{p.Name + ": " + days[w.Days]}, nil
}

// daily fetches n days (local calendar days at the location) and formats
// one entry per day.
func daily(c *bot.Ctx, loc string, n int) (locate.Pos, []string, error) {
	p, err := c.Bot.Loc.Resolve(c, c.From, loc)
	if err != nil {
		return p, nil, err
	}
	u := getUnits(c)
	var r struct {
		Daily struct {
			Time []string  `json:"time"`
			Code []int     `json:"weather_code"`
			Max  []float64 `json:"temperature_2m_max"`
			Min  []float64 `json:"temperature_2m_min"`
			Pcp  []float64 `json:"precipitation_sum"`
			Prob []float64 `json:"precipitation_probability_max"`
			Wind []float64 `json:"wind_speed_10m_max"`
		} `json:"daily"`
	}
	url := query(c, p.Lat, p.Lon, u, url.Values{
		"daily": {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum," +
			"precipitation_probability_max,wind_speed_10m_max"},
		"forecast_days": {"8"},
		"timezone":      {"auto"},
	})
	if err := c.Bot.Web.GetJSON(c, url, 30*time.Minute, &r); err != nil {
		return p, nil, fmt.Errorf("forecast: %w", err)
	}
	d := r.Daily
	m := len(d.Time)
	if m == 0 || len(d.Code) < m || len(d.Max) < m || len(d.Min) < m || len(d.Pcp) < m || len(d.Wind) < m {
		return p, nil, fmt.Errorf("forecast: incomplete data")
	}
	if n > m {
		n = m
	}
	var out []string
	for i := 0; i < n; i++ {
		day := d.Time[i]
		if t, err := time.Parse("2006-01-02", day); err == nil {
			day = t.Format("Mon")
		}
		s := fmt.Sprintf("%s %s %d/%d%s", day, Code(d.Code[i]), r0(d.Min[i]), r0(d.Max[i]), u.t)
		if d.Pcp[i] > 0 {
			s += fmt.Sprintf(" pcp%.1f%s", d.Pcp[i], u.p)
			if i < len(d.Prob) {
				s += fmt.Sprintf(" %d%%", r0(d.Prob[i]))
			}
		}
		s += fmt.Sprintf(" wind%d", r0(d.Wind[i]))
		out = append(out, s)
	}
	return p, out, nil
}

// tonight summarises 18:00 to 06:00 local time from hourly data.
func tonight(c *bot.Ctx, loc string) ([]string, error) {
	p, err := c.Bot.Loc.Resolve(c, c.From, loc)
	if err != nil {
		return nil, err
	}
	u := getUnits(c)
	var r struct {
		Hourly struct {
			Time []string  `json:"time"`
			Temp []float64 `json:"temperature_2m"`
			Code []int     `json:"weather_code"`
			Prob []float64 `json:"precipitation_probability"`
			Pcp  []float64 `json:"precipitation"`
			Wind []float64 `json:"wind_speed_10m"`
		} `json:"hourly"`
	}
	url := query(c, p.Lat, p.Lon, u, url.Values{
		"hourly":        {"temperature_2m,weather_code,precipitation_probability,precipitation,wind_speed_10m"},
		"forecast_days": {"2"},
		"timezone":      {"auto"},
	})
	if err := c.Bot.Web.GetJSON(c, url, 30*time.Minute, &r); err != nil {
		return nil, fmt.Errorf("forecast: %w", err)
	}
	h := r.Hourly
	n := len(h.Time)
	if n < 30 || len(h.Temp) < n || len(h.Code) < n || len(h.Prob) < n || len(h.Pcp) < n || len(h.Wind) < n {
		return nil, fmt.Errorf("forecast: incomplete data")
	}
	// Hours 18..29 of the first local day = 18:00 today to 05:00 tomorrow.
	lo, hi, prob, pcp, wind, code := math.Inf(1), math.Inf(-1), 0.0, 0.0, 0.0, 0
	for i := 18; i < 30; i++ {
		lo, hi = math.Min(lo, h.Temp[i]), math.Max(hi, h.Temp[i])
		prob, wind = math.Max(prob, h.Prob[i]), math.Max(wind, h.Wind[i])
		pcp += h.Pcp[i]
		if h.Code[i] > code {
			code = h.Code[i]
		}
	}
	s := fmt.Sprintf("%s tonight: %s %d..%d%s", p.Name, Code(code), r0(lo), r0(hi), u.t)
	if pcp > 0 {
		s += fmt.Sprintf(" pcp%.1f%s %d%%", pcp, u.p, r0(prob))
	}
	s += fmt.Sprintf(" wind%d%s", r0(wind), u.w)
	return []string{s}, nil
}

// fallback answers non-command text that is a location and/or a date:
// "KN25", "45.6,25.6", "paris fr", "paris, fr", "friday", "kn25 tomorrow".
func fallback(c *bot.Ctx) ([]string, bool, error) {
	w, rest := when.Extract(c.Args, time.Now())
	loc := strings.Join(rest, " ")
	if loc == "" {
		if !w.Set {
			return nil, false, nil
		}
		lines, err := forDay(c, "", w)
		return lines, true, err
	}
	if !looksLikeLocation(loc) {
		return nil, false, nil
	}
	loc = strings.NewReplacer(",", " ", ";", " ").Replace(loc)
	if _, err := c.Bot.Loc.Resolve(c, c.From, loc); err != nil {
		return nil, false, nil // not a place: let "unknown command" answer
	}
	if w.Set {
		lines, err := forDay(c, loc, w)
		return lines, true, err
	}
	lines, err := now(c, loc)
	return lines, true, err
}

// looksLikeLocation accepts grids, coordinates and "place cc" or
// "place, cc" (2-letter country code), but not single plain words, to
// avoid geocoding typos.
func looksLikeLocation(s string) bool {
	if geo.IsGrid(s) {
		return true
	}
	if strings.ContainsAny(s, ",;") {
		return true
	}
	f := strings.Fields(s)
	if len(f) >= 2 && len(f[len(f)-1]) == 2 && isAlpha(f[len(f)-1]) {
		return true
	}
	if len(f) == 2 || len(f) == 1 {
		// coordinates "45.6 25.6" or "45.6,25.6"
		allNum := true
		for _, x := range f {
			if _, err := strconv.ParseFloat(strings.Trim(x, ","), 64); err != nil {
				allNum = false
			}
		}
		return allNum && len(f) == 2
	}
	return false
}

func isAlpha(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}
