package wx_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/wx"
)

func TestWx(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("latitude") != "45.6520" {
			t.Errorf("lat %s", q.Get("latitude"))
		}
		if q.Get("current") != "" {
			fmt.Fprint(w, `{"current":{"temperature_2m":2.6,"apparent_temperature":-1.2,"relative_humidity_2m":81,
				"weather_code":3,"wind_speed_10m":12,"wind_direction_10m":270,"wind_gusts_10m":30,"pressure_msl":1018.4,"precipitation":0}}`)
			return
		}
		fmt.Fprint(w, `{"daily":{"time":["2026-12-25","2026-12-26","2026-12-27"],"weather_code":[3,71,0],
			"temperature_2m_max":[4,1,-2],"temperature_2m_min":[-3,-5,-9],"precipitation_sum":[0,2.5,0],
			"precipitation_probability_max":[10,80,0],"wind_speed_10m_max":[20,15,8]}}`)
	})
	b := bottest.New(t, "[wx]\nurl = {{URL}}", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	if got := bottest.Ask(b, "YO6XXX-9", "wx"); got != "YO6XXX-9 KN25tp: Overcast 3C feels -1 RH81% wind W 12g30km/h 1018hPa" {
		t.Errorf("wx: %q", got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "tomorrow"); got != "YO6XXX-9: Sat Lt snow -5/1C pcp2.5mm 80% wind15" {
		t.Errorf("tomorrow: %q", got)
	}
	got := bottest.Ask(b, "YO6XXX-9", "wxf")
	if !strings.HasPrefix(got, "YO6XXX-9: Fri Overcast -3/4C wind20; Sat Lt snow -5/1C pcp2.5mm 80%") {
		t.Errorf("wxf: %q", got)
	}
}
