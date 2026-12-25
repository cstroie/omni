package callbook_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/callbook"
)

func TestWhois(t *testing.T) {
	logins := 0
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
		case r.URL.Path == "/hamqth":
			if q.Get("u") != "" {
				logins++
				fmt.Fprint(w, `<HamQTH><session><session_id>SID1</session_id></session></HamQTH>`)
				return
			}
			if q.Get("callsign") == "YO6XXX" {
				fmt.Fprint(w, `<HamQTH><search><callsign>yo6xxx</callsign><nick>Costin</nick><qth>Brasov</qth>
					<country>Romania</country><grid>KN25TP</grid><lotw>Y</lotw><eqsl>N</eqsl></search></HamQTH>`)
				return
			}
			fmt.Fprint(w, `<HamQTH><session><error>Callsign not found</error></session></HamQTH>`)
		}
	})
	b := bottest.New(t, `
[callook]
url = {{URL}}/callook
[radioid]
url = {{URL}}/radioid/
[hamqth]
url = {{URL}}/hamqth
user = test
password = secret
`, h)
	for _, tc := range []struct{ q, want string }{
		{"whois w1aw", "W1AW: Arrl Hq Operators Club Newington CT, USA FN31pr class club DMR 3109478"},
		{"call YO6XXX-9", "YO6XXX: Costin Brasov, Romania KN25TP QSL LoTW"},
		{"whois YO6ZZZ", "YO6ZZZ: Ion Sibiu, Romania DMR 2260999"},
		{"whois YO6NONE", "No callbook data for YO6NONE"},
		{"whois paris", "PARIS is not a callsign"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); got != tc.want {
			t.Errorf("%q:\n got  %q\n want %q", tc.q, got, tc.want)
		}
	}
	if logins != 1 {
		t.Errorf("hamqth logins %d, want 1 (session reuse)", logins)
	}
}
