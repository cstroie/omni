package where_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/omni/internal/bottest"
	_ "github.com/cstroie/omni/plugins/where"
)

func TestWhere(t *testing.T) {
	b := bottest.New(t, "", http.NotFoundHandler())
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-home")
	bottest.Heard(t, b, "YO6AAA>APRS:=4426.00N/02606.00E-bucuresti")
	bottest.Heard(t, b, "YO6MOB>453Y12:`5?]\x1fOl>//A=000150") // Mic-E 35kn, 180deg

	for _, tc := range []struct{ q, want string }{
		{"where", "YO6XXX-9 KN25tp 45.6520,25.5942"},
		{"where yo6aaa", "SSE of you"},
		{"where YO6NONE", "No position for YO6NONE"},
		{"dist yo6aaa", "YO6XXX-9 KN25tp > YO6AAA KN34"},
		{"dist KN34 from KN25", "KN25 > KN34"},
		{"grid", "YO6XXX-9: KN25tp"},
		{"grid 45.5,-73.6", "FN35"},
		{"sun", "Sun KN25tp"},
		{"moon", "Moon: "},
		{"riseset", "RiseSet KN25tp"},
		{"moonrise KN25", " moon rise "},
		{"where", "home"},
		{"whereami", "YO6XXX-9 KN25tp"},
		{"track", "stationary"},
		{"track yo6mob", "65km/h crs 180 alt 46m"},
		{"track yo6mob imp", "40mph crs 180 alt 150ft"},
		{"bearing yo6aaa", "deg SSE"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q: got %q want ~%q", tc.q, got, tc.want)
		}
	}
	if got := bottest.Ask(b, "YO6ZZZ", "sun"); !strings.Contains(got, "no position for YO6ZZZ") {
		t.Errorf("unknown sender: %q", got)
	}
}
