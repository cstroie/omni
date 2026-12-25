// Package wx provides weather commands via Open-Meteo (keyless).
package wx

import (
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/cstroie/aprs/internal/bot"
	"github.com/cstroie/aprs/internal/geo"
)

func init() {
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
func (current) Help() string    { return "wx [call/grid/place]: current weather (default your position)" }
func (current) Run(c *bot.Ctx) ([]string, error) {
	p, err := c.Bot.Loc.Resolve(c, c.From, c.Text)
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
	s := fmt.Sprintf("%s %s: %s %d%s feels %d RH%d%% wind %s %d", p.Name, p.Grid(), Code(w.Code),
		r0(w.Temp), u.t, r0(w.Feels), r0(w.RH), geo.Compass(w.WindDir), r0(w.Wind))
	if w.Gust > w.Wind+5 {
		s += fmt.Sprintf("g%d", r0(w.Gust))
	}
	s += fmt.Sprintf("%s %dhPa", u.w, r0(w.Pressure))
	if w.Precip > 0 {
		s += fmt.Sprintf(" pcp %.1f%s", w.Precip, u.p)
	}
	return []string{s}, nil
}

type forecast struct{}

func (forecast) Names() []string { return []string{"wxf", "forecast", "fc"} }
func (forecast) Help() string    { return "wxf [call/grid/place]: 3-day forecast" }
func (forecast) Run(c *bot.Ctx) ([]string, error) {
	name, days, err := daily(c)
	if err != nil {
		return nil, err
	}
	return []string{name + ": " + strings.Join(days, "; ")}, nil
}

type oneDay struct{ i int }

func (d oneDay) Names() []string {
	if d.i == 0 {
		return []string{"today"}
	}
	return []string{"tomorrow", "tmrw"}
}
func (d oneDay) Help() string {
	return d.Names()[0] + " [call/grid/place]: forecast for " + d.Names()[0]
}
func (d oneDay) Run(c *bot.Ctx) ([]string, error) {
	name, days, err := daily(c)
	if err != nil {
		return nil, err
	}
	if d.i >= len(days) {
		return nil, fmt.Errorf("forecast: no data")
	}
	return []string{name + ": " + days[d.i]}, nil
}

// daily fetches a 3-day forecast and formats one entry per day.
func daily(c *bot.Ctx) (string, []string, error) {
	p, err := c.Bot.Loc.Resolve(c, c.From, c.Text)
	if err != nil {
		return "", nil, err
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
		"forecast_days": {"3"},
	})
	if err := c.Bot.Web.GetJSON(c, url, 30*time.Minute, &r); err != nil {
		return "", nil, fmt.Errorf("forecast: %w", err)
	}
	d := r.Daily
	n := len(d.Time)
	if n == 0 || len(d.Code) < n || len(d.Max) < n || len(d.Min) < n || len(d.Pcp) < n || len(d.Wind) < n {
		return "", nil, fmt.Errorf("forecast: incomplete data")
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
	return p.Name, out, nil
}
