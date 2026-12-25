package osm_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/omni/internal/bottest"
	_ "github.com/cstroie/omni/plugins/osm"
)

func TestNear(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("data")
		if !strings.Contains(q, `["amenity"="fuel"]`) || !strings.Contains(q, "around:25000,45.65200,25.59417") {
			t.Errorf("query %s", q)
		}
		fmt.Fprint(w, `{"elements":[
			{"type":"node","lat":45.70,"lon":25.60,"tags":{"brand":"Petrom","addr:street":"Str. Lunga","addr:housenumber":"1"}},
			{"type":"way","center":{"lat":45.655,"lon":25.595},"tags":{"name":"OMV Brașov"}},
			{"type":"node","lat":45.60,"lon":25.50,"tags":{}}]}`)
	})
	b := bottest.New(t, "[osm]\nurl = {{URL}}", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	for _, tc := range []struct{ q, want string }{
		{"near fuel", "OMV Brasov 0.3km N"},
		{"near fuel top3", "OMV Brasov 0.3km N | Petrom, Str. Lunga 1 5.4km N | fuel 9.3km SW"},
		{"near fuel imperial", "OMV Brasov 0.2mi"},
		{"near", "near categories: aed airport"},
		{"near xyz", `unknown category "xyz"`},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q: %q", tc.q, got)
		}
	}
}
