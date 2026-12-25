package core_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/aprs/internal/bottest"
	_ "github.com/cstroie/aprs/plugins/core"
	_ "github.com/cstroie/aprs/plugins/where"
)

func TestSetAndM8b(t *testing.T) {
	b := bottest.New(t, "", http.NotFoundHandler())
	if got := bottest.Ask(b, "YO6AAA-9", "grid"); !strings.Contains(got, "set home") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA-9", "set home KN25tp"); got != "Prefs: units default, home KN25tp" {
		t.Error(got)
	}
	// Any SSID of the same base call uses it.
	if got := bottest.Ask(b, "YO6AAA-7", "grid"); !strings.Contains(got, "KN25tp") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA", "set units imperial"); got != "Prefs: units imperial, home KN25tp" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA", "set units kelvin"); !strings.Contains(got, "metric or imperial") {
		t.Error(got)
	}
	bottest.Ask(b, "YO6AAA", "set home off")
	bottest.Ask(b, "YO6AAA", "set units default")
	if got := bottest.Ask(b, "YO6AAA", "set"); got != "Prefs: units default, home none" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA", "m8b will 10m open?"); !strings.HasSuffix(got, ".") && !strings.HasSuffix(got, "again.") {
		t.Error(got)
	}
}
