package space

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/bottest"
)

const tleText = `ISS (ZARYA)
1 25544U 98067A   26358.50000000  .00016717  00000-0  30270-3 0  9996
2 25544  51.6400 120.0000 0003000  90.0000 270.0000 15.50000000 10004
QO-100 (ES'HAIL 2)
1 43700U 18090A   26358.50000000  .00000100  00000-0  00000+0 0  9990
2 43700   0.0200  90.0000 0002000  90.0000 270.0000  1.00270000 10000
`

func TestSpace(t *testing.T) {
	now := time.Now().UTC()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tle":
			fmt.Fprint(w, tleText)
		case "/satnogs":
			fmt.Fprint(w, `[{"description":"Mode V/U FM","alive":true,"type":"Transceiver","uplink_low":145990000,
				"downlink_low":437800000,"mode":"FM","norad_cat_id":25544,"status":"active"},
				{"description":"APRS","alive":true,"type":"Transceiver","uplink_low":145825000,"downlink_low":145825000,
				"mode":"AFSK","norad_cat_id":25544,"status":"active"},
				{"description":"old","alive":false,"downlink_low":143625000,"norad_cat_id":25544},
				{"description":"not ham","alive":true,"downlink_low":130167000,"mode":"FMN","norad_cat_id":25544,"status":"active"}]`)
		case "/sh/sondes":
			fmt.Fprintf(w, `{"S1234567":{"serial":"S1234567","datetime":"%s","lat":45.9,"lon":25.9,"alt":21500,"vel_v":5.2,"frequency":403.5},
				"T7654321":{"datetime":"%s","lat":44.0,"lon":26.0,"alt":3000,"vel_v":-12}}`,
				now.Add(-2*time.Minute).Format(time.RFC3339), now.Format(time.RFC3339))
		case "/sh/predictions":
			if r.URL.Query().Get("vehicles") == "T7654321" {
				http.Error(w, "Prediction / Tawhiri access is currently limited", http.StatusForbidden)
				return
			}
			if r.URL.Query().Get("vehicles") != "S1234567" {
				fmt.Fprint(w, `[]`)
				return
			}
			fmt.Fprintf(w, `[{"vehicle":"S1234567","time":"%s","latitude":45.9,"longitude":25.9,"altitude":21500,
				"descending":false,"landed":false,"data":"[{\"time\":%d,\"lat\":45.95,\"lon\":26.1,\"alt\":21500},{\"time\":%d,\"lat\":46.0,\"lon\":26.4,\"alt\":400}]"}]`,
				now.Format(time.RFC3339), now.Unix(), time.Date(2030, 1, 1, 13, 42, 0, 0, time.UTC).Unix())
		}
	})
	b := bottest.New(t, "[sat]\ntle_urls = {{URL}}/tle\nsatnogs_url = {{URL}}/satnogs\n[sonde]\nurl = {{URL}}/sh\npredictions = yes", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	db.load(context.Background(), b)

	passRe := regexp.MustCompile(`^ISS over KN25tp UTC: (\w{3} \d\d:\d\d \d+m \d+deg [NSEW]+-[NSEW]+ ?){1,3}`)
	for _, q := range []string{"satpass iss", "pass zarya", "sat 25544"} {
		if got := bottest.Ask(b, "YO6XXX-9", q); !passRe.MatchString(got) {
			t.Errorf("%q: %q", q, got)
		}
	}
	if got := bottest.Ask(b, "YO6XXX-9", "satpass iss top1"); strings.Count(got, "deg") != 1 {
		t.Errorf("top1: %q", got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "vispass iss"); !strings.HasPrefix(got, "ISS over KN25tp UTC:") {
		t.Errorf("%q", got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "satpass qo100"); got != "QO-100: high orbit, no pass prediction" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "satpass nosuch"); !strings.Contains(got, `unknown satellite "nosuch"`) {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "satfreq iss"); got != "ISS: up 145.99 dn 437.8 FM | up 145.825 dn 145.825 AFSK" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "sonde"); got != "S1234567 21500m +5m/s 403.50MHz KN25wv 36km NE 2m ago | Landing 13:42Z KN36ea 73km ENE" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "sonde X999999"); got != "No recent data for sonde X999999" {
		t.Error(got)
	}
	// By serial, from the recent list; a refused prediction leaves the
	// telemetry (SondeHub limits its predictor for third-party apps).
	if got := bottest.Ask(b, "YO6XXX-9", "sonde T7654321"); !strings.HasPrefix(got, "T7654321 3000m -12m/s KN") || strings.Contains(got, "Landing") {
		t.Error("serial, prediction refused:", got)
	}
	// Predictions off (the default): no landing line, no predictor call.
	b2 := bottest.New(t, "[sonde]\nurl = {{URL}}/sh", h)
	bottest.Heard(t, b2, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	if got := bottest.Ask(b2, "YO6XXX-9", "sonde"); got != "S1234567 21500m +5m/s 403.50MHz KN25wv 36km NE 2m ago" {
		t.Error("predictions off:", got)
	}
}

func TestNames(t *testing.T) {
	if n := names("AO-91 (FOX-1B)"); len(n) != 3 || n[0] != "AO91FOX1B" || n[1] != "AO91" || n[2] != "FOX1B" {
		t.Error(n)
	}
}

func TestFreqPages(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	txs := []Transmitter{
		{Alive: true, DownLow: f(437.8e6), Mode: "FSK"},
		{Alive: true, DownLow: f(437.8e6), Mode: "SSTV"},
		{Alive: true, UpLow: f(145.99e6), DownLow: f(437.8e6), Mode: "FM"},
		{Alive: true, DownLow: f(435.4e6), Mode: "FM"},
		{Alive: true, DownLow: f(145.8e6), Mode: "SSTV"},
		{Alive: true, DownLow: f(2265e6), Mode: "QPSK"}, // not amateur
	}
	items := freqItems(txs)
	want := []string{"up 145.99 dn 437.8 FM", "dn 437.8 FSK/SSTV", "dn 435.4 FM", "dn 145.8 SSTV"}
	if strings.Join(items, "|") != strings.Join(want, "|") {
		t.Fatalf("items %q", items)
	}
	p1 := freqPage("ISS", "ISS", items, 1, 3)
	if len(p1) != 3 || p1[0] != "ISS: up 145.99 dn 437.8 FM" || p1[2] != "dn 435.4 FM (+1: sf iss 2)" {
		t.Errorf("page 1 %q", p1)
	}
	if p2 := freqPage("ISS", "ISS", items, 2, 3); len(p2) != 1 || p2[0] != "ISS 2: dn 145.8 SSTV" {
		t.Errorf("page 2 %q", p2)
	}
	if p3 := freqPage("ISS", "ISS", items, 3, 3); p3[0] != "ISS: no page 3" {
		t.Errorf("page 3 %q", p3)
	}
}
