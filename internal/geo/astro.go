package geo

import (
	"math"
	"time"
)

const j2000 = 2451545.0

func julian(t time.Time) float64 { return float64(t.Unix())/86400 + 2440587.5 }

func fromJulian(j float64) time.Time {
	return time.Unix(0, int64((j-2440587.5)*86400*1e9)).UTC()
}

// SunEvent kinds.
const (
	SunNormal = iota
	SunAlwaysUp
	SunAlwaysDown
)

// Sun returns UTC sunrise and sunset for the UTC day containing t, at a
// position (east longitude positive). Accuracy is about a minute.
// kind is SunAlwaysUp/SunAlwaysDown in polar day/night.
func Sun(t time.Time, lat, lon float64) (rise, set, noon time.Time, kind int) {
	d := time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC)
	n := math.Round(julian(d) - j2000 + 0.0008)
	js := n - lon/360
	m := math.Mod(357.5291+0.98560028*js, 360)
	mr := m * rad
	c := 1.9148*math.Sin(mr) + 0.02*math.Sin(2*mr) + 0.0003*math.Sin(3*mr)
	l := math.Mod(m+c+180+102.9372, 360) * rad
	jt := j2000 + js + 0.0053*math.Sin(mr) - 0.0069*math.Sin(2*l)
	sd := math.Sin(l) * math.Sin(23.4397*rad)
	cd := math.Cos(math.Asin(sd))
	cw := (math.Sin(-0.833*rad) - math.Sin(lat*rad)*sd) / (math.Cos(lat*rad) * cd)
	noon = fromJulian(jt)
	switch {
	case cw > 1:
		return noon, noon, noon, SunAlwaysDown
	case cw < -1:
		return noon, noon, noon, SunAlwaysUp
	}
	w := math.Acos(cw) / rad
	return fromJulian(jt - w/360), fromJulian(jt + w/360), noon, SunNormal
}

// SynodicMonth is the mean lunation length in days.
const SynodicMonth = 29.530588853

// MoonAge returns days since the last new moon (mean, with the main
// periodic corrections; error well under a day).
func MoonAge(t time.Time) float64 {
	return math.Mod(moonPhaseAngle(t)/360*SynodicMonth+SynodicMonth, SynodicMonth)
}

// moonPhaseAngle is the Moon-Sun elongation in degrees [0,360).
func moonPhaseAngle(t time.Time) float64 {
	d := julian(t) - j2000
	// Low-precision ephemeris (Meeus ch. 47/25 truncated).
	ls := math.Mod(280.460+0.9856474*d, 360)       // sun mean longitude
	ms := math.Mod(357.528+0.9856003*d, 360) * rad // sun mean anomaly
	sunLon := ls + 1.915*math.Sin(ms) + 0.020*math.Sin(2*ms)
	lm := math.Mod(218.316+13.176396*d, 360)       // moon mean longitude
	mm := math.Mod(134.963+13.064993*d, 360) * rad // moon mean anomaly
	dm := math.Mod(297.850+12.190749*d, 360) * rad // mean elongation
	moonLon := lm + 6.289*math.Sin(mm) - 1.274*math.Sin(mm-2*dm) + 0.658*math.Sin(2*dm) -
		0.186*math.Sin(ms) + 0.214*math.Sin(2*mm)
	return math.Mod(moonLon-sunLon+720, 360)
}

// MoonIllumination returns the illuminated fraction [0,1].
func MoonIllumination(t time.Time) float64 {
	return (1 - math.Cos(moonPhaseAngle(t)*rad)) / 2
}

// MoonPhaseName returns one of eight phase names.
func MoonPhaseName(t time.Time) string {
	names := [...]string{"New", "Waxing crescent", "First quarter", "Waxing gibbous",
		"Full", "Waning gibbous", "Last quarter", "Waning crescent"}
	a := moonPhaseAngle(t)
	return names[int(math.Mod(a+22.5, 360)/45)%8]
}

// NextMoonPhase finds the next time after t the elongation reaches
// target degrees (0 new, 90 first quarter, 180 full, 270 last quarter).
func NextMoonPhase(t time.Time, target float64) time.Time {
	diff := func(x time.Time) float64 {
		return math.Mod(moonPhaseAngle(x)-target+540, 360) - 180 // (-180,180]
	}
	// Step forward hourly-ish until sign change from - to +, then bisect.
	step := 6 * time.Hour
	a := t
	da := diff(a)
	for i := 0; i < 4*31; i++ {
		b := a.Add(step)
		db := diff(b)
		if da < 0 && db >= 0 && db-da < 90 {
			for j := 0; j < 30; j++ {
				m := a.Add(b.Sub(a) / 2)
				if diff(m) < 0 {
					a = m
				} else {
					b = m
				}
			}
			return b
		}
		a, da = b, db
	}
	return time.Time{}
}
