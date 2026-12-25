// Package spots provides activity spots: pota, sota (spots, alerts,
// references) and dx (DX cluster via DXSummit).
package spots

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/ham"
	"github.com/cstroie/omni/internal/locate"
)

func init() {
	bot.Register(pota{})
	bot.Register(sota{})
	bot.Register(dx{})
}

// Spot is a normalised activity spot.
type Spot struct {
	Call, Ref, Mode, Spotter string
	KHz                      float64
	Time                     time.Time
	Lat, Lon                 float64
	HasPos                   bool
}

// filter is parsed from arguments: band, mode, call, near, topN.
type filter struct {
	n          int
	band, mode string
	call       string
	near       bool
	rest       []string
}

func parseFilter(args []string) filter {
	n, args := bot.TopN(args, 5)
	f := filter{n: n}
	for _, a := range args {
		switch {
		case strings.EqualFold(a, "near"):
			f.near = true
		case ham.ParseMode(a) != "":
			f.mode = ham.ParseMode(a)
		case ham.ParseBand(a) != "" && (strings.HasSuffix(strings.ToLower(a), "m") || len(a) <= 3):
			f.band = ham.ParseBand(a)
		case locate.LooksLikeCall(a):
			f.call = aprs.BaseCall(a)
		default:
			f.rest = append(f.rest, a)
		}
	}
	return f
}

func (f filter) apply(c *bot.Ctx, spots []Spot) ([]Spot, error) {
	var out []Spot
	for _, s := range spots {
		if f.band != "" && ham.Band(s.KHz) != f.band {
			continue
		}
		if f.mode != "" && !ham.ModeMatch(s.Mode, f.mode) {
			continue
		}
		if f.call != "" && aprs.BaseCall(s.Call) != f.call {
			continue
		}
		out = append(out, s)
	}
	if f.near {
		me, err := c.Bot.Loc.Resolve(c, c.From, "")
		if err != nil {
			return nil, err
		}
		var withPos []Spot
		for _, s := range out {
			if s.HasPos {
				withPos = append(withPos, s)
			}
		}
		sort.SliceStable(withPos, func(i, j int) bool {
			return geo.Distance(me.Lat, me.Lon, withPos[i].Lat, withPos[i].Lon) <
				geo.Distance(me.Lat, me.Lon, withPos[j].Lat, withPos[j].Lon)
		})
		out = withPos
	} else {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	}
	if len(out) > f.n {
		out = out[:f.n]
	}
	return out, nil
}

func freq(khz float64) string {
	if khz >= 1e5 {
		return strconv.FormatFloat(khz/1000, 'f', -1, 64)
	}
	return strconv.FormatFloat(khz, 'f', -1, 64)
}

func age(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
}

