// Package locate resolves where a station or place is: from positions
// heard on APRS-IS, the aprs.fi API, grid locators, coordinates or a
// place-name geocoder.
package locate

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/store"
	"github.com/cstroie/omni/internal/web"
)

// Pos is a known location.
type Pos struct {
	Name    string    `json:"n"` // station, grid or place label
	Lat     float64   `json:"la"`
	Lon     float64   `json:"lo"`
	Time    time.Time `json:"t,omitempty"` // zero for places/grids
	Symbol  string    `json:"s,omitempty"`
	Comment string    `json:"c,omitempty"`
	Speed   float64   `json:"sp,omitempty"` // km/h
	Course  int       `json:"co,omitempty"`
	Alt     float64   `json:"a,omitempty"`
	HasAlt  bool      `json:"ha,omitempty"`
	Source  string    `json:"-"` // "heard", "aprs.fi", "grid", "coord", "geo"
}

// Grid returns the 6-char locator.
func (p Pos) Grid() string { return geo.ToGrid(p.Lat, p.Lon, 6) }

// Label is the name followed by the grid, or just the grid when the
// position was given as one (its name is the grid already).
func (p Pos) Label() string {
	g := p.Grid()
	if p.Source == "grid" || strings.EqualFold(p.Name, g) {
		return p.Name
	}
	return p.Name + " " + g
}

// ErrUnknown means no position could be found.
var ErrUnknown = errors.New("position unknown")

// Resolver finds positions. Zero-value fields disable a source.
type Resolver struct {
	Web       *web.Client
	Bucket    *store.Bucket // persistent heard positions (may be nil)
	APRSfiKey string
	APRSfiURL string                   // default https://api.aprs.fi/api/get
	GeoURL    string                   // default https://geocoding-api.open-meteo.com/v1/search
	FreshAge  time.Duration            // heard positions newer than this skip aprs.fi
	MaxAge    time.Duration            // positions older than this are ignored
	Home      func(call string) string // optional saved home location of a station

	mu    sync.Mutex
	heard map[string]Pos
}

// APRSfi returns the aprs.fi API key and URL; the key is "" when
// aprs.fi lookups are off.
func (r *Resolver) APRSfi() (key, url string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.APRSfiKey, r.APRSfiURL
}

// Default source URLs.
const (
	DefaultAPRSfiURL = "https://api.aprs.fi/api/get"
	DefaultGeoURL    = "https://geocoding-api.open-meteo.com/v1/search"
)

// SetSources sets the aprs.fi key and URL and the geocoder URL (""
// turns geocoding off); a configuration reload calls it.
func (r *Resolver) SetSources(key, aprsfiURL, geoURL string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.APRSfiKey, r.APRSfiURL, r.GeoURL = key, aprsfiURL, geoURL
}

func (r *Resolver) geoURL() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.GeoURL
}

// NewResolver returns a resolver with defaults.
func NewResolver(w *web.Client, b *store.Bucket, aprsfiKey string) *Resolver {
	r := &Resolver{
		Web: w, Bucket: b, APRSfiKey: aprsfiKey,
		APRSfiURL: DefaultAPRSfiURL,
		GeoURL:    DefaultGeoURL,
		FreshAge:  30 * time.Minute,
		MaxAge:    30 * 24 * time.Hour,
		heard:     map[string]Pos{},
	}
	if b != nil {
		for _, k := range b.Keys() {
			var p Pos
			if ok, err := b.Get(k, &p); ok && err == nil {
				r.heard[k] = p
			}
		}
	}
	return r
}

// Count returns the number of cached positions.
func (r *Resolver) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.heard)
}

