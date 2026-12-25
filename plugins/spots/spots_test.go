package spots_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/bottest"
	_ "github.com/cstroie/omni/plugins/spots"
)

func ts(ago time.Duration) string { return time.Now().UTC().Add(-ago).Format("2006-01-02T15:04:05") }

func TestSpots(t *testing.T) {
	future := time.Now().UTC().Add(3 * time.Hour)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pota/spot/activator":
			fmt.Fprintf(w, `[
			{"activator":"N8VEM","frequency":"7235","mode":"SSB","reference":"US-1234","spotTime":"%s","latitude":40.0,"longitude":-83.0},
			{"activator":"YO6AAA","frequency":"14074","mode":"FT8","reference":"RO-0012","spotTime":"%s","latitude":45.5,"longitude":25.3},
			{"activator":"DL1ABC","frequency":"14062","mode":"CW","reference":"DE-0400","spotTime":"%s","latitude":50.0,"longitude":10.0}]`,
				ts(3*time.Minute), ts(10*time.Minute), ts(time.Minute))
		case "/pota/activation":
			fmt.Fprintf(w, `[{"activator":"k1abc","reference":"US-0001","startDate":"%s","startTime":"%s","frequencies":"14.285, 7.200"},
				{"activator":"old","reference":"US-0002","startDate":"2020-01-01","startTime":"00:00","frequencies":""}]`,
				future.Format("2006-01-02"), future.Format("15:04"))
		case "/pota/park/RO-0012":
			fmt.Fprint(w, `{"reference":"RO-0012","name":"Piatra Craiului","locationDesc":"RO-BV","grid6":"KN25qm","latitude":45.5,"longitude":25.3}`)
		case "/pota/park/US-9999":
			fmt.Fprint(w, `{}`)
		case "/sota/spots/50/all":
			fmt.Fprintf(w, `[{"timeStamp":"%s","activatorCallsign":"KE6TH","associationCode":"W6","summitCode":"IN-015","frequency":"14.271","mode":"ssb"},
				{"timeStamp":"%s","activatorCallsign":"JP3DGT/3","associationCode":"JA","summitCode":"KT-014","frequency":"430.03","mode":"cw"}]`,
				ts(2*time.Minute), ts(20*time.Minute))
		case "/sota/alerts/24":
			fmt.Fprintf(w, `[{"dateActivated":"%s","activatingCallsign":"G4OBK","associationCode":"G","summitCode":"LD-001","frequency":"7.032-cw, 14.062-cw"}]`,
				future.Format("2006-01-02T15:04:05"))
		case "/sota/summits/YO/BV-001":
			fmt.Fprint(w, `{"summitCode":"YO/BV-001","name":"Vârful Omu","altM":2505,"locator":"KN25ql","points":10,"latitude":45.44,"longitude":25.45,"activationCount":42}`)
		case "/dx":
			fmt.Fprintf(w, `[{"de_call":"G4XYZ","dx_call":"VP8ABC","frequency":14025.0,"time":"%s","info":"CW 599"},
				{"de_call":"K1AA","dx_call":"3Y0J","frequency":7074.5,"time":"%s","info":"tnx"}]`, ts(time.Minute), ts(5*time.Minute))
		default:
			http.NotFound(w, r)
		}
	})
	b := bottest.New(t, "[pota]\nurl = {{URL}}/pota\n[sota]\nurl = {{URL}}/sota\n[dx]\nurl = {{URL}}/dx", h)
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	for _, tc := range []struct{ q, want string }{
		{"pota", "DL1ABC DE-0400 14062 CW 1m; N8VEM US-1234 7235 SSB 3m | YO6AAA RO-0012"},
		{"pota 20m", "DL1ABC DE-0400 14062 CW 1m; YO6AAA RO-0012 14074 FT8 10m"},
		{"pota ft8", "YO6AAA RO-0012 14074 FT8 10m"},
		{"pota data", "YO6AAA RO-0012 14074 FT8"},
		{"pota near top1", "YO6AAA RO-0012 14074 FT8 28km 10m"},
		{"pota n8vem", "N8VEM US-1234 7235 SSB 3m"},
		{"pota 6m", "No POTA spots match"},
		{"pota alerts", "K1ABC US-0001 " + future.Format("02 15:04Z") + " 14.285"},
		{"pota ro-0012", "RO-0012 Piatra Craiului, RO-BV KN25qm 28km SW"},
		{"pota US-9999", "No POTA park US-9999"},
		{"sota", "KE6TH W6/IN-015 14271 SSB 2m; JP3DGT/3 JA/KT-014 430.03 CW 20m"},
		{"sota 70cm", "JP3DGT/3 JA/KT-014 430.03 CW"},
		{"sota alerts", "G4OBK G/LD-001 " + future.Format("02 15:04Z") + " 7.032-cw"},
		{"sota yo/bv-001", "YO/BV-001 Varful Omu 2505m 10pt KN25ql act 42 26km SSW"},
		{"dx", "VP8ABC 14025 CW 1m; 3Y0J 7074.5 FT8 5m"},
		{"dx 40", "3Y0J 7074.5 FT8 5m"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q:\n got  %q\n want ~%q", tc.q, got, tc.want)
		}
	}
}
