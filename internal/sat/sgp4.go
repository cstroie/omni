// Package sat propagates satellite orbits (SGP4, near-Earth) from
// two-line element sets and predicts passes over an observer.
//
// The SGP4 code follows Vallado et al., "Revisiting Spacetrack Report #3"
// (AIAA 2006-6753), WGS-72 constants, near-Earth branch only: orbits with
// periods of 225 minutes or more (deep space) are rejected.
package sat

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	mu      = 398600.8
	re      = 6378.135 // km
	j2      = 0.001082616
	j3      = -0.00000253881
	j4      = -0.00000165597
	j3oj2   = j3 / j2
	x2o3    = 2.0 / 3.0
	twoPi   = 2 * math.Pi
	deg2rad = math.Pi / 180
)

var xke = 60.0 / math.Sqrt(re*re*re/mu)

// ErrDeepSpace is returned for orbits SGP4 near-Earth cannot propagate.
var ErrDeepSpace = errors.New("deep-space orbit (period >= 225 min) not supported")

// TLE is a parsed two-line element set.
type TLE struct {
	Name   string
	NORAD  int
	Epoch  time.Time
	Incl   float64 // rad
	RAAN   float64 // rad
	Ecc    float64
	ArgP   float64 // rad
	M      float64 // rad
	N      float64 // rev/day
	BStar  float64
	Line1  string
	Line2  string
	epochJ float64 // julian date
}

// ParseTLE parses a name line (may be empty) and the two element lines.
func ParseTLE(name, l1, l2 string) (*TLE, error) {
	l1, l2 = strings.TrimRight(l1, " \r"), strings.TrimRight(l2, " \r")
	if len(l1) < 64 || len(l2) < 63 || l1[0] != '1' || l2[0] != '2' {
		return nil, fmt.Errorf("bad TLE lines")
	}
	f := func(s string) (float64, error) { return strconv.ParseFloat(strings.TrimSpace(s), 64) }
	t := &TLE{Name: strings.TrimSpace(strings.TrimPrefix(name, "0 ")), Line1: l1, Line2: l2}
	var err error
	if t.NORAD, err = strconv.Atoi(strings.TrimSpace(l1[2:7])); err != nil {
		return nil, fmt.Errorf("bad catalog number")
	}
	yy, err1 := strconv.Atoi(strings.TrimSpace(l1[18:20]))
	day, err2 := f(l1[20:32])
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("bad epoch")
	}
	year := 1900 + yy
	if yy < 57 {
		year = 2000 + yy
	}
	t.Epoch = time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration((day - 1) * 86400 * float64(time.Second)))
	t.epochJ = julian(t.Epoch)
	if t.BStar, err = expField(l1[53:61]); err != nil {
		return nil, fmt.Errorf("bad bstar")
	}
	vals := []*float64{&t.Incl, &t.RAAN, nil, &t.ArgP, &t.M, &t.N}
	fields := []string{l2[8:16], l2[17:25], "", l2[34:42], l2[43:51], l2[52:63]}
	for i, p := range vals {
		if p == nil {
			continue
		}
		if *p, err = f(fields[i]); err != nil {
			return nil, fmt.Errorf("bad element %d", i)
		}
	}
	if t.Ecc, err = f("0." + strings.TrimSpace(l2[26:33])); err != nil {
		return nil, fmt.Errorf("bad eccentricity")
	}
	t.Incl *= deg2rad
	t.RAAN *= deg2rad
	t.ArgP *= deg2rad
	t.M *= deg2rad
	return t, nil
}

// expField parses the TLE "assumed decimal point" form " 66816-4".
func expField(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.Trim(s, "0+-") == "" {
		return 0, nil
	}
	sign := 1.0
	if s[0] == '-' {
		sign, s = -1, s[1:]
	} else if s[0] == '+' {
		s = s[1:]
	}
	i := strings.LastIndexAny(s, "+-")
	if i <= 0 {
		v, err := strconv.ParseFloat("0."+s, 64)
		return sign * v, err
	}
	m, err := strconv.ParseFloat("0."+s[:i], 64)
	if err != nil {
		return 0, err
	}
	e, err := strconv.Atoi(s[i:])
	if err != nil {
		return 0, err
	}
	return sign * m * math.Pow(10, float64(e)), nil
}

