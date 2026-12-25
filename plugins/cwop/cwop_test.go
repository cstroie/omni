package cwop_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/bottest"
	_ "github.com/cstroie/omni/plugins/cwop"
)

func TestCwop(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/near":
			fmt.Fprint(w, `<table><tr><td><a href="wxpage.cgi?call=EW1234">EW1234</a></td></tr>
				<tr><td><a href="wxpage.cgi?call=YO6ZZZ">YO6ZZZ</a></td></tr></table>`)
		case q.Get("what") == "wx" && q.Get("name") == "EW1234":
			fmt.Fprintf(w, `{"result":"ok","entries":[{"name":"EW1234","time":"%d","temp":"-2.3","pressure":"1021.4",
				"humidity":"88","wind_direction":"225","wind_speed":"3.1","wind_gust":"6.7","rain_1h":"0","rain_24h":"1.2"}]}`,
				time.Now().Add(-7*time.Minute).Unix())
		case q.Get("what") == "wx":
			fmt.Fprint(w, `{"result":"ok","entries":[]}`)
		case q.Get("what") == "loc" && q.Get("name") == "EW1234":
			fmt.Fprintf(w, `{"result":"ok","entries":[{"name":"EW1234","lat":"45.70","lng":"25.60","lasttime":"%d"}]}`, time.Now().Unix())
		default:
			fmt.Fprint(w, `{"result":"ok","entries":[]}`)
		}
	})
	b := bottest.New(t, "[aprsfi]\nkey = k\nurl = {{URL}}/fi\n[cwop]\nnear_url = {{URL}}/near", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	for _, tc := range []struct{ q, want string }{
		{"cwop", "EW1234 7m ago: -2.3C RH88% wind SW 11g24km/h 1021hPa rain24h 1.2mm | (5km N)"},
		{"cwop ew1234", "EW1234 7m ago: -2.3C"},
		{"cwop ew1234 imp", "EW1234 7m ago: 28F RH88% wind SW 7g15mph"},
		{"cwop yo6zzz", "No weather data for YO6ZZZ"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q: %q", tc.q, got)
		}
	}
}