func parseTime(s string) time.Time {
	s = strings.TrimSuffix(strings.TrimSpace(s), "Z")
	for _, l := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04"} {
		if t, err := time.Parse(l, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func format(spots []Spot, title string, withPos bool, c *bot.Ctx) []string {
	if len(spots) == 0 {
		return []string{"No " + title + " spots match"}
	}
	var me locate.Pos
	var meOK bool
	if withPos {
		if p, err := c.Bot.Loc.Resolve(c, c.From, ""); err == nil {
			me, meOK = p, true
		}
	}
	items := make([]string, 0, len(spots))
	for _, s := range spots {
		it := strings.TrimSpace(fmt.Sprintf("%s %s %s %s", s.Call, s.Ref, freq(s.KHz), s.Mode))
		if meOK && s.HasPos {
			it += fmt.Sprintf(" %.0fkm", geo.Distance(me.Lat, me.Lon, s.Lat, s.Lon))
		}
		if a := age(s.Time); a != "" {
			it += " " + a
		}
		items = append(items, it)
	}
	return bot.Pack(items, "; ", 67)
}

// --- POTA ---

var potaRefRe = regexp.MustCompile(`^[A-Z0-9]{1,4}-\d{4,5}$`)

type pota struct{}

func (pota) Names() []string { return []string{"pota"} }
func (pota) Help() string {
	return "pota [band] [mode] [call] [near] [topN]; pota alerts; pota <park>: POTA spots"
}

func (pota) Run(c *bot.Ctx) ([]string, error) {
	base := c.Bot.Conf.String("pota.url", "https://api.pota.app")
	if len(c.Args) > 0 {
		a := strings.ToUpper(c.Args[0])
		switch {
		case a == "ALERTS" || a == "SCHED" || a == "ALERT":
			return potaAlerts(c, base)
		case potaRefRe.MatchString(a):
			return potaPark(c, base, a)
		}
	}
	var raw []struct {
		Activator string  `json:"activator"`
		Frequency string  `json:"frequency"`
		Mode      string  `json:"mode"`
		Reference string  `json:"reference"`
		SpotTime  string  `json:"spotTime"`
		Lat       float64 `json:"latitude"`
		Lon       float64 `json:"longitude"`
		Spotter   string  `json:"spotter"`
	}
	if err := c.Bot.Web.GetJSON(c, base+"/spot/activator", 60*time.Second, &raw); err != nil {
		return nil, fmt.Errorf("pota: %w", err)
	}
	spots := make([]Spot, 0, len(raw))
	for _, r := range raw {
		khz, _ := strconv.ParseFloat(r.Frequency, 64)
		spots = append(spots, Spot{Call: strings.ToUpper(r.Activator), Ref: r.Reference, Mode: strings.ToUpper(r.Mode),
			KHz: khz, Time: parseTime(r.SpotTime), Lat: r.Lat, Lon: r.Lon, HasPos: r.Lat != 0 || r.Lon != 0})
	}
	f := parseFilter(c.Args)
	sel, err := f.apply(c, spots)
	if err != nil {
		return nil, err
	}
	return format(sel, "POTA", f.near, c), nil
}

func potaAlerts(c *bot.Ctx, base string) ([]string, error) {
	var raw []struct {
		Activator   string `json:"activator"`
		Reference   string `json:"reference"`
		StartDate   string `json:"startDate"`
		StartTime   string `json:"startTime"`
		Frequencies string `json:"frequencies"`
	}
	if err := c.Bot.Web.GetJSON(c, base+"/activation", 10*time.Minute, &raw); err != nil {
		return nil, fmt.Errorf("pota: %w", err)
	}
	n, _ := bot.TopN(c.Args[1:], 5)
	now := time.Now().UTC()
	type al struct {
		t    time.Time
		text string
	}
	var list []al
	for _, r := range raw {
		t := parseTime(r.StartDate + "T" + r.StartTime)
		if t.IsZero() || t.Before(now.Add(-2*time.Hour)) {
			continue
		}
		fq := strings.Fields(strings.ReplaceAll(r.Frequencies, ",", " "))
		f := ""
		if len(fq) > 0 {
			f = fq[0]
		}
		list = append(list, al{t, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", strings.ToUpper(r.Activator), r.Reference, t.Format("02 15:04Z"), f))})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
	if len(list) == 0 {
		return []string{"No upcoming POTA activations"}, nil
	}
	if len(list) > n {
		list = list[:n]
	}
	items := make([]string, len(list))
	for i, a := range list {
		items[i] = a.text
	}
	return bot.Pack(items, "; ", 67), nil
}

func potaPark(c *bot.Ctx, base, ref string) ([]string, error) {
	var p struct {
		Reference    string  `json:"reference"`
		Name         string  `json:"name"`
		LocationDesc string  `json:"locationDesc"`
		Grid6        string  `json:"grid6"`
		Lat          float64 `json:"latitude"`
		Lon          float64 `json:"longitude"`
	}
	if err := c.Bot.Web.GetJSON(c, base+"/park/"+url.PathEscape(ref), 24*time.Hour, &p); err != nil {
		return nil, fmt.Errorf("pota: %w", err)
	}
	if p.Reference == "" {
		return []string{"No POTA park " + ref}, nil
	}
	grid := p.Grid6
	if grid == "" && (p.Lat != 0 || p.Lon != 0) {
		grid = geo.ToGrid(p.Lat, p.Lon, 6)
	}
	s := fmt.Sprintf("%s %s, %s %s", p.Reference, p.Name, p.LocationDesc, grid)
	if me, err := c.Bot.Loc.Station(c, c.From); err == nil && (p.Lat != 0 || p.Lon != 0) {
		d := geo.Distance(me.Lat, me.Lon, p.Lat, p.Lon)
		s += fmt.Sprintf(" %.0fkm %s", d, geo.Compass(geo.Bearing(me.Lat, me.Lon, p.Lat, p.Lon)))
	}
	return []string{s}, nil
}

// --- SOTA ---

var sotaRefRe = regexp.MustCompile(`^([A-Z0-9]{1,4})/([A-Z]{2})-(\d{3})$`)

type sota struct{}

func (sota) Names() []string { return []string{"sota"} }
func (sota) Help() string {
	return "sota [band] [mode] [call] [topN]; sota alerts; sota <summit>: SOTA spots"
}

func (sota) Run(c *bot.Ctx) ([]string, error) {
	base := c.Bot.Conf.String("sota.url", "https://api2.sota.org.uk/api")
	if len(c.Args) > 0 {
		a := strings.ToUpper(c.Args[0])
		switch {
		case a == "ALERTS" || a == "ALERT":
			return sotaAlerts(c, base)
		case sotaRefRe.MatchString(a):
			return sotaSummit(c, base, a)
		}
	}
	var raw []struct {
		TimeStamp string `json:"timeStamp"`
		Activator string `json:"activatorCallsign"`
		Assoc     string `json:"associationCode"`
		Summit    string `json:"summitCode"`
		Frequency string `json:"frequency"`
		Mode      string `json:"mode"`
	}
	if err := c.Bot.Web.GetJSON(c, base+"/spots/50/all", 60*time.Second, &raw); err != nil {
		return nil, fmt.Errorf("sota: %w", err)
	}
	spots := make([]Spot, 0, len(raw))
	for _, r := range raw {
		mhz, _ := strconv.ParseFloat(strings.TrimSpace(r.Frequency), 64)
		spots = append(spots, Spot{Call: strings.ToUpper(r.Activator), Ref: r.Assoc + "/" + r.Summit,
			Mode: strings.ToUpper(r.Mode), KHz: mhz * 1000, Time: parseTime(r.TimeStamp)})
	}
	f := parseFilter(c.Args)
	f.near = false // SOTA spots carry no coordinates
	sel, _ := f.apply(c, spots)
	return format(sel, "SOTA", false, c), nil
}

func sotaAlerts(c *bot.Ctx, base string) ([]string, error) {
	var raw []struct {
		Date      string `json:"dateActivated"`
		Activator string `json:"activatingCallsign"`
		Assoc     string `json:"associationCode"`
		Summit    string `json:"summitCode"`
		Frequency string `json:"frequency"`
	}
	if err := c.Bot.Web.GetJSON(c, base+"/alerts/24", 10*time.Minute, &raw); err != nil {
		return nil, fmt.Errorf("sota: %w", err)
	}
	n, _ := bot.TopN(c.Args[1:], 5)
	now := time.Now().UTC()
	type al struct {
		t    time.Time
		text string
	}
	var list []al
	for _, r := range raw {
		t := parseTime(r.Date)
		if t.Before(now.Add(-time.Hour)) {
			continue
		}
		f := strings.Fields(strings.ReplaceAll(r.Frequency, ",", " "))
		fq := ""
		if len(f) > 0 {
			fq = f[0]
		}
		list = append(list, al{t, strings.TrimSpace(fmt.Sprintf("%s %s/%s %s %s", strings.ToUpper(r.Activator), r.Assoc, r.Summit, t.Format("02 15:04Z"), fq))})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t.Before(list[j].t) })
	if len(list) == 0 {
		return []string{"No upcoming SOTA alerts"}, nil
	}
	if len(list) > n {
		list = list[:n]
	}
	items := make([]string, len(list))
	for i, a := range list {
		items[i] = a.text
	}
	return bot.Pack(items, "; ", 67), nil
}

func sotaSummit(c *bot.Ctx, base, ref string) ([]string, error) {
	var s struct {
		Code    string  `json:"summitCode"`
		Name    string  `json:"name"`
		AltM    int     `json:"altM"`
		Locator string  `json:"locator"`
		Points  int     `json:"points"`
		Lat     float64 `json:"latitude"`
		Lon     float64 `json:"longitude"`
		Activ   int     `json:"activationCount"`
	}
	assoc, rest, _ := strings.Cut(ref, "/")
	if err := c.Bot.Web.GetJSON(c, base+"/summits/"+url.PathEscape(assoc)+"/"+url.PathEscape(rest), 24*time.Hour, &s); err != nil {
		return nil, fmt.Errorf("sota: %w", err)
	}
	if s.Name == "" {
		return []string{"No SOTA summit " + ref}, nil
	}
	out := fmt.Sprintf("%s %s %dm %dpt %s act %d", ref, s.Name, s.AltM, s.Points, s.Locator, s.Activ)
	if me, err := c.Bot.Loc.Station(c, c.From); err == nil && (s.Lat != 0 || s.Lon != 0) {
		out += fmt.Sprintf(" %.0fkm %s", geo.Distance(me.Lat, me.Lon, s.Lat, s.Lon),
			geo.Compass(geo.Bearing(me.Lat, me.Lon, s.Lat, s.Lon)))
	}
	return []string{aprs.ASCII(out)}, nil
}

// --- DX cluster ---

type dx struct{}

func (dx) Names() []string { return []string{"dx", "dxc"} }
func (dx) Help() string    { return "dx [band] [mode] [call] [topN]: latest DX cluster spots" }

func (dx) Run(c *bot.Ctx) ([]string, error) {
	f := parseFilter(c.Args)
	q := url.Values{"limit": {"100"}}
	if f.call != "" {
		q.Set("dx_calls", f.call)
	}
	var raw []struct {
		DE   string  `json:"de_call"`
		DX   string  `json:"dx_call"`
		Freq float64 `json:"frequency"`
		Time string  `json:"time"`
		Info string  `json:"info"`
	}
	u := c.Bot.Conf.String("dx.url", "https://www.dxsummit.fi/api/v1/spots") + "?" + q.Encode()
	if err := c.Bot.Web.GetJSON(c, u, 60*time.Second, &raw); err != nil {
		return nil, fmt.Errorf("dx: %w", err)
	}
	spots := make([]Spot, 0, len(raw))
	for _, r := range raw {
		spots = append(spots, Spot{Call: strings.ToUpper(r.DX), Mode: guessMode(r.Info, r.Freq),
			KHz: r.Freq, Time: parseTime(r.Time), Spotter: r.DE})
	}
	sel, _ := f.apply(c, spots)
	if len(sel) == 0 {
		return []string{"No DX spots match"}, nil
	}
	items := make([]string, 0, len(sel))
	for _, s := range sel {
		it := strings.TrimSpace(fmt.Sprintf("%s %s %s", s.Call, freq(s.KHz), s.Mode))
		if a := age(s.Time); a != "" {
			it += " " + a
		}
		items = append(items, it)
	}
	return bot.Pack(items, "; ", 67), nil
}

// guessMode reads a mode from the spot comment, or from the band plan.
func guessMode(info string, khz float64) string {
	for _, w := range strings.Fields(strings.ToUpper(info)) {
		if m := ham.ParseMode(w); m != "" {
			return m
		}
	}
	for _, ft8 := range []float64{1840, 3573, 7074, 10136, 14074, 18100, 21074, 24915, 28074, 50313} {
		if khz >= ft8 && khz <= ft8+3 {
			return "FT8"
		}
	}
	return ""
}