func julian(t time.Time) float64 {
	return float64(t.UnixNano())/86400e9 + 2440587.5
}

// gmst returns Greenwich mean sidereal time (rad) for a julian date.
func gmst(jd float64) float64 {
	tut1 := (jd - 2451545.0) / 36525.0
	g := -6.2e-6*tut1*tut1*tut1 + 0.093104*tut1*tut1 + (876600.0*3600+8640184.812866)*tut1 + 67310.54841
	g = math.Mod(g*deg2rad/240.0, twoPi)
	if g < 0 {
		g += twoPi
	}
	return g
}

// Sat is an initialised SGP4 propagator.
type Sat struct {
	TLE                                        *TLE
	isimp                                      bool
	no, ecco, inclo, nodeo, argpo, mo, bstar   float64
	ao, con41, cc1, cc4, cc5, d2, d3, d4       float64
	delmo, eta, argpdot, omgcof, sinmao, t2cof float64
	t3cof, t4cof, t5cof, x1mth2, x7thm1, mdot  float64
	nodedot, xlcof, xmcof, nodecf, aycof       float64
}

// New initialises SGP4 for t.
func New(t *TLE) (*Sat, error) {
	s := &Sat{TLE: t, ecco: t.Ecc, inclo: t.Incl, nodeo: t.RAAN, argpo: t.ArgP, mo: t.M, bstar: t.BStar}
	noKozai := t.N * twoPi / 1440.0
	if noKozai <= 0 {
		return nil, fmt.Errorf("bad mean motion")
	}
	ss := 78.0/re + 1.0
	qzms2t := math.Pow((120.0-78.0)/re, 4)

	// initl
	eccsq := s.ecco * s.ecco
	omeosq := 1 - eccsq
	rteosq := math.Sqrt(omeosq)
	cosio := math.Cos(s.inclo)
	cosio2 := cosio * cosio
	ak := math.Pow(xke/noKozai, x2o3)
	d1 := 0.75 * j2 * (3*cosio2 - 1) / (rteosq * omeosq)
	del := d1 / (ak * ak)
	adel := ak * (1 - del*del - del*(1.0/3.0+134.0*del*del/81.0))
	del = d1 / (adel * adel)
	s.no = noKozai / (1 + del)
	s.ao = math.Pow(xke/s.no, x2o3)
	sinio := math.Sin(s.inclo)
	po := s.ao * omeosq
	con42 := 1 - 5*cosio2
	s.con41 = -con42 - cosio2 - cosio2
	posq := po * po
	rp := s.ao * (1 - s.ecco)

	if twoPi/s.no >= 225 {
		return nil, ErrDeepSpace
	}
	if omeosq < 0 || s.no <= 0 {
		return nil, fmt.Errorf("bad elements")
	}
	s.isimp = rp < 220.0/re+1.0
	sfour := ss
	qzms24 := qzms2t
	perige := (rp - 1) * re
	if perige < 156 {
		sfour = perige - 78
		if perige < 98 {
			sfour = 20
		}
		qzms24 = math.Pow((120-sfour)/re, 4)
		sfour = sfour/re + 1
	}
	pinvsq := 1 / posq
	tsi := 1 / (s.ao - sfour)
	s.eta = s.ao * s.ecco * tsi
	etasq := s.eta * s.eta
	eeta := s.ecco * s.eta
	psisq := math.Abs(1 - etasq)
	coef := qzms24 * math.Pow(tsi, 4)
	coef1 := coef / math.Pow(psisq, 3.5)
	cc2 := coef1 * s.no * (s.ao*(1+1.5*etasq+eeta*(4+etasq)) +
		0.375*j2*tsi/psisq*s.con41*(8+3*etasq*(8+etasq)))
	s.cc1 = s.bstar * cc2
	cc3 := 0.0
	if s.ecco > 1e-4 {
		cc3 = -2 * coef * tsi * j3oj2 * s.no * sinio / s.ecco
	}
	s.x1mth2 = 1 - cosio2
	s.cc4 = 2 * s.no * coef1 * s.ao * omeosq * (s.eta*(2+0.5*etasq) + s.ecco*(0.5+2*etasq) -
		j2*tsi/(s.ao*psisq)*(-3*s.con41*(1-2*eeta+etasq*(1.5-0.5*eeta))+
			0.75*s.x1mth2*(2*etasq-eeta*(1+etasq))*math.Cos(2*s.argpo)))
	s.cc5 = 2 * coef1 * s.ao * omeosq * (1 + 2.75*(etasq+eeta) + eeta*etasq)
	cosio4 := cosio2 * cosio2
	temp1 := 1.5 * j2 * pinvsq * s.no
	temp2 := 0.5 * temp1 * j2 * pinvsq
	temp3 := -0.46875 * j4 * pinvsq * pinvsq * s.no
	s.mdot = s.no + 0.5*temp1*rteosq*s.con41 + 0.0625*temp2*rteosq*(13-78*cosio2+137*cosio4)
	s.argpdot = -0.5*temp1*con42 + 0.0625*temp2*(7-114*cosio2+395*cosio4) + temp3*(3-36*cosio2+49*cosio4)
	xhdot1 := -temp1 * cosio
	s.nodedot = xhdot1 + (0.5*temp2*(4-19*cosio2)+2*temp3*(3-7*cosio2))*cosio
	s.omgcof = s.bstar * cc3 * math.Cos(s.argpo)
	if s.ecco > 1e-4 {
		s.xmcof = -x2o3 * coef * s.bstar / eeta
	}
	s.nodecf = 3.5 * omeosq * xhdot1 * s.cc1
	s.t2cof = 1.5 * s.cc1
	if math.Abs(cosio+1) > 1.5e-12 {
		s.xlcof = -0.25 * j3oj2 * sinio * (3 + 5*cosio) / (1 + cosio)
	} else {
		s.xlcof = -0.25 * j3oj2 * sinio * (3 + 5*cosio) / 1.5e-12
	}
	s.aycof = -0.5 * j3oj2 * sinio
	s.delmo = math.Pow(1+s.eta*math.Cos(s.mo), 3)
	s.sinmao = math.Sin(s.mo)
	s.x7thm1 = 7*cosio2 - 1
	if !s.isimp {
		cc1sq := s.cc1 * s.cc1
		s.d2 = 4 * s.ao * tsi * cc1sq
		temp := s.d2 * tsi * s.cc1 / 3
		s.d3 = (17*s.ao + sfour) * temp
		s.d4 = 0.5 * temp * s.ao * tsi * (221*s.ao + 31*sfour) * s.cc1
		s.t3cof = s.d2 + 2*cc1sq
		s.t4cof = 0.25 * (3*s.d3 + s.cc1*(12*s.d2+10*cc1sq))
		s.t5cof = 0.2 * (3*s.d4 + 12*s.cc1*s.d3 + 6*s.d2*s.d2 + 15*cc1sq*(2*s.d2+cc1sq))
	}
	return s, nil
}

