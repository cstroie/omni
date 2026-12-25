package wx_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/wx"
)

func handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/geo":
			if strings.EqualFold(q.Get("name"), "Paris") && q.Get("countryCode") == "FR" {
				fmt.Fprint(w, `{"results":[{"name":"Paris","latitude":48.85,"longitude":2.35,"country_code":"FR"}]}`)
				return
			}
			fmt.Fprint(w, `{}`)
		case q.Get("current") != "":
			fmt.Fprintf(w, `{"current":{"temperature_2m":2.6,"apparent_temperature":-1.2,"relative_humidity_2m":81,
				"weather_code":3,"wind_speed_10m":12,"wind_direction_10m":270,"wind_gusts_10m":30,"pressure_msl":1018.4,"precipitation":0}}`)
		case q.Get("daily") != "":
			if q.Get("timezone") != "auto" || q.Get("forecast_days") != "8" {
				t.Errorf("daily query %v", q)
			}
			var days []string
			start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
			for i := 0; i < 8; i++ {
				days = append(days, `"`+start.AddDate(0, 0, i).Format("2006-01-02")+`"`)
			}
			fmt.Fprintf(w, `{"daily":{"time":[%s],"weather_code":[3,71,0,1,2,3,61,0],
				"temperature_2m_max":[4,1,-2,0,1,2,3,4],"temperature_2m_min":[-3,-5,-9,-4,-3,-2,-1,0],
				"precipitation_sum":[0,2.5,0,0,0,0,1,0],"precipitation_probability_max":[10,80,0,0,0,0,60,0],
				"wind_speed_10m_max":[20,15,8,5,5,5,5,5]}}`, strings.Join(days, ","))
		case q.Get("hourly") != "":
			var temp, code, prob, pcp, wind []string
			for i := 0; i < 48; i++ {
				tv := 5.0
				if i >= 18 && i < 30 {
					tv = float64(-i % 7) // night values -6..0
				}
				temp = append(temp, fmt.Sprint(tv))
				c := "1"
				if i == 22 {
					c = "71"
				}
				code = append(code, c)
				prob = append(prob, "20")
				pcp = append(pcp, "0.1")
				wind = append(wind, "10")
			}
			times := make([]string, 48)
			for i := range times {
				times[i] = `"x"`
			}
			fmt.Fprintf(w, `{"hourly":{"time":[%s],"temperature_2m":[%s],"weather_code":[%s],
				"precipitation_probability":[%s],"precipitation":[%s],"wind_speed_10m":[%s]}}`,
				strings.Join(times, ","), strings.Join(temp, ","), strings.Join(code, ","),
				strings.Join(prob, ","), strings.Join(pcp, ","), strings.Join(wind, ","))
		}
	})
}

func TestWx(t *testing.T) {
	b := bottest.New(t, "[wx]\nurl = {{URL}}\n[geo]\nurl = {{URL}}/geo", handler(t))
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	for _, tc := range []struct{ q, want string }{
		{"wx", "YO6XXX-9 KN25tp: Overcast 3C feels -1 RH81% wind W 12g30km/h 1018hPa"},
		{"tomorrow", "YO6XXX-9: Sat Lt snow -5/1C pcp2.5mm 80% wind15"},
		{"wx tomorrow", "YO6XXX-9: Sat Lt snow -5/1C"},
		{"wx kn25 3d", "KN25: Mon Mostly clear -4/0C wind5"},
		{"wxf", "YO6XXX-9: Fri Overcast -3/4C wind20; Sat Lt snow -5/1C pcp2.5mm 80% wind15; Sun Clear"},
		{"wx tonight", "YO6XXX-9 tonight: Lt snow -6..0C pcp1.2mm 20% wind10km/h"},
		// Fallbacks: bare location and/or date.
		{"KN25", "KN25 KN25mm: Overcast"},
		{"paris fr", "Paris FR JN18eu: Overcast"},
		{"Paris, FR tomorrow", "Paris FR: Sat Lt snow"},
		{"tomorrow imp", "YO6XXX-9: Sat"},
		{"45.5 25.5", "45.5000,25.5000"},
		{"nowhere xx", `Unknown command "nowhere"`},
		{"hello", `Unknown command "hello"`},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q:\n got  %q\n want ~%q", tc.q, got, tc.want)
		}
	}
}
