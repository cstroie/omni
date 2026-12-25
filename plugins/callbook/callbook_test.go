package callbook_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/omni/internal/bottest"
	_ "github.com/cstroie/omni/plugins/callbook"
)

func TestWhois(t *testing.T) {
	var lookups []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/callook/W1AW/json":
			fmt.Fprint(w, `{"status":"VALID","type":"CLUB","current":{"callsign":"W1AW","operClass":""},
				"name":"ARRL HQ OPERATORS CLUB","address":{"line1":"225 MAIN ST","line2":"NEWINGTON, CT 06111"},
				"location":{"gridsquare":"FN31pr"}}`)
		case strings.HasPrefix(r.URL.Path, "/callook/"):
			fmt.Fprint(w, `{"status":"INVALID"}`)
		case r.URL.Path == "/radioid/":
			switch q.Get("callsign") {
			case "W1AW":
				fmt.Fprint(w, `{"count":1,"results":[{"id":3109478,"fname":"ARRL","city":"Newington","country":"United States"}]}`)
			case "YO6ZZZ":
				fmt.Fprint(w, `{"count":1,"results":[{"id":2260999,"fname":"Ion","city":"Sibiu","country":"Romania"}]}`)
			default:
				fmt.Fprint(w, `{"count":0,"results":[]}`)
			}
		case strings.HasPrefix(r.URL.Path, "/v2/callbook/"):
			lookups = append(lookups, strings.TrimPrefix(r.URL.Path, "/v2/callbook/"))
			if strings.HasSuffix(r.URL.Path, "/YO6XXX") {
				fmt.Fprint(w, `{"callsign":"YO6XXX","nick":"Costin","qth":"Brasov","country":"Romania",
					"location":{"grid":"KN25TP"},"qsl":{"lotw":true,"eqsl":false}}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	})
	b := bottest.New(t, `
[callook]
url = {{URL}}/callook
[radioid]
url = {{URL}}/radioid/
[hamqth]
api_url = {{URL}}/v2
key = hqk_test
`, h)
	for _, tc := range []struct{ q, want string }{
		{"whois w1aw", "W1AW: Arrl Hq Operators Club Newington CT, USA FN31pr class club | DMR 3109478"},
		{"call YO6XXX-9", "YO6XXX: Costin Brasov, Romania KN25TP QSL LoTW"},
		{"whois YO6ZZZ", "YO6ZZZ: Ion Sibiu, Romania DMR 2260999"},
		{"whois YO6NONE", "No callbook data for YO6NONE"},
		{"whois paris", "PARIS is not a callsign"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); got != tc.want {
			t.Errorf("%q:\n got  %q\n want %q", tc.q, got, tc.want)
		}
	}
	for _, c := range lookups {
		if c == "W1AW" {
			t.Error("W1AW went to HamQTH: callook found it first")
		}
	}
}

func TestWhoisHamQTHKey(t *testing.T) {
	var auth []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v2/callbook/"):
			auth = append(auth, r.Header.Get("Authorization"))
			switch strings.TrimPrefix(r.URL.Path, "/v2/callbook/") {
			case "YO6XXX":
				fmt.Fprint(w, `{"callsign":"YO6XXX","nick":"Costin","name":"Costin Stroie","qth":"Brasov",
					"country":"Romania","location":{"lat":45.6,"lon":25.6,"grid":"KN25TP"},
					"qsl":{"via":"YO6ABC","bureau":true,"direct":null,"lotw":true,"eqsl":false}}`)
			case "YO6BAD":
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"status":401,"detail":"Invalid API key."}`)
			default:
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"status":404,"detail":"Callsign not found."}`)
			}
		case r.URL.Path == "/radioid/":
			fmt.Fprint(w, `{"count":0,"results":[]}`)
		}
	})
	b := bottest.New(t, `
[radioid]
url = {{URL}}/radioid/
[hamqth]
api_url = {{URL}}/v2/
key = hqk_test
`, h)
	for _, tc := range []struct{ q, want string }{
		{"whois YO6XXX-9", "YO6XXX: Costin Brasov, Romania KN25TP QSL LoTW card via YO6ABC"},
		{"whois YO6NONE", "No callbook data for YO6NONE"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); got != tc.want {
			t.Errorf("%q:\n got  %q\n want %q", tc.q, got, tc.want)
		}
	}
	if got := bottest.Ask(b, "YO6XXX-9", "whois YO6BAD"); !strings.Contains(got, "API key rejected") {
		t.Errorf("bad key: got %q", got)
	}
	for _, a := range auth {
		if a != "Bearer hqk_test" {
			t.Errorf("Authorization %q, want bearer key", a)
		}
	}
}
