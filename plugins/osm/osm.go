// Package osm finds nearby points of interest via the OpenStreetMap
// Overpass API (keyless).
package osm

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/cstroie/aprs/internal/aprs"
	"github.com/cstroie/aprs/internal/bot"
	"github.com/cstroie/aprs/internal/geo"
)

func init() { bot.Register(cmd{}) }

// categories maps a user word to an Overpass tag filter.
var categories = map[string]string{
	"fuel": `["amenity"="fuel"]`, "gas": `["amenity"="fuel"]`,
	"charging": `["amenity"="charging_station"]`, "ev": `["amenity"="charging_station"]`,
	"hospital": `["amenity"="hospital"]`, "pharmacy": `["amenity"="pharmacy"]`,
	"doctor": `["amenity"="doctors"]`, "police": `["amenity"="police"]`,
	"fire": `["amenity"="fire_station"]`, "atm": `["amenity"="atm"]`, "bank": `["amenity"="bank"]`,
	"cafe": `["amenity"="cafe"]`, "coffee": `["amenity"="cafe"]`, "restaurant": `["amenity"="restaurant"]`,
	"food": `["amenity"~"^(restaurant|fast_food)$"]`, "fastfood": `["amenity"="fast_food"]`,
	"pub": `["amenity"~"^(pub|bar)$"]`, "bar": `["amenity"~"^(pub|bar)$"]`,
	"toilet": `["amenity"="toilets"]`, "water": `["amenity"="drinking_water"]`,
	"parking": `["amenity"="parking"]`, "post": `["amenity"="post_office"]`,
	"hotel": `["tourism"~"^(hotel|motel|guest_house)$"]`, "camp": `["tourism"="camp_site"]`,
	"supermarket": `["shop"="supermarket"]`, "shop": `["shop"~"^(supermarket|convenience)$"]`,
	"hardware": `["shop"~"^(hardware|doityourself)$"]`, "electronics": `["shop"="electronics"]`,
	"shelter": `["amenity"="shelter"]`, "hut": `["tourism"~"^(alpine_hut|wilderness_hut)$"]`,
	"peak": `["natural"="peak"]`, "station": `["railway"="station"]`, "bus": `["highway"="bus_stop"]`,
	"airport": `["aeroway"="aerodrome"]`, "aed": `["emergency"="defibrillator"]`,
}

type cmd struct{}

func (cmd) Names() []string { return []string{"near", "osm", "poi"} }
func (cmd) Help() string {
	return "near <fuel/cafe/hospital/pharmacy/atm/hotel/peak/...> [topN] [loc]: nearest places"
}

func (cmd) Run(c *bot.Ctx) ([]string, error) {
	n, args := bot.TopN(c.Args, 1)
	if len(args) == 0 {
		keys := make([]string, 0, len(categories))
		for k := range categories {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return bot.Pack(append([]string{"near categories:"}, keys...), " ", 67), nil
	}
	filter, ok := categories[strings.ToLower(args[0])]
	if !ok {
		return nil, fmt.Errorf("unknown category %q, send: near", args[0])
	}
	p, err := c.Bot.Loc.Resolve(c, c.From, strings.Join(args[1:], " "))
	if err != nil {
		return nil, err
	}
	radius := c.Bot.Conf.Int("osm.radius_m", 25000)
	q := fmt.Sprintf(`[out:json][timeout:10];nwr%s(around:%d,%.5f,%.5f);out center 50;`, filter, radius, p.Lat, p.Lon)
	var r struct {
		Elements []struct {
			Lat, Lon float64
			Center   *struct{ Lat, Lon float64 }
			Tags     map[string]string
		} `json:"elements"`
	}
	u := c.Bot.Conf.String("osm.url", "https://overpass-api.de/api/interpreter") + "?" + url.Values{"data": {q}}.Encode()
	if err := c.Bot.Web.GetJSON(c, u, time.Hour, &r); err != nil {
		return nil, fmt.Errorf("overpass: %w", err)
	}
	type hit struct {
		name string
		d    float64
		brg  string
	}
	var hits []hit
	for _, e := range r.Elements {
		lat, lon := e.Lat, e.Lon
		if e.Center != nil {
			lat, lon = e.Center.Lat, e.Center.Lon
		}
		if lat == 0 && lon == 0 {
			continue
		}
		name := e.Tags["name"]
		if b := e.Tags["brand"]; name == "" {
			name = b
		}
		if name == "" {
			name = strings.ToLower(args[0])
		}
		if ele := e.Tags["ele"]; ele != "" && strings.EqualFold(args[0], "peak") {
			name += " " + ele + "m"
		}
		if street := e.Tags["addr:street"]; street != "" {
			name += ", " + street
			if num := e.Tags["addr:housenumber"]; num != "" {
				name += " " + num
			}
		} else if city := e.Tags["addr:city"]; city != "" {
			name += ", " + city
		}
		hits = append(hits, hit{aprs.ASCII(name), geo.Distance(p.Lat, p.Lon, lat, lon),
			geo.Compass(geo.Bearing(p.Lat, p.Lon, lat, lon))})
	}
	if len(hits) == 0 {
		return []string{fmt.Sprintf("No %s within %dkm", args[0], radius/1000)}, nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].d < hits[j].d })
	if len(hits) > n {
		hits = hits[:n]
	}
	var out []string
	for _, h := range hits {
		d := fmt.Sprintf("%.1fkm", h.d)
		if c.Imperial {
			d = fmt.Sprintf("%.1fmi", h.d/1.609344)
		}
		out = append(out, fmt.Sprintf("%s %s %s", h.name, d, h.brg))
	}
	return out, nil
}
