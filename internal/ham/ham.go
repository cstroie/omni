// Package ham has amateur-radio helpers: bands and modes.
package ham

import (
	"strings"
)

type band struct {
	name   string
	lo, hi float64 // kHz
}

var bands = []band{
	{"2200m", 135.7, 137.8}, {"630m", 472, 479}, {"160m", 1800, 2000}, {"80m", 3500, 4000},
	{"60m", 5250, 5450}, {"40m", 7000, 7300}, {"30m", 10100, 10150}, {"20m", 14000, 14350},
	{"17m", 18068, 18168}, {"15m", 21000, 21450}, {"12m", 24890, 24990}, {"10m", 28000, 29700},
	{"6m", 50000, 54000}, {"4m", 70000, 71000}, {"2m", 144000, 148000}, {"1.25m", 219000, 225000},
	{"70cm", 420000, 450000}, {"23cm", 1240000, 1300000}, {"13cm", 2300000, 2450000},
}

// Band returns the band name for a frequency in kHz, or "".
func Band(khz float64) string {
	for _, b := range bands {
		if khz >= b.lo && khz <= b.hi {
			return b.name
		}
	}
	return ""
}

// ParseBand normalises "20", "20m", "70CM" to a band name, or "".
func ParseBand(s string) string {
	s = strings.ToLower(s)
	if !strings.HasSuffix(s, "m") {
		s += "m"
	}
	for _, b := range bands {
		if b.name == s {
			return s
		}
	}
	return ""
}

var modes = map[string]string{
	"cw": "CW", "ssb": "SSB", "usb": "SSB", "lsb": "SSB", "fm": "FM", "am": "AM",
	"ft8": "FT8", "ft4": "FT4", "rtty": "RTTY", "psk": "PSK", "psk31": "PSK", "js8": "JS8",
	"data": "DATA", "digi": "DATA", "dmr": "DMR", "c4fm": "C4FM", "ysf": "C4FM", "fusion": "C4FM", "dstar": "DSTAR", "d-star": "DSTAR",
}

// ParseMode normalises a mode name, or returns "".
func ParseMode(s string) string { return modes[strings.ToLower(s)] }

// ModeMatch reports whether a spot mode matches a wanted mode.
// DATA matches any digital mode.
func ModeMatch(spot, want string) bool {
	spot = strings.ToUpper(spot)
	if want == "DATA" {
		switch spot {
		case "CW", "SSB", "USB", "LSB", "FM", "AM", "":
			return false
		}
		return true
	}
	if want == "SSB" {
		return spot == "SSB" || spot == "USB" || spot == "LSB"
	}
	return spot == want
}
