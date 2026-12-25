package core

import (
	"testing"
	"time"
)

func TestUptime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Minute:           "5m",
		125 * time.Minute:         "2h5m",
		(26*60 + 3) * time.Minute: "1d2h",
	} {
		if got := Uptime(d); got != want {
			t.Errorf("%v: %s want %s", d, got, want)
		}
	}
}
