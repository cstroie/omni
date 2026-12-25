package when

import (
	"testing"
	"time"
)

func TestWord(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC) // Friday
	for w, want := range map[string]int{"today": 0, "tomorrow": 1, "fri": 0, "Saturday": 1, "sun": 2, "thu": 6, "3d": 3, "0d": 0} {
		got, ok := Word(w, now)
		if !ok || got.Days != want {
			t.Errorf("%s: %+v %v", w, got, ok)
		}
	}
	if w, _ := Word("tonight", now); !w.Night || w.Days != 0 {
		t.Error("tonight")
	}
	for _, w := range []string{"8d", "paris", "", "d"} {
		if _, ok := Word(w, now); ok {
			t.Error("accepted", w)
		}
	}
	w, rest := Extract([]string{"paris", "fr", "monday"}, now)
	if w.Days != 3 || len(rest) != 2 || rest[1] != "fr" {
		t.Error(w, rest)
	}
	if w.Label(now) != "Mon 28" {
		t.Error(w.Label(now))
	}
	if _, rest := Extract([]string{"kn25"}, now); len(rest) != 1 {
		t.Error("no date")
	}
}
