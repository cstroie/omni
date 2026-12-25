package repeater

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cstroie/aprs/internal/bottest"
)

func TestRepeater(t *testing.T) {
	var hits atomic.Int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/hh":
			fmt.Fprint(w, `[
			{"callsign":"yo6kxp","latitude":45.62,"longitude":25.55,"city":"Brasov","mode":"FM","encode":"88.5","frequency":145650000,"offset":-600000,"operational":1},
			{"callsign":"YO6DMR","latitude":45.70,"longitude":25.60,"city":"Brasov","mode":"DMR","frequency":439050000,"offset":-7600000,"operational":1},
			{"callsign":"YO6OFF","latitude":45.65,"longitude":25.59,"city":"x","mode":"FM","frequency":145600000,"offset":-600000,"operational":0},
			{"callsign":"BAD","latitude":999,"longitude":25,"mode":"FM","frequency":145600000,"offset":0}]`)
		case "/rm":
			fmt.Fprint(w, `{"relais":[
			{"call":"YO6KXP","mode":"fm","rx":145.65,"tx":145.05,"lat":45.62,"lon":25.55,"qth":"Brasov"},
			{"call":"YO2YSF","mode":"C4FM","rx":430.1,"tx":439.5,"lat":0,"lon":0,"locator":"KN05pr","qth":"Timisoara","remarks":"CTCSS 71.9 Hz"}]}`)
		}
	})
	dir := t.TempDir()
	b := bottest.New(t, "[store]\ndir = "+dir+"\n[repeater]\nhearham_url = {{URL}}/hh\nrepeatermap_url = {{URL}}/rm", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	data.load(context.Background(), b)
	if n := len(data.snapshot()); n != 3 {
		t.Fatalf("loaded %d, want 3 (deduped, offline and bad dropped)", n)
	}
	for _, tc := range []struct{ q, want string }{
		{"rpt", "YO6KXP 145.65-0.6 T88.5 FM 5km SW Brasov"},
		{"rpt dmr", "YO6DMR 439.05-7.6 DMR 5km N Brasov"},
		{"rpt 70cm top2", "YO6DMR 439.05-7.6 DMR 5km N Brasov | YO2YSF 430.1+9.4 T71.9 C4FM"},
		{"rpt ysf", "YO2YSF 430.1+9.4 T71.9 C4FM"},
		{"rpt 6m", "No matching repeater"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q: %q", tc.q, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "repeaters.json")); err != nil {
		t.Error("cache not written:", err)
	}
	// Fresh in-memory data: no new download.
	n := hits.Load()
	data.load(context.Background(), b)
	if hits.Load() != n {
		t.Error("reloaded fresh data")
	}
	// New process: loads from disk, no download.
	data.set(nil, data.loaded.AddDate(0, 0, -5), "")
	data.load(context.Background(), b)
	if hits.Load() != n || len(data.snapshot()) != 3 {
		t.Error("disk cache not used")
	}
	if tone("CTCSS 123.0Hz") != "123" || tone("T67") != "67" || tone("none") != "" {
		t.Error("tone")
	}
}
