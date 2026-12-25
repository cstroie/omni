package geo

import (
	"math"
	"testing"
	"time"
)

func TestGrid(t *testing.T) {
	if g := ToGrid(41.714775, -72.727260, 6); g != "FN31pr" {
		t.Error(g)
	}
	if g := ToGrid(45.652, 25.594, 6); g != "KN25tp" {
		t.Error(g)
	}
	if g := ToGrid(-34.9, 138.6, 4); g != "PF95" {
		t.Error(g)
	}
	lat, lon, err := FromGrid("FN31pr")
	if err != nil || math.Abs(lat-41.729) > 0.01 || math.Abs(lon+72.708) > 0.01 {
		t.Error(lat, lon, err)
	}
	for _, g := range []string{"FN31", "fn31PR", "KN25tp45"} {
		la, lo, err := FromGrid(g)
		if err != nil {
			t.Error(g, err)
		}
		if back := ToGrid(la, lo, len(g)); !equalFold(back, g) {
			t.Errorf("%s -> %s", g, back)
		}
	}
	for _, g := range []string{"", "FN3", "SN31", "FN31zz", "FN31pr4", "1234"} {
		if IsGrid(g) {
			t.Error("valid?", g)
		}
	}
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i]|0x20, b[i]|0x20
		if x != y {
			return false
		}
	}
	return true
}

func TestDistance(t *testing.T) {
	// Bucharest -> Brasov ~ 136 km, roughly NNW.
	d := Distance(44.4268, 26.1025, 45.6520, 25.5942)
	if math.Abs(d-142) > 6 {
		t.Error(d)
	}
	b := Bearing(44.4268, 26.1025, 45.6520, 25.5942)
	if c := Compass(b); c != "NNW" {
		t.Error(b, c)
	}
	if Compass(359) != "N" || Compass(90) != "E" {
		t.Error("compass")
	}
}

func TestSun(t *testing.T) {
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	rise, set, _, k := Sun(day, 45.652, 25.594) // Brasov
	if k != SunNormal {
		t.Fatal(k)
	}
	// Expected about 05:58Z and 14:41Z.
	wr := time.Date(2026, 12, 25, 5, 58, 0, 0, time.UTC)
	ws := time.Date(2026, 12, 25, 14, 41, 0, 0, time.UTC)
	if d := rise.Sub(wr); d.Abs() > 5*time.Minute {
		t.Errorf("rise %v", rise)
	}
	if d := set.Sub(ws); d.Abs() > 5*time.Minute {
		t.Errorf("set %v", set)
	}
	if _, _, _, k := Sun(day, 80, 0); k != SunAlwaysDown {
		t.Error("polar night")
	}
	if _, _, _, k := Sun(day, -80, 0); k != SunAlwaysUp {
		t.Error("polar day")
	}
}

func TestMoon(t *testing.T) {
	// Full moon 2024-01-25 17:54Z; new moon 2024-01-11 11:57Z.
	full := time.Date(2024, 1, 25, 17, 54, 0, 0, time.UTC)
	if il := MoonIllumination(full); il < 0.98 {
		t.Error("full illum", il)
	}
	if n := MoonPhaseName(full); n != "Full" {
		t.Error(n)
	}
	got := NextMoonPhase(time.Date(2024, 1, 20, 0, 0, 0, 0, time.UTC), 180)
	if d := got.Sub(full); d.Abs() > 8*time.Hour {
		t.Errorf("next full %v", got)
	}
	nw := NextMoonPhase(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), 0)
	want := time.Date(2024, 1, 11, 11, 57, 0, 0, time.UTC)
	if d := nw.Sub(want); d.Abs() > 8*time.Hour {
		t.Errorf("next new %v", nw)
	}
	if a := MoonAge(want.Add(24 * time.Hour)); math.Abs(a-1) > 0.5 {
		t.Error("age", a)
	}
}

func TestMoonRiseSet(t *testing.T) {
	// Brasov, 2024-01-25 (full moon). Reference from PyEphem:
	// rise 14:40:35Z, set 06:05:21Z.
	rise, set := MoonRiseSet(time.Date(2024, 1, 25, 0, 0, 0, 0, time.UTC), 45.65, 25.6)
	if rise.IsZero() || set.IsZero() {
		t.Fatalf("rise %v set %v", rise, set)
	}
	wr := time.Date(2024, 1, 25, 14, 40, 35, 0, time.UTC)
	ws := time.Date(2024, 1, 25, 6, 5, 21, 0, time.UTC)
	if d := rise.Sub(wr); d.Abs() > 5*time.Minute {
		t.Errorf("rise %v", rise)
	}
	if d := set.Sub(ws); d.Abs() > 5*time.Minute {
		t.Errorf("set %v", set)
	}
}
