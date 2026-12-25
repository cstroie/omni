package ham

import "testing"

func TestBand(t *testing.T) {
	for khz, want := range map[float64]string{14074: "20m", 7035: "40m", 145500: "2m", 432100: "70cm", 9000: ""} {
		if got := Band(khz); got != want {
			t.Errorf("%v: %q", khz, got)
		}
	}
	if ParseBand("20") != "20m" || ParseBand("70CM") != "70cm" || ParseBand("21") != "" {
		t.Error("ParseBand")
	}
	if ParseMode("usb") != "SSB" || !ModeMatch("FT8", "DATA") || ModeMatch("CW", "DATA") || !ModeMatch("LSB", "SSB") {
		t.Error("modes")
	}
}