// Vec is a 3-vector.
type Vec [3]float64

// Propagate returns TEME position (km) and velocity (km/s) tsince minutes
// after epoch.
func (s *Sat) Propagate(tsince float64) (r, v Vec, err error) {
	xmdf := s.mo + s.mdot*tsince
	argpdf := s.argpo + s.argpdot*tsince
	nodedf := s.nodeo + s.nodedot*tsince
	argpm := argpdf
	mm := xmdf
	t2 := tsince * tsince
	nodem := nodedf + s.nodecf*t2
	tempa := 1 - s.cc1*tsince
	tempe := s.bstar * s.cc4 * tsince
	templ := s.t2cof * t2
	if !s.isimp {
		delomg := s.omgcof * tsince
		delm := s.xmcof * (math.Pow(1+s.eta*math.Cos(xmdf), 3) - s.delmo)
		temp := delomg + delm
		mm = xmdf + temp
		argpm = argpdf - temp
		t3 := t2 * tsince
		t4 := t3 * tsince
		tempa = tempa - s.d2*t2 - s.d3*t3 - s.d4*t4
		tempe = tempe + s.bstar*s.cc5*(math.Sin(mm)-s.sinmao)
		templ = templ + s.t3cof*t3 + t4*(s.t4cof+tsince*s.t5cof)
	}
	am := math.Pow(xke/s.no, x2o3) * tempa * tempa
	nm := xke / math.Pow(am, 1.5)
	em := s.ecco - tempe
	if em >= 1 || em < -0.001 || am < 0.95 {
		return r, v, fmt.Errorf("orbit decayed or invalid")
	}
	if em < 1e-6 {
		em = 1e-6
	}
	mm = mm + s.no*templ
	xlm := mm + argpm + nodem
	nodem = math.Mod(nodem, twoPi)
	argpm = math.Mod(argpm, twoPi)
	xlm = math.Mod(xlm, twoPi)
	mm = math.Mod(xlm-argpm-nodem, twoPi)
	sinip, cosip := math.Sin(s.inclo), math.Cos(s.inclo)

	axnl := em * math.Cos(argpm)
	temp := 1 / (am * (1 - em*em))
	aynl := em*math.Sin(argpm) + temp*s.aycof
	xl := mm + argpm + nodem + temp*s.xlcof*axnl
	u := math.Mod(xl-nodem, twoPi)
	eo1 := u
	tem5 := 9999.9
	var sineo1, coseo1 float64
	for k := 0; math.Abs(tem5) >= 1e-12 && k < 10; k++ {
		sineo1, coseo1 = math.Sin(eo1), math.Cos(eo1)
		tem5 = 1 - coseo1*axnl - sineo1*aynl
		tem5 = (u - aynl*coseo1 + axnl*sineo1 - eo1) / tem5
		if math.Abs(tem5) >= 0.95 {
			tem5 = math.Copysign(0.95, tem5)
		}
		eo1 += tem5
	}
	ecose := axnl*coseo1 + aynl*sineo1
	esine := axnl*sineo1 - aynl*coseo1
	el2 := axnl*axnl + aynl*aynl
	pl := am * (1 - el2)
	if pl < 0 {
		return r, v, fmt.Errorf("semi-latus rectum < 0")
	}
	rl := am * (1 - ecose)
	rdotl := math.Sqrt(am) * esine / rl
	rvdotl := math.Sqrt(pl) / rl
	betal := math.Sqrt(1 - el2)
	temp = esine / (1 + betal)
	sinu := am / rl * (sineo1 - aynl - axnl*temp)
	cosu := am / rl * (coseo1 - axnl + aynl*temp)
	su := math.Atan2(sinu, cosu)
	sin2u := (cosu + cosu) * sinu
	cos2u := 1 - 2*sinu*sinu
	temp = 1 / pl
	temp1 := 0.5 * j2 * temp
	temp2 := temp1 * temp

	mrt := rl*(1-1.5*temp2*betal*s.con41) + 0.5*temp1*s.x1mth2*cos2u
	su = su - 0.25*temp2*s.x7thm1*sin2u
	xnode := nodem + 1.5*temp2*cosip*sin2u
	xinc := s.inclo + 1.5*temp2*cosip*sinip*cos2u
	mvt := rdotl - nm*temp1*s.x1mth2*sin2u/xke
	rvdot := rvdotl + nm*temp1*(s.x1mth2*cos2u+1.5*s.con41)/xke

	sinsu, cossu := math.Sin(su), math.Cos(su)
	snod, cnod := math.Sin(xnode), math.Cos(xnode)
	sini, cosi := math.Sin(xinc), math.Cos(xinc)
	xmx := -snod * cosi
	xmy := cnod * cosi
	ux := xmx*sinsu + cnod*cossu
	uy := xmy*sinsu + snod*cossu
	uz := sini * sinsu
	vx := xmx*cossu - cnod*sinsu
	vy := xmy*cossu - snod*sinsu
	vz := sini * cossu
	vkms := re * xke / 60
	r = Vec{mrt * ux * re, mrt * uy * re, mrt * uz * re}
	v = Vec{(mvt*ux + rvdot*vx) * vkms, (mvt*uy + rvdot*vy) * vkms, (mvt*uz + rvdot*vz) * vkms}
	if mrt < 1 {
		return r, v, fmt.Errorf("satellite decayed")
	}
	return r, v, nil
}

// At returns the TEME position and velocity at time t.
func (s *Sat) At(t time.Time) (r, v Vec, err error) {
	return s.Propagate(t.Sub(s.TLE.Epoch).Minutes())
}
