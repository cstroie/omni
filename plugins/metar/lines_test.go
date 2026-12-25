package metar

import (
	"strings"
	"testing"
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
	if got := lines(taf); strings.Join(got, "|") != strings.Join(want, "|") {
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
