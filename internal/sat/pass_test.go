package sat

import (
	"math"
	"testing"
	"time"
)

// Reference passes from PyEphem 4.2 (pressure 0, horizon 0) for Brasov.
var refPasses = []struct {
	aos, tca, los string
	max           float64
}{
	{"02:04:40", "02:09:40", "02:14:42", 22.0},
	{"03:40:45", "03:46:10", "03:51:36", 64.7},
	{"05:18:05", "05:23:19", "05:28:33", 28.5},
	{"06:55:17", "07:00:37", "07:05:57", 36.7},
	{"08:32:06", "08:37:30", "08:42:52", 55.8},
	{"10:09:33", "10:13:35", "10:17:38", 8.3},
}

func TestPasses(t *testing.T) {
	l := testTLE["25544"]
	tle, _ := ParseTLE("ISS", l[0], l[1])
	s, err := New(tle)
	if err != nil {
		t.Fatal(err)
	}
	o := Observer{45.652, 25.59417, 0.6}
	from := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	ps := s.Passes(o, from, 24*time.Hour, 0, 6)
	if len(ps) != len(refPasses) {
		t.Fatalf("%d passes", len(ps))
	}
	at := func(hms string) time.Time {
		x, _ := time.Parse("15:04:05", hms)
		return time.Date(2026, 12, 25, x.Hour(), x.Minute(), x.Second(), 0, time.UTC)
	}
	near := func(a, b time.Time, tol time.Duration) bool { d := a.Sub(b); return d < tol && d > -tol }
	for i, r := range refPasses {
		p := ps[i]
		if !near(p.AOS, at(r.aos), 20*time.Second) || !near(p.LOS, at(r.los), 20*time.Second) ||
			!near(p.TCA, at(r.tca), 20*time.Second) || math.Abs(p.Max-r.max) > 0.5 {
			t.Errorf("pass %d: %s %s %s %.1f, want %+v", i, p.AOS.Format("15:04:05"), p.TCA.Format("15:04:05"),
				p.LOS.Format("15:04:05"), p.Max, r)
		}
	}
	if ps := s.Passes(o, from, 24*time.Hour, 30, 10); len(ps) != 3 {
		t.Errorf("minEl filter: %d", len(ps))
	}
	if e := SunElevation(o, time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)); math.Abs(e+34.20) > 0.3 {
		t.Errorf("sun elevation %.2f", e)
	}
}

func TestVisible(t *testing.T) {
	l := testTLE["25544"]
	tle, _ := ParseTLE("ISS", l[0], l[1])
	s, _ := New(tle)
	o := Observer{45.652, 25.59417, 0.6}
	from := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	var vis []string
	for _, p := range s.Passes(o, from, 24*time.Hour, 0, 10) {
		if p.Visible {
			vis = append(vis, p.AOS.Format("15:04"))
		}
	}
	// PyEphem (10 s steps): sunlit, above the horizon, Sun below -6 deg
	// at 02:14, 03:47-03:51 and 05:20-05:22.
	if len(vis) != 3 || vis[0] != "02:04" || vis[1] != "03:40" || vis[2] != "05:18" {
		t.Errorf("visible passes %v", vis)
	}
}
