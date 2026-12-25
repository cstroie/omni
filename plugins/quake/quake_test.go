package quake_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/quake"
)

func TestQuake(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("minmagnitude") == "6" {
			if q.Get("latitude") != "" {
				t.Error("big should be worldwide")
			}
			fmt.Fprint(w, `{"features":[]}`)
			return
		}
		if q.Get("latitude") != "45.652" || q.Get("maxradiuskm") != "1000" || q.Get("limit") != "2" {
			t.Errorf("query %v", q)
		}
		fmt.Fprintf(w, `{"features":[{"properties":{"mag":4.2,"place":"23 km SSW of Nehoiu, Romania","time":%d},
			"geometry":{"coordinates":[26.2,45.25,130.5]}}]}`, time.Now().Add(-2*time.Hour).UnixMilli())
	})
	b := bottest.New(t, "[quake]\nurl = {{URL}}", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	if got := bottest.Ask(b, "YO6XXX-9", "quake"); got != "M4.2 23 km SSW of Nehoiu, Romania 2h ago 130km deep, 65km SE" {
		t.Errorf("%q", got)
	}
	if got := bottest.Ask(b, "YO6XXX-9", "quake big"); !strings.Contains(got, "No M6+") {
		t.Errorf("%q", got)
	}
}
