// Package where provides location commands: where, dist, grid, sun, moon.
package where

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/locate"
	"github.com/cstroie/omni/internal/when"
)

func init() {
	bot.Register(where{})
	bot.Register(dist{})
	bot.Register(grid{})
	bot.Register(sun{})
	bot.Register(moon{})
	bot.Register(track{})
	bot.Register(riseset{})
}

// Ago formats an age: "45s", "12m", "3h", "5d".
func Ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// Km formats a distance.
func Km(d float64) string {
	if d < 10 {
		return fmt.Sprintf("%.1fkm", d)
	}
	return fmt.Sprintf("%.0fkm", d)
}

// Rel describes p relative to the sender's position, if known:
// " 12km NE of you".
func Rel(c *bot.Ctx, p locate.Pos) string {
	me, err := c.Bot.Loc.Station(c, c.From)
	if err != nil || me.Name == p.Name {
		return ""
	}
	d := geo.Distance(me.Lat, me.Lon, p.Lat, p.Lon)
	if d < 0.05 {
		return " here"
	}
	return fmt.Sprintf(" %s %s of you", Km(d), geo.Compass(geo.Bearing(me.Lat, me.Lon, p.Lat, p.Lon)))
}

// Label names a position, adding its grid unless it is a grid.
func Label(p locate.Pos) string {
	if p.Source == "grid" {
		return p.Name
	}
	return p.Name + " " + p.Grid()
}

type where struct{}

func (where) Names() []string { return []string{"where", "whereis", "whereami", "pos", "wh"} }
func (where) Help() string    { return "where [call]: last position of a station (default you)" }
func (where) Run(c *bot.Ctx) ([]string, error) {
	call := c.From
	if len(c.Args) > 0 {
		call = strings.ToUpper(c.Args[0])
	}
	p, err := c.Bot.Loc.Station(c, call)
	if err != nil {
		if err == locate.ErrUnknown {
			return []string{"No position for " + call}, nil
		}
		return nil, err
	}
	s := fmt.Sprintf("%s %s %.4f,%.4f %s ago", p.Name, p.Grid(), p.Lat, p.Lon, Ago(time.Since(p.Time)))
	if p.Speed > 1 {
		s += fmt.Sprintf(" %.0fkm/h %d", p.Speed, p.Course)
	}
	s += Rel(c, p)
	if p.Comment != "" {
		s += " " + p.Comment
	}
	return []string{s}, nil
}

type dist struct{}

func (dist) Names() []string { return []string{"dist", "distance", "bearing", "qrb"} }
func (dist) Help() string    { return "dist <call/grid/place> [from <loc>]: distance+bearing" }
func (dist) Run(c *bot.Ctx) ([]string, error) {
	to, from, _ := strings.Cut(c.Text, " from ")
	if strings.TrimSpace(to) == "" {
		return []string{"usage: dist <call|grid|place> [from <loc>]"}, nil
	}
	a, err := c.Bot.Loc.Resolve(c, c.From, from)
	if err != nil {
		return nil, err
	}
	b, err := c.Bot.Loc.Resolve(c, c.From, to)
	if err != nil {
		return nil, err
	}
	d := geo.Distance(a.Lat, a.Lon, b.Lat, b.Lon)
	brg := geo.Bearing(a.Lat, a.Lon, b.Lat, b.Lon)
	// The places, then the numbers: long names push the numbers whole to
	// the next message.
	return bot.Pack([]string{fmt.Sprintf("%s > %s:", Label(a), Label(b)),
		fmt.Sprintf("%s %.0fdeg %s, %.0fmi", Km(d), brg, geo.Compass(brg), d/1.609344)}, " ", 67), nil
}

type grid struct{}

func (grid) Names() []string { return []string{"grid", "qth", "loc"} }
func (grid) Help() string    { return "grid [call/grid/place/lat,lon]: Maidenhead locator" }
func (grid) Run(c *bot.Ctx) ([]string, error) {
	p, err := c.Bot.Loc.Resolve(c, c.From, c.Text)
	if err != nil {
		return nil, err
	}
	return []string{fmt.Sprintf("%s: %s %.4f,%.4f%s", p.Name, geo.ToGrid(p.Lat, p.Lon, 8), p.Lat, p.Lon, Rel(c, p))}, nil
}

type sun struct{}

