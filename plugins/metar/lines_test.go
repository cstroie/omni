package metar

import (
	"strings"
	"testing"
	"time"
)

func TestLines(t *testing.T) {
	taf := "TAF LROP 251100Z 2512/2612 VRB04KT 9999 SCT015 OVC045 TEMPO 2512/2514 5000 -RA BR " +
		"BECMG 2514/2516 3000 RA BR BKN010 OVC030 PROB30 TEMPO 2603/2605 1500 -RADZ BKN002 FM260800 24010KT CAVOK"
	want := []string{
		"TAF LROP 251100Z 2512/2612 VRB04KT 9999 SCT015 OVC045",
		"TEMPO 2512/2514 5000 -RA BR",
		"BECMG 2514/2516 3000 RA BR BKN010 OVC030",
		"PROB30 TEMPO 2603/2605 1500 -RADZ BKN002 FM260800 24010KT CAVOK",
	}
	if got := linesAt(taf, time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("TAF:\n got  %q\n want %q", got, want)
	}
	m := "65km SE: LROP 251530Z 24003KT 9999 -DZRA SCT020 OVC045 07/07 Q1017 NOSIG"
	if got := lines(m); len(got) != 2 || got[1] != "NOSIG" {
		t.Errorf("METAR: %q", got)
	}
	if got := lines("LROP 251500Z 24004KT 9000 -RA BKN039 OVC045 07/07 Q1016 NOSIG"); len(got) != 1 {
		t.Errorf("short METAR split: %q", got)
	}
}

func TestLinesDropsEnded(t *testing.T) {
	taf := "TAF LROP 251100Z 2512/2612 VRB04KT 9999 SCT015 OVC045 TEMPO 2512/2514 5000 -RA BR " +
		"BECMG 2514/2516 3000 RA BR BKN010 OVC030 BECMG 2603/2605 1500 -RADZ BKN002 OVC010 " +
		"BECMG 2606/2608 3000 NSW BKN010 OVC020"
	now := time.Date(2026, 12, 25, 15, 40, 0, 0, time.UTC)
	// TEMPO 12-14Z is over; BECMG 14-16Z stays (its conditions now hold).
	want := []string{
		"TAF LROP 251100Z 2512/2612 VRB04KT 9999 SCT015 OVC045",
		"BECMG 2514/2516 3000 RA BR BKN010 OVC030",
		"BECMG 2603/2605 1500 -RADZ BKN002 OVC010",
		"BECMG 2606/2608 3000 NSW BKN010 OVC020",
	}
	if got := linesAt(taf, now); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	// Before 14Z the TEMPO is still on, and short groups share a message.
	early := time.Date(2026, 12, 25, 12, 30, 0, 0, time.UTC)
	if got := linesAt(taf, early); len(got) != 5 || got[1] != "TEMPO 2512/2514 5000 -RA BR" {
		t.Errorf("early: %q", got)
	}
	// FM groups: the first is replaced once the second has started.
	fm := "TAF EGLL 251100Z 2512/2618 24010KT 9999 BKN030 FM251500 26012KT CAVOK FM260300 30008KT 8000 -RA"
	if got := linesAt(fm, time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)); len(got) != 2 ||
		got[1] != "FM260300 30008KT 8000 -RA" || strings.Contains(strings.Join(got, " "), "FM251500") {
		t.Errorf("FM: %q", got)
	}
	// A TAF across a month end (now Jan 1, period from Dec 31).
	nye := "TAF LROP 311700Z 3118/0124 VRB03KT CAVOK TEMPO 3118/3122 BR BECMG 0106/0108 BKN010"
	if got := linesAt(nye, time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)); strings.Contains(strings.Join(got, " "), "TEMPO") {
		t.Errorf("month end: %q", got)
	}
}

func TestLinesLongMETAR(t *testing.T) {
	m := "186km NNE: LRBV 251200Z 27010KT 9999 FEW030 SCT100 BKN200 02/M03 Q1018"
	want := []string{"186km NNE: LRBV 251200Z 27010KT 9999 FEW030 SCT100 BKN200", "02/M03 Q1018"}
	if got := lines(m); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	// With a trend, the temperature half shares a message with it.
	if got := lines(m + " NOSIG"); len(got) != 2 || got[1] != "02/M03 Q1018 NOSIG" {
		t.Errorf("trend: %q", got)
	}
}
