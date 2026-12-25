package metar_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/omni/internal/bottest"
	"github.com/cstroie/omni/plugins/metar"
)

func TestMetar(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/metar" && q.Get("ids") == "LRBV":
			fmt.Fprint(w, `[{"icaoId":"LRBV","rawOb":"METAR LRBV 251200Z 27005KT 9999 OVC020 02/M01 Q1018","lat":45.7,"lon":25.5}]`)
		case r.URL.Path == "/metar" && q.Get("bbox") != "":
			fmt.Fprint(w, `[{"icaoId":"LRSB","rawOb":"LRSB 251200Z 00000KT CAVOK 01/M03 Q1019","lat":45.78,"lon":24.09},
				{"icaoId":"LRBV","rawOb":"LRBV 251200Z 27005KT 9999 OVC020 02/M01 Q1018","lat":45.70,"lon":25.52}]`)
		case r.URL.Path == "/taf" && q.Get("ids") == "LRBV":
			fmt.Fprint(w, `[{"icaoId":"LRBV","rawTAF":"TAF LRBV 251100Z 2512/2612 27008KT 9999 BKN020","lat":45.7,"lon":25.5}]`)
		default:
			fmt.Fprint(w, `[]`)
		}
	})
	b := bottest.New(t, "[metar]\nurl = {{URL}}", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	for _, tc := range []struct{ q, want string }{
		{"metar lrbv", "LRBV 251200Z 27005KT 9999 OVC020 02/M01 Q1018"},
		{"metar", "8km NW: LRBV 251200Z"},
		{"metar top2", "8km NW: LRBV 251200Z 27005KT 9999 OVC020 02/M01 Q1018 | 118km W: LRSB"},
		{"metar full", "8km NW: LRBV 251200Z 27005KT 9999 OVC020 02/M01 Q1018 | TAF LRBV 251100Z"},
		{"metar LRBV full", "LRBV 251200Z 27005KT 9999 OVC020 02/M01 Q1018 | TAF LRBV"},
		{"taf LRBV", "TAF LRBV 251100Z"},
		{"metar EGLL", "No METAR for EGLL"},
		{"LRBV", "LRBV 251200Z"},           // fallback
		{"TEST", `Unknown command "test"`}, // no such airport
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q: %q", tc.q, got)
		}
	}
	if metar.IsICAO("KN25") || !metar.IsICAO("LRBV") || !metar.IsICAO("K1G4") {
		t.Error("IsICAO")
	}
}

func TestTafMaxParts(t *testing.T) {
	b := bottest.New(t, "[bot]\nmax_parts = 3", http.NotFoundHandler())
	for q, want := range map[string]int{"taf LROP": 4, "TAF": 4, "metar LROP": 3, "metar LROP full": 3, "ping": 3, "nosuch": 3} {
		if got := b.MaxParts(q); got != want {
			t.Errorf("MaxParts(%q) = %d, want %d", q, got, want)
		}
	}
	b = bottest.New(t, "[taf]\nmax_parts = 5", http.NotFoundHandler())
	if got := b.MaxParts("taf"); got != 5 {
		t.Errorf("taf.max_parts = 5: got %d", got)
	}
}