func (sun) Names() []string { return []string{"sun", "sunrise", "sunset"} }
func (sun) Help() string    { return "sun [loc] [day]: sunrise/sunset UTC" }
func (sun) Run(c *bot.Ctx) ([]string, error) {
	w, rest := when.Extract(c.Args, time.Now())
	p, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(rest, " "))
	if err != nil {
		return nil, err
	}
	now := w.Date(time.Now()).Add(12 * time.Hour)
	rise, set, noon, kind := geo.Sun(now, p.Lat, p.Lon)
	g := p.Grid()
	if p.Source == "grid" {
		g = p.Name
	}
	head := fmt.Sprintf("Sun %s %s: ", g, now.Format("Jan02"))
	switch kind {
	case geo.SunAlwaysUp:
		return []string{head + "midnight sun, noon " + noon.Format("15:04Z")}, nil
	case geo.SunAlwaysDown:
		return []string{head + "polar night, noon " + noon.Format("15:04Z")}, nil
	}
	day := set.Sub(rise).Round(time.Minute)
	return []string{fmt.Sprintf("%srise %s set %s noon %s day %dh%02dm", head,
		rise.Format("15:04Z"), set.Format("15:04Z"), noon.Format("15:04Z"),
		int(day.Hours()), int(day.Minutes())%60)}, nil
}

type moon struct{}

func (moon) Names() []string { return []string{"moon", "moonphase"} }
func (moon) Help() string    { return "moon [day]: phase, illumination, next full/new" }
func (moon) Run(c *bot.Ctx) ([]string, error) {
	now := time.Now().UTC()
	if w, _ := when.Extract(c.Args, now); w.Set && w.Days > 0 {
		now = w.Date(now).Add(12 * time.Hour)
	}
	full := geo.NextMoonPhase(now, 180)
	nw := geo.NextMoonPhase(now, 0)
	return []string{fmt.Sprintf("Moon: %s %d%% age %.1fd. Full %s New %s",
		geo.MoonPhaseName(now), int(math.Round(geo.MoonIllumination(now)*100)), geo.MoonAge(now),
		full.Format("Jan02"), nw.Format("Jan02"))}, nil
}

type track struct{}

func (track) Names() []string { return []string{"track", "trk"} }
func (track) Help() string    { return "track [call]: speed, course, altitude of a station" }
func (track) Run(c *bot.Ctx) ([]string, error) {
	call := c.From
	if len(c.Args) > 0 {
		call = strings.ToUpper(c.Args[0])
	}
	p, err := c.Bot.Loc.Station(c, call)
	if err != nil {
		if err == locate.ErrUnknown {
			return []string{"No position for " + call}, nil
		}
		return nil, err
	}
	s := fmt.Sprintf("Track %s %s:", p.Name, p.Grid())
	switch {
	case p.Speed > 1 && c.Imperial:
		s += fmt.Sprintf(" %.0fmph crs %d", p.Speed/1.609344, p.Course)
	case p.Speed > 1:
		s += fmt.Sprintf(" %.0fkm/h crs %d", p.Speed, p.Course)
	default:
		s += " stationary"
	}
	if p.HasAlt {
		if c.Imperial {
			s += fmt.Sprintf(" alt %.0fft", p.Alt/0.3048)
		} else {
			s += fmt.Sprintf(" alt %.0fm", p.Alt)
		}
	}
	return []string{s + " " + Ago(time.Since(p.Time)) + " ago"}, nil
}

type riseset struct{}

func (riseset) Names() []string { return []string{"riseset", "rs", "moonrise", "moonset"} }
func (riseset) Help() string    { return "riseset [loc] [day]: sun and moon rise/set UTC" }
func (riseset) Run(c *bot.Ctx) ([]string, error) {
	w, rest := when.Extract(c.Args, time.Now())
	p, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(rest, " "))
	if err != nil {
		return nil, err
	}
	g := p.Grid()
	if p.Source == "grid" {
		g = p.Name
	}
	now := w.Date(time.Now()).Add(12 * time.Hour)
	hm := func(t time.Time) string {
		if t.IsZero() {
			return "--:--"
		}
		return t.Format("15:04")
	}
	sr, ss, _, kind := geo.Sun(now, p.Lat, p.Lon)
	sun := hm(sr) + "-" + hm(ss)
	switch kind {
	case geo.SunAlwaysUp:
		sun = "up all day"
	case geo.SunAlwaysDown:
		sun = "down all day"
	}
	mr, ms := geo.MoonRiseSet(now, p.Lat, p.Lon)
	// Sun and moon each stay whole in one message.
	return bot.Pack([]string{fmt.Sprintf("RiseSet %s %s UTC: sun %s", g, now.Format("Jan02"), sun),
		fmt.Sprintf("moon rise %s set %s, %s %d%%", hm(mr), hm(ms), geo.MoonPhaseName(now),
			int(math.Round(geo.MoonIllumination(now)*100)))}, " ", 67), nil
}