// Heard records a position packet. Disk writes are throttled.
func (r *Resolver) Heard(p *aprs.Packet, now time.Time) {
	if p.Kind != aprs.KindPosition && p.Kind != aprs.KindObject {
		return
	}
	name := p.Src
	if p.Kind == aprs.KindObject {
		if !p.Alive {
			return
		}
		name = strings.ToUpper(p.ObjName)
	}
	np := Pos{Name: name, Lat: p.Lat, Lon: p.Lon, Time: now,
		Symbol: string([]byte{p.SymTable, p.SymCode}), Comment: strings.TrimSpace(p.Comment), Course: p.Course,
		Alt: p.Alt, HasAlt: p.HasAlt}
	if p.Speed > 0 {
		np.Speed = p.Speed * 1.852
	}
	r.mu.Lock()
	old, had := r.heard[name]
	r.heard[name] = np
	r.mu.Unlock()
	if r.Bucket == nil {
		return
	}
	if !had || now.Sub(old.Time) > 10*time.Minute || geo.Distance(old.Lat, old.Lon, np.Lat, np.Lon) > 0.2 {
		r.Bucket.Put(name, np)
	}
}

// Station returns the latest known position of a station or object.
func (r *Resolver) Station(ctx context.Context, call string) (Pos, error) {
	call = strings.ToUpper(call)
	now := time.Now()
	r.mu.Lock()
	h, ok := r.heard[call]
	r.mu.Unlock()
	key, _ := r.APRSfi()
	if ok {
		h.Source = "heard"
		if now.Sub(h.Time) < r.FreshAge || key == "" {
			return r.age(h, now)
		}
	}
	if key == "" {
		return Pos{}, ErrUnknown
	}
	a, err := r.aprsfi(ctx, call)
	if err != nil {
		if ok {
			return r.age(h, now) // stale beats nothing
		}
		return Pos{}, err
	}
	if ok && h.Time.After(a.Time) {
		return r.age(h, now)
	}
	return r.age(a, now)
}

func (r *Resolver) age(p Pos, now time.Time) (Pos, error) {
	if r.MaxAge > 0 && now.Sub(p.Time) > r.MaxAge {
		return Pos{}, ErrUnknown
	}
	return p, nil
}

func (r *Resolver) aprsfi(ctx context.Context, call string) (Pos, error) {
	key, base := r.APRSfi()
	u := base + "?" + url.Values{
		"name": {call}, "what": {"loc"}, "apikey": {key}, "format": {"json"},
	}.Encode()
	var resp struct {
		Result      string `json:"result"`
		Description string `json:"description"`
		Entries     []struct {
			Name     string `json:"name"`
			Lat      string `json:"lat"`
			Lng      string `json:"lng"`
			LastTime string `json:"lasttime"`
			Symbol   string `json:"symbol"`
			Comment  string `json:"comment"`
			Speed    string `json:"speed"`
			Course   string `json:"course"`
			Altitude string `json:"altitude"`
		} `json:"entries"`
	}
	if err := r.Web.GetJSON(ctx, u, 2*time.Minute, &resp); err != nil {
		return Pos{}, fmt.Errorf("aprs.fi: %w", err)
	}
	if resp.Result != "ok" {
		return Pos{}, fmt.Errorf("aprs.fi: %s", resp.Description)
	}
	if len(resp.Entries) == 0 {
		return Pos{}, ErrUnknown
	}
	e := resp.Entries[0]
	lat, err1 := strconv.ParseFloat(e.Lat, 64)
	lon, err2 := strconv.ParseFloat(e.Lng, 64)
	ts, err3 := strconv.ParseInt(e.LastTime, 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return Pos{}, errors.New("aprs.fi: bad entry")
	}
	p := Pos{Name: strings.ToUpper(e.Name), Lat: lat, Lon: lon, Time: time.Unix(ts, 0),
		Symbol: e.Symbol, Comment: e.Comment, Source: "aprs.fi"}
	p.Speed, _ = strconv.ParseFloat(e.Speed, 64)
	p.Course, _ = strconv.Atoi(e.Course)
	if a, err := strconv.ParseFloat(e.Altitude, 64); err == nil {
		p.Alt, p.HasAlt = a, true
	}
	return p, nil
}

