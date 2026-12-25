// Package geo has pure-math helpers: Maidenhead locators, great-circle
// distance and bearing, sun rise/set and moon phase.
package geo

import (
	"errors"
	"math"
	"strings"
)

const (
	EarthRadiusKm = 6371.0088
	rad           = math.Pi / 180
)

// ToGrid returns the Maidenhead locator of a position with 4, 6 or 8 chars.
func ToGrid(lat, lon float64, chars int) string {
	lon += 180
	lat += 90
	lon = math.Min(math.Max(lon, 0), 359.9999999)
	lat = math.Min(math.Max(lat, 0), 179.9999999)
	b := []byte{
		byte('A' + int(lon/20)),
		byte('A' + int(lat/10)),
		byte('0' + int(math.Mod(lon, 20)/2)),
		byte('0' + int(math.Mod(lat, 10))),
	}
	if chars >= 6 {
		b = append(b,
			byte('a'+int(math.Mod(lon, 2)*12)),
			byte('a'+int(math.Mod(lat, 1)*24)))
	}
	if chars >= 8 {
		b = append(b,
			byte('0'+int(math.Mod(lon*120, 10))),
			byte('0'+int(math.Mod(lat*240, 10))))
	}
	return string(b)
}

// ErrGrid reports an invalid locator.
var ErrGrid = errors.New("invalid grid locator")

// IsGrid reports whether s is a valid 4, 6 or 8 character locator.
func IsGrid(s string) bool { _, _, err := FromGrid(s); return err == nil }

// FromGrid returns the centre of a 4, 6 or 8 character locator.
func FromGrid(s string) (lat, lon float64, err error) {
	s = strings.ToUpper(s)
	n := len(s)
	if n != 4 && n != 6 && n != 8 {
		return 0, 0, ErrGrid
	}
	in := func(c, lo, hi byte) bool { return c >= lo && c <= hi }
	if !in(s[0], 'A', 'R') || !in(s[1], 'A', 'R') || !in(s[2], '0', '9') || !in(s[3], '0', '9') {
		return 0, 0, ErrGrid
	}
	lon = float64(s[0]-'A')*20 + float64(s[2]-'0')*2 - 180
	lat = float64(s[1]-'A')*10 + float64(s[3]-'0') - 90
	w, h := 2.0, 1.0
	if n >= 6 {
		if !in(s[4], 'A', 'X') || !in(s[5], 'A', 'X') {
			return 0, 0, ErrGrid
		}
		w, h = 5.0/60, 2.5/60
		lon += float64(s[4]-'A') * w
		lat += float64(s[5]-'A') * h
	}
	if n == 8 {
		if !in(s[6], '0', '9') || !in(s[7], '0', '9') {
			return 0, 0, ErrGrid
		}
		w, h = w/10, h/10
		lon += float64(s[6]-'0') * w
		lat += float64(s[7]-'0') * h
	}
	return lat + h/2, lon + w/2, nil
}

// Distance returns the great-circle distance in km.
func Distance(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2 := lat1*rad, lat2*rad
	dp, dl := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * EarthRadiusKm * math.Asin(math.Min(1, math.Sqrt(a)))
}

// Bearing returns the initial great-circle bearing in degrees [0,360).
func Bearing(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2 := lat1*rad, lat2*rad
	dl := (lon2 - lon1) * rad
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	return math.Mod(math.Atan2(y, x)/rad+360, 360)
}

var points = [...]string{"N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE",
	"S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"}

// Compass returns the 16-point compass name of a bearing.
func Compass(deg float64) string {
	return points[int(math.Mod(deg+11.25+360, 360)/22.5)%16]
}
