package locate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/store"
	"github.com/cstroie/omni/internal/web"
)

func TestLooksLikeCall(t *testing.T) {
	for _, s := range []string{"YO6XXX", "yo6xxx-9", "N0CALL", "4X1AB", "3DA0RU", "W1AW-15", "DL1ABC-L"} {
		if !LooksLikeCall(s) {
			t.Error("call?", s)
		}
	}
	for _, s := range []string{"paris", "OMNI", "12345", "a1", "brasov"} {
		if LooksLikeCall(s) {
			t.Error("not call", s)
		}
	}
}

func TestResolve(t *testing.T) {
	var aprsfiHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/aprsfi":
			aprsfiHits++
			if q.Get("apikey") != "KEY" {
				fmt.Fprint(w, `{"result":"fail","description":"bad key"}`)
				return
			}
			if q.Get("name") == "YO6AAA-9" {
				fmt.Fprintf(w, `{"result":"ok","found":1,"entries":[{"name":"YO6AAA-9","lat":"45.1","lng":"25.2","lasttime":"%d","symbol":"/>","speed":"50","course":"90"}]}`, time.Now().Add(-time.Hour).Unix())
				return
			}
			fmt.Fprint(w, `{"result":"ok","found":0,"entries":[]}`)
		case "/geo":
			if q.Get("name") != "Paris" || q.Get("countryCode") != "FR" {
				fmt.Fprint(w, `{}`)
				return
			}
			fmt.Fprint(w, `{"results":[{"name":"Paris","latitude":48.85,"longitude":2.35,"country_code":"FR"}]}`)
		}
	}))
	defer srv.Close()
	st, _ := store.Open("")
	b, _ := st.Bucket("pos")
	r := NewResolver(web.New("t"), b, "KEY")
	r.APRSfiURL, r.GeoURL = srv.URL+"/aprsfi", srv.URL+"/geo"
	ctx := context.Background()

	// Heard position, fresh: no aprs.fi call.
	pk, _ := aprs.Parse("YO6XXX-9>APRS:=4539.12N/02535.65E-home")
	r.Heard(pk, time.Now())
	p, err := r.Resolve(ctx, "YO6XXX-9", "")
	if err != nil || p.Source != "heard" || p.Comment != "home" || aprsfiHits != 0 {
		t.Errorf("%+v %v %d", p, err, aprsfiHits)
	}
	if ok, _ := b.Get("YO6XXX-9", &Pos{}); !ok {
		t.Error("not persisted")
	}

	p, err = r.Resolve(ctx, "X", "yo6aaa-9")
	if err != nil || p.Source != "aprs.fi" || p.Lat != 45.1 || p.Speed != 50 {
		t.Errorf("%+v %v", p, err)
	}
	if _, err = r.Resolve(ctx, "X", "YO6ZZZ"); err == nil || !strings.Contains(err.Error(), "no position") {
		t.Error(err)
	}
	if _, err = r.Resolve(ctx, "YO6ZZZ", ""); err == nil || !strings.Contains(err.Error(), "beacon") {
		t.Error(err)
	}
	p, err = r.Resolve(ctx, "X", "kn25tp")
	if err != nil || p.Name != "KN25tp" || p.Source != "grid" {
		t.Errorf("%+v %v", p, err)
	}
	p, err = r.Resolve(ctx, "X", "45.5, -73.6")
	if err != nil || p.Lat != 45.5 || p.Lon != -73.6 {
		t.Errorf("%+v %v", p, err)
	}
	p, err = r.Resolve(ctx, "X", "Paris fr")
	if err != nil || p.Name != "Paris FR" || p.Source != "geo" {
		t.Errorf("%+v %v", p, err)
	}
	if _, err = r.Resolve(ctx, "X", "nowhere land"); err == nil {
		t.Error("expected not found")
	}

	// Stale heard position: aprs.fi consulted; heard kept if newer.
	pk, _ = aprs.Parse("YO6AAA-9>APRS:=4400.00N/02600.00E-")
	r.Heard(pk, time.Now().Add(-40*time.Minute))
	p, _ = r.Station(ctx, "YO6AAA-9")
	if p.Source != "heard" || p.Lat != 44 {
		t.Errorf("newer heard should win: %+v", p)
	}

	// Reload from store.
	r2 := NewResolver(web.New("t"), b, "")
	if p, err := r2.Station(ctx, "YO6XXX-9"); err != nil || p.Comment != "home" {
		t.Errorf("reload %+v %v", p, err)
	}
}

func TestASCII(t *testing.T) {
	if s := aprs.ASCII("Brașov Ţară °"); s != "Brasov Tara deg" {
		t.Error(s)
	}
}

func TestLabel(t *testing.T) {
	for _, tc := range []struct {
		p    Pos
		want string
	}{
		{Pos{Name: "KN34bk", Lat: 44.4375, Lon: 26.125, Source: "grid"}, "KN34bk"},
		{Pos{Name: "KN34", Lat: 44.5, Lon: 27, Source: "grid"}, "KN34"},
		{Pos{Name: "KN34BK", Lat: 44.4375, Lon: 26.125, Source: "home"}, "KN34BK"},
		{Pos{Name: "Bucharest", Lat: 44.4375, Lon: 26.125, Source: "geo"}, "Bucharest KN34bk"},
	} {
		if got := tc.p.Label(); got != tc.want {
			t.Errorf("Label(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}
