package sat

import (
	"math"
	"time"
)

// Observer is a ground station (degrees, km).
type Observer struct{ Lat, Lon, Alt float64 }

func (o Observer) ecef() Vec {
	const a, f = 6378.137, 1 / 298.257223563
	e2 := f * (2 - f)
	la, lo := o.Lat*deg2rad, o.Lon*deg2rad
	n := a / math.Sqrt(1-e2*math.Sin(la)*math.Sin(la))
	return Vec{(n + o.Alt) * math.Cos(la) * math.Cos(lo), (n + o.Alt) * math.Cos(la) * math.Sin(lo),
		(n*(1-e2) + o.Alt) * math.Sin(la)}
}

// toECEF rotates an inertial (TEME) vector by Greenwich sidereal time.
func toECEF(r Vec, t time.Time) Vec {
	g := gmst(julian(t))
	c, s := math.Cos(g), math.Sin(g)
	return Vec{c*r[0] + s*r[1], -s*r[0] + c*r[1], r[2]}
}

// lookECEF returns azimuth and elevation (deg) and range (km) of an
// Earth-fixed point p from o.
func (o Observer) lookECEF(p Vec) (az, el, rng float64) {
	ob := o.ecef()
	d := Vec{p[0] - ob[0], p[1] - ob[1], p[2] - ob[2]}
	la, lo := o.Lat*deg2rad, o.Lon*deg2rad
	sl, cl, so, co := math.Sin(la), math.Cos(la), math.Sin(lo), math.Cos(lo)
	south := sl*co*d[0] + sl*so*d[1] - cl*d[2]
	east := -so*d[0] + co*d[1]
	up := cl*co*d[0] + cl*so*d[1] + sl*d[2]
	rng = math.Sqrt(d[0]*d[0] + d[1]*d[1] + d[2]*d[2])
	el = math.Asin(up/rng) / deg2rad
	az = math.Atan2(east, -south) / deg2rad
	if az < 0 {
		az += 360
	}
	return
}

// Look returns azimuth, elevation (deg) and range (km) of s at t.
func (s *Sat) Look(o Observer, t time.Time) (az, el, rng float64, err error) {
	r, _, err := s.At(t)
	if err != nil {
		return 0, 0, 0, err
	}
	az, el, rng = o.lookECEF(toECEF(r, t))
	return
}

// SubPoint returns the latitude and longitude (deg, spherical) and
// altitude (km) under the satellite.
func (s *Sat) SubPoint(t time.Time) (lat, lon, alt float64, err error) {
	r, _, err := s.At(t)
	if err != nil {
		return 0, 0, 0, err
	}
	p := toECEF(r, t)
	d := math.Sqrt(p[0]*p[0] + p[1]*p[1] + p[2]*p[2])
	return math.Asin(p[2]/d) / deg2rad, math.Atan2(p[1], p[0]) / deg2rad, d - re, nil
}

// sunECI returns the Sun's position (km, inertial, low precision).
func sunECI(t time.Time) Vec {
	n := julian(t) - 2451545.0
	L := math.Mod(280.460+0.9856474*n, 360) * deg2rad
	g := math.Mod(357.528+0.9856003*n, 360) * deg2rad
	lam := L + (1.915*math.Sin(g)+0.020*math.Sin(2*g))*deg2rad
	eps := (23.439 - 0.0000004*n) * deg2rad
	R := (1.00014 - 0.01671*math.Cos(g) - 0.00014*math.Cos(2*g)) * 149597870.7
	return Vec{R * math.Cos(lam), R * math.Cos(eps) * math.Sin(lam), R * math.Sin(eps) * math.Sin(lam)}
}

// SunElevation returns the Sun's elevation (deg) for o at t.
func SunElevation(o Observer, t time.Time) float64 {
	_, el, _ := o.lookECEF(toECEF(sunECI(t), t))
	return el
}

// Sunlit reports whether s is outside the Earth's (cylindrical) shadow.
func (s *Sat) Sunlit(t time.Time) bool {
	r, _, err := s.At(t)
	if err != nil {
		return false
	}
	sun := sunECI(t)
	sl := math.Sqrt(sun[0]*sun[0] + sun[1]*sun[1] + sun[2]*sun[2])
	dot := (r[0]*sun[0] + r[1]*sun[1] + r[2]*sun[2]) / sl
	if dot > 0 {
		return true
	}
	perp2 := r[0]*r[0] + r[1]*r[1] + r[2]*r[2] - dot*dot
	return perp2 > re*re
}

// Pass is one pass above the horizon.
type Pass struct {
	AOS, TCA, LOS     time.Time
	AOSAz, LOSAz, Max float64 // deg
	Visible           bool    // sunlit while the observer is in darkness
}

// Passes returns passes starting within d after from with a maximum
// elevation of at least minEl degrees, at most n of them.
func (s *Sat) Passes(o Observer, from time.Time, d time.Duration, minEl float64, n int) []Pass {
	el := func(t time.Time) float64 {
		_, e, _, err := s.Look(o, t)
		if err != nil {
			return -90
		}
		return e
	}
	// edge refines a horizon crossing between a (below/above) and b.
	edge := func(a, b time.Time) time.Time {
		up := el(a) > 0
		for b.Sub(a) > time.Second {
			m := a.Add(b.Sub(a) / 2)
			if (el(m) > 0) == up {
				a = m
			} else {
				b = m
			}
		}
		return b
	}
	var out []Pass
	step := time.Minute
	end := from.Add(d)
	t := from
	prev := el(t)
	if prev > 0 { // in a pass now: start from its beginning
		for prev > 0 && from.Sub(t) < 30*time.Minute {
			t = t.Add(-step)
			prev = el(t)
		}
	}
	for t.Before(end) && len(out) < n {
		nt := t.Add(step)
		cur := el(nt)
		if prev <= 0 && cur > 0 {
			p := Pass{AOS: edge(t, nt)}
			// Walk to LOS, tracking the maximum.
			u := p.AOS
			p.Max = -90
			for i := 0; i < 360; i++ { // at most 60 min
				e := el(u)
				if e > p.Max {
					p.Max, p.TCA = e, u
				}
				if e <= 0 && u.After(p.AOS) {
					p.LOS = edge(u.Add(-10*time.Second), u)
					break
				}
				if !p.Visible && e > 0 && s.Sunlit(u) && SunElevation(o, u) < -6 {
					p.Visible = true
				}
				u = u.Add(10 * time.Second)
			}
			if p.LOS.IsZero() {
				p.LOS = u
			}
			p.AOSAz, _, _, _ = s.Look(o, p.AOS)
			p.LOSAz, _, _, _ = s.Look(o, p.LOS)
			if p.Max >= minEl && !p.LOS.Before(from) {
				out = append(out, p)
			}
			t, prev = p.LOS, el(p.LOS)
			continue
		}
		t, prev = nt, cur
	}
	return out
}