var (
	coordRe = regexp.MustCompile(`^(-?\d{1,2}(?:\.\d+)?)\s*[,/ ]\s*(-?\d{1,3}(?:\.\d+)?)$`)
	callRe  = regexp.MustCompile(`^[A-Z0-9]*[0-9][A-Z0-9]*[A-Z](-[A-Z0-9]{1,2})?$|^[A-Z0-9]*[A-Z][0-9][A-Z0-9]*(-[A-Z0-9]{1,2})?$`)
)

// LooksLikeCall reports whether s has the shape of a callsign (letters and
// at least one digit, optional SSID).
func LooksLikeCall(s string) bool {
	s = strings.ToUpper(s)
	return len(s) >= 3 && len(s) <= 9 && callRe.MatchString(s)
}

// Resolve interprets a location argument: empty (the sender), a grid
// locator, "lat,lon", a callsign, or a place name ("paris fr").
func (r *Resolver) Resolve(ctx context.Context, sender, arg string) (Pos, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		p, err := r.Station(ctx, sender)
		if errors.Is(err, ErrUnknown) {
			if r.Home != nil {
				if h := r.Home(sender); h != "" {
					return r.Resolve(ctx, "", h)
				}
			}
			return p, fmt.Errorf("no position for %s; beacon, give a place/grid or: set home <loc>", sender)
		}
		return p, err
	}
	if geo.IsGrid(arg) {
		lat, lon, _ := geo.FromGrid(arg)
		g := strings.ToUpper(arg[:2]) + arg[2:4]
		if len(arg) > 4 {
			g += strings.ToLower(arg[4:6]) + arg[6:]
		}
		return Pos{Name: g, Lat: lat, Lon: lon, Source: "grid"}, nil
	}
	if m := coordRe.FindStringSubmatch(arg); m != nil {
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			return Pos{}, errors.New("coordinates out of range")
		}
		return Pos{Name: fmt.Sprintf("%.4f,%.4f", lat, lon), Lat: lat, Lon: lon, Source: "coord"}, nil
	}
	if !strings.Contains(arg, " ") && LooksLikeCall(arg) {
		p, err := r.Station(ctx, arg)
		if errors.Is(err, ErrUnknown) {
			return p, fmt.Errorf("no position for %s", strings.ToUpper(arg))
		}
		return p, err
	}
	return r.Geocode(ctx, arg)
}

// Geocode looks up a place name. A trailing 2-letter word is taken as an
// ISO country code: "paris fr", "brasov ro".
func (r *Resolver) Geocode(ctx context.Context, place string) (Pos, error) {
	geo := r.geoURL()
	if geo == "" {
		return Pos{}, errors.New("geocoding disabled")
	}
	q := url.Values{"count": {"1"}, "language": {"en"}, "format": {"json"}}
	words := strings.Fields(place)
	if n := len(words); n > 1 && len(words[n-1]) == 2 {
		q.Set("countryCode", strings.ToUpper(words[n-1]))
		words = words[:n-1]
	}
	q.Set("name", strings.Join(words, " "))
	var resp struct {
		Results []struct {
			Name    string  `json:"name"`
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
			Country string  `json:"country_code"`
		} `json:"results"`
	}
	if err := r.Web.GetJSON(ctx, geo+"?"+q.Encode(), 24*time.Hour, &resp); err != nil {
		return Pos{}, fmt.Errorf("geocode: %w", err)
	}
	if len(resp.Results) == 0 {
		return Pos{}, fmt.Errorf("place %q not found", place)
	}
	g := resp.Results[0]
	name := g.Name
	if g.Country != "" {
		name += " " + g.Country
	}
	return Pos{Name: aprs.ASCII(name), Lat: g.Lat, Lon: g.Lon, Source: "geo"}, nil
}
