// Package prop provides HF propagation and space weather: prop, solar
// (hamqsl.com) and kp (NOAA SWPC).
package prop

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/ham"
)

func init() {
	bot.Register(prop{})
	bot.Register(solar{})
	bot.Register(kp{})
}

type solarXML struct {
	Data struct {
		Updated string `xml:"updated"`
		SFI     string `xml:"solarflux"`
		A       string `xml:"aindex"`
		K       string `xml:"kindex"`
		SN      string `xml:"sunspots"`
		Xray    string `xml:"xray"`
		Wind    string `xml:"solarwind"`
		Geomag  string `xml:"geomagfield"`
		Noise   string `xml:"signalnoise"`
		Muf     string `xml:"muf"`
		HFBands []cond `xml:"calculatedconditions>band"`
		VHFPhen []cond `xml:"calculatedvhfconditions>phenomenon"`
	} `xml:"solardata"`
}

type cond struct {
	Name     string `xml:"name,attr"`
	Time     string `xml:"time,attr"`
	Location string `xml:"location,attr"`
	Value    string `xml:",chardata"`
}

func fetchSolar(c *bot.Ctx) (*solarXML, error) {
	var s solarXML
	u := c.Bot.Conf.String("prop.url", "https://www.hamqsl.com/solarxml.php")
	if err := c.Bot.Web.GetXML(c, u, 30*time.Minute, &s); err != nil {
		return nil, fmt.Errorf("hamqsl: %w", err)
	}
	if strings.TrimSpace(s.Data.SFI) == "" {
		return nil, fmt.Errorf("hamqsl: no data")
	}
	return &s, nil
}

func tr(s string) string { return strings.TrimSpace(s) }

// updated turns " 25 Dec 2026 1300 GMT" into "13:00Z".
func updated(s string) string {
	t, err := time.Parse("2 Jan 2006 1504 MST", strings.Join(strings.Fields(s), " "))
	if err != nil {
		return ""
	}
	return t.Format("15:04Z")
}

func short(v string) string {
	switch strings.ToLower(tr(v)) {
	case "good":
		return "G"
	case "fair":
		return "F"
	case "poor":
		return "P"
	}
	return "?"
}

func indices(s *solarXML) string {
	d := s.Data
	return fmt.Sprintf("SFI%s SN%s A%s K%s", tr(d.SFI), tr(d.SN), tr(d.A), tr(d.K))
}

// groups maps hamqsl band groups to the bands they cover.
var groups = map[string][]string{
	"80m-40m": {"160m", "80m", "60m", "40m"},
	"30m-20m": {"30m", "20m"},
	"17m-15m": {"17m", "15m"},
	"12m-10m": {"12m", "10m"},
}

type prop struct{}

func (prop) Names() []string { return []string{"prop", "bands", "hf"} }
func (prop) Help() string    { return "prop [band/vhf]: HF band conditions day/night, solar indices" }
func (prop) Run(c *bot.Ctx) ([]string, error) {
	s, err := fetchSolar(c)
	if err != nil {
		return nil, err
	}
	when := updated(s.Data.Updated)
	if len(c.Args) > 0 && strings.EqualFold(c.Args[0], "vhf") {
		var items []string
		for _, p := range s.Data.VHFPhen {
			name := strings.ReplaceAll(strings.ToLower(p.Name), "vhf-", "")
			loc := strings.ReplaceAll(strings.ToLower(p.Location), "_", " ")
			name = strings.ReplaceAll(name, "e-skip", "Es")
			val := strings.TrimPrefix(strings.ToLower(tr(p.Value)), "band ")
			items = append(items, fmt.Sprintf("%s %s %s", name, loc, val))
		}
		if len(items) == 0 {
			return []string{"No VHF data"}, nil
		}
		// One phenomenon per item, never split across messages.
		items[0] = "VHF " + when + ": " + items[0]
		return bot.Pack(items, "; ", 67), nil
	}
	day, night := map[string]string{}, map[string]string{}
	for _, b := range s.Data.HFBands {
		if strings.EqualFold(b.Time, "night") {
			night[b.Name] = short(b.Value)
		} else {
			day[b.Name] = short(b.Value)
		}
	}
	if len(c.Args) > 0 {
		want := ham.ParseBand(c.Args[0])
		if want == "" {
			return []string{"usage: prop [80|40|30|20|17|15|12|10|vhf]"}, nil
		}
		for g, bs := range groups {
			for _, b := range bs {
				if b == want {
					return []string{fmt.Sprintf("Prop %s %s: day %s night %s. %s",
						want, when, long(day[g]), long(night[g]), indices(s))}, nil
				}
			}
		}
		return []string{"No HF prediction for " + want}, nil
	}
	names := make([]string, 0, len(groups))
	for g := range groups {
		names = append(names, g)
	}
	sort.Slice(names, func(i, j int) bool { return bandOrder(names[i]) < bandOrder(names[j]) })
	var out []string
	for _, g := range names {
		out = append(out, fmt.Sprintf("%s %s/%s", strings.ReplaceAll(g, "m", ""), day[g], night[g]))
	}
	// Indices, then the band table: each stays whole in one message.
	return bot.Pack([]string{"Prop " + when + " " + indices(s),
		"day/night: " + strings.Join(out, " ")}, " ", 67), nil
}

