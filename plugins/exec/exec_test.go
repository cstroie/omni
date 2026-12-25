package exec_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/exec"
)

func TestExec(t *testing.T) {
	conf := `[exec.echo]
cmd = /bin/echo hi
aliases = e
help = echo: says hi
[exec.env]
cmd = /usr/bin/env
args = false
[exec.slow]
cmd = /bin/sleep 5
timeout = 200ms
[exec.ping]
cmd = /bin/echo shadow
`
	b := bottest.New(t, conf, http.NotFoundHandler())
	bottest.Heard(t, b, "YO6XXX-9>APRS:=4539.12N/02535.65E-")
	for _, tc := range []struct{ q, want string }{
		{"echo there --rm", "hi there rm"},
		{"e x", "hi x"},
		{"env ignored", "OMNI_FROM=YO6XXX-9"},
		{"env", "OMNI_LAT=45.65200"},
		{"slow", "slow: error: timed out"},
		{"? echo", "echo: says hi"},
	} {
		if got := bottest.Ask(b, "YO6XXX-9", tc.q); !strings.Contains(got, tc.want) {
			t.Errorf("%q: %q", tc.q, got)
		}
	}
}
