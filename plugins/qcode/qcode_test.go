package qcode_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cstroie/omni/internal/bottest"
	_ "github.com/cstroie/omni/plugins/qcode"
)

func TestQcode(t *testing.T) {
	b := bottest.New(t, "", http.NotFoundHandler())
	if got := bottest.Ask(b, "X", "q qth qsl? qzz"); got != "QTH: location; QSL: acknowledge receipt; QZZ: unknown" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "X", "qcode"); !strings.HasPrefix(got, "Q-codes: QNC QNI QRA") {
		t.Error(got)
	}
}