func bandOrder(g string) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.SplitN(g, "-", 2)[0], "m"))
	return -n
}

func long(s string) string {
	switch s {
	case "G":
		return "Good"
	case "F":
		return "Fair"
	case "P":
		return "Poor"
	}
	return "?"
}

type solar struct{}

func (solar) Names() []string { return []string{"solar", "sfi"} }
func (solar) Help() string    { return "solar: solar flux, sunspots, A/K, X-ray, wind, noise" }
func (solar) Run(c *bot.Ctx) ([]string, error) {
	s, err := fetchSolar(c)
	if err != nil {
		return nil, err
	}
	d := s.Data
	items := []string{"Solar " + updated(d.Updated) + ": " + indices(s), "Xray " + tr(d.Xray),
		"wind " + tr(d.Wind) + "km/s", "geomag " + strings.ToLower(tr(d.Geomag)), "noise " + tr(d.Noise)}
	if m := tr(d.Muf); m != "" && m != "NoRpt" {
		items = append(items, "MUF "+m)
	}
	return bot.Pack(items, " ", 67), nil
}

type kp struct{}

func (kp) Names() []string { return []string{"kp", "kindex"} }
func (kp) Help() string    { return "kp: planetary K index now and 3-day forecast max (NOAA)" }

// kpRow is one (time, kp) sample.
type kpRow struct {
	t  time.Time
	kp float64
}

// parseKp accepts SWPC products JSON either as an array of arrays with a
// header row, or as an array of objects.
func parseKp(b []byte) ([]kpRow, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	var out []kpRow
	tcol, kcol := 0, 1
	for i, r := range raw {
		var row kpRow
		var ts, kv string
		var arr []any
		var obj map[string]any
		switch {
		case json.Unmarshal(r, &arr) == nil:
			if i == 0 && len(arr) > 0 {
				if _, isStr := arr[0].(string); isStr {
					if _, err := time.Parse("2006-01-02 15:04:05", fmt.Sprint(arr[0])); err != nil {
						for j, h := range arr {
							switch strings.ToLower(fmt.Sprint(h)) {
							case "time_tag":
								tcol = j
							case "kp":
								kcol = j
							}
						}
						continue
					}
				}
			}
			if len(arr) <= tcol || len(arr) <= kcol {
				continue
			}
			ts, kv = fmt.Sprint(arr[tcol]), fmt.Sprint(arr[kcol])
		case json.Unmarshal(r, &obj) == nil:
			ts = fmt.Sprint(obj["time_tag"])
			for _, k := range []string{"kp", "Kp", "estimated_kp", "kp_index"} {
				if v, ok := obj[k]; ok && v != nil {
					kv = fmt.Sprint(v)
					break
				}
			}
		default:
			continue
		}
		t, err := time.Parse("2006-01-02 15:04:05", ts)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05", ts)
		}
		f, err2 := strconv.ParseFloat(kv, 64)
		if err != nil || err2 != nil {
			continue
		}
		row.t, row.kp = t, f
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no Kp data")
	}
	return out, nil
}

func storm(k float64) string {
	switch {
	case k >= 9:
		return " G5"
	case k >= 8:
		return " G4"
	case k >= 7:
		return " G3"
	case k >= 6:
		return " G2"
	case k >= 5:
		return " G1"
	}
	return ""
}

func (kp) Run(c *bot.Ctx) ([]string, error) {
	base := c.Bot.Conf.String("kp.url", "https://services.swpc.noaa.gov/products")
	b, err := c.Bot.Web.Get(c, base+"/noaa-planetary-k-index.json", 15*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("swpc: %w", err)
	}
	obs, err := parseKp(b)
	if err != nil {
		return nil, fmt.Errorf("swpc: %w", err)
	}
	last := obs[len(obs)-1]
	out := fmt.Sprintf("Kp %.1f%s at %s", last.kp, storm(last.kp), last.t.Format("Jan02 15Z"))
	if fb, err := c.Bot.Web.Get(c, base+"/noaa-planetary-k-index-forecast.json", time.Hour); err == nil {
		if fc, err := parseKp(fb); err == nil {
			byDay := map[string]float64{}
			var days []string
			now := time.Now().UTC()
			for _, r := range fc {
				if r.t.Before(now.Truncate(24 * time.Hour)) {
					continue
				}
				d := r.t.Format("Jan02")
				if _, ok := byDay[d]; !ok {
					days = append(days, d)
				}
				byDay[d] = math.Max(byDay[d], r.kp)
			}
			var parts []string
			for i, d := range days {
				if i == 3 {
					break
				}
				parts = append(parts, fmt.Sprintf("%s %.0f%s", d, byDay[d], storm(byDay[d])))
			}
			if len(parts) > 0 {
				out += ". Max: " + strings.Join(parts, ", ")
			}
		}
	}
	return []string{out}, nil
}
