package prop_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/prop"
)

const xmlData = `<?xml version="1.0" encoding="ISO-8859-1"?>
<solar><solardata><source url="http://www.hamqsl.com/solar.html">N0NBH</source>
<updated> 25 Dec 2026 1300 GMT</updated><solarflux>152</solarflux><aindex> 4</aindex><kindex>1</kindex>
<sunspots>64</sunspots><xray>B5.2</xray><solarwind>401.3</solarwind><geomagfield>QUIET</geomagfield>
<signalnoise>S0-S1</signalnoise><muf>NoRpt</muf>
<calculatedconditions>
<band name="80m-40m" time="day">Fair</band><band name="30m-20m" time="day">Good</band>
<band name="17m-15m" time="day">Good</band><band name="12m-10m" time="day">Fair</band>
<band name="80m-40m" time="night">Good</band><band name="30m-20m" time="night">Good</band>
<band name="17m-15m" time="night">Fair</band><band name="12m-10m" time="night">Poor</band>
</calculatedconditions>
<calculatedvhfconditions><phenomenon name="vhf-aurora" location="northern_hemi">Band Closed</phenomenon>
<phenomenon name="E-Skip" location="europe">Band Closed</phenomenon></calculatedvhfconditions>
</solardata></solar>`

func TestProp(t *testing.T) {
	today := time.Now().UTC().Format("2006-01-02")
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Format("2006-01-02")
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/solar":
			fmt.Fprint(w, xmlData)
		case "/kp/noaa-planetary-k-index.json":
			fmt.Fprintf(w, `[["time_tag","Kp","a_running","station_count"],
				["%s 06:00:00","2.33","9","8"],["%s 09:00:00","5.67","48","8"]]`, today, today)
		case "/kp/noaa-planetary-k-index-forecast.json":
			fmt.Fprintf(w, `[{"time_tag":"%sT00:00:00","kp":3.0,"observed":"observed"},
				{"time_tag":"%sT03:00:00","kp":4.33,"observed":"predicted"}]`, today, tomorrow)
		}
	})
	b := bottest.New(t, "[prop]\nurl = {{URL}}/solar\n[kp]\nurl = {{URL}}/kp", h)
	for _, tc := range []struct{ q, want string }{
		{"prop", "Prop 13:00Z SFI152 SN64 A4 K1 day/night: 80-40 F/G 30-20 G/G 17-15 G/F 12-10 F/P"},
		{"prop 20", "Prop 20m 13:00Z: day Good night Good. SFI152 SN64 A4 K1"},
		{"prop 160", "Prop 160m 13:00Z: day Fair night Good."},
		{"prop vhf", "VHF 13:00Z aurora northern hemi: band closed, e-skip europe: band closed"},
		{"prop 2m", "No HF prediction for 2m"},
		{"solar", "Solar 13:00Z: SFI152 SN64 A4 K1 Xray B5.2 wind 401.3km/s geomag quiet noise S0-S1"},
		{"kp", "Kp 5.7 G1 at "},
		{"kp", "Max: "},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q:\n got  %q\n want ~%q", tc.q, got, tc.want)
		}
	}
	if got := bottest.Ask(b, "YO6XXX-9", "kp"); !strings.Contains(got, " 4") {
		t.Errorf("forecast max missing: %q", got)
	}
}
