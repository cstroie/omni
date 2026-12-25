// Package callbook provides callsign lookup: HamQTH (if configured),
// callook.info (US, keyless) and RadioID (DMR ids, keyless).
package callbook

import (
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/locate"
)

func init() { bot.Register(&whois{}) }

type whois struct {
	mu      sync.Mutex
	session string
	expires time.Time
}

func (*whois) Names() []string { return []string{"whois", "call", "qrz", "who"} }
func (*whois) Help() string    { return "whois <call>: name, QTH, country, grid, QSL, DMR id" }

// Entry is a merged callbook record.
type Entry struct {
	Call, Name, QTH, Country, Grid, QSL, Class, DMR string
}

func (e Entry) String() string {
	parts := []string{e.Call + ":"}
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	add(e.Name)
	loc := strings.Trim(strings.Join([]string{e.QTH, e.Country}, ", "), ", ")
	add(loc)
	add(e.Grid)
	if e.Class != "" {
		add("class " + e.Class)
	}
	if e.QSL != "" {
		add("QSL " + e.QSL)
	}
	if e.DMR != "" {
		add("DMR " + e.DMR)
	}
	return aprs.ASCII(strings.Join(parts, " "))
}

func (w *whois) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) == 0 {
		return []string{"usage: whois <call>"}, nil
	}
	call := strings.ToUpper(c.Args[0])
	if !locate.LooksLikeCall(call) {
		return []string{call + " is not a callsign"}, nil
	}
	base := aprs.BaseCall(call)
	e := Entry{Call: base}
	found := false
	var errs []string
	if c.Bot.Conf.String("hamqth.user", "") != "" {
		if err := w.hamqth(c, base, &e); err == nil {
			found = true
		} else if !errors.Is(err, errNotFound) {
			errs = append(errs, "hamqth: "+err.Error())
		}
	}
	if !found && isUS(base) {
		if err := callook(c, base, &e); err == nil {
			found = true
		} else if !errors.Is(err, errNotFound) {
			errs = append(errs, "callook: "+err.Error())
		}
	}
	if err := radioid(c, base, &e, !found); err == nil {
		found = true
	} else if !errors.Is(err, errNotFound) {
		errs = append(errs, "radioid: "+err.Error())
	}
	if !found {
		if len(errs) > 0 {
			return nil, errors.New(strings.Join(errs, "; "))
		}
		return []string{"No callbook data for " + base}, nil
	}
	return []string{e.String()}, nil
}

var errNotFound = errors.New("not found")

// isUS reports whether a call has a US prefix (K, N, W, AA-AL).
func isUS(call string) bool {
	if call == "" {
		return false
	}
	switch call[0] {
	case 'K', 'N', 'W':
		return true
	case 'A':
		return len(call) > 1 && call[1] >= 'A' && call[1] <= 'L'
	}
	return false
}

func callook(c *bot.Ctx, call string, e *Entry) error {
	var r struct {
		Status  string `json:"status"`
		Type    string `json:"type"`
		Current struct {
			OperClass string `json:"operClass"`
		} `json:"current"`
		Name    string `json:"name"`
		Address struct {
			Line2 string `json:"line2"`
		} `json:"address"`
		Location struct {
			Grid string `json:"gridsquare"`
		} `json:"location"`
	}
	u := c.Bot.Conf.String("callook.url", "https://callook.info") + "/" + url.PathEscape(call) + "/json"
	if err := c.Bot.Web.GetJSON(c, u, 24*time.Hour, &r); err != nil {
		return err
	}
	if r.Status != "VALID" {
		return errNotFound
	}
	e.Name = title(r.Name)
	e.QTH = cityState(r.Address.Line2)
	e.Country = "USA"
	e.Grid = r.Location.Grid
	e.Class = strings.ToLower(r.Current.OperClass)
	if r.Type == "CLUB" {
		e.Class = "club"
	}
	return nil
}

// cityState turns "NEWINGTON, CT 06111" into "Newington CT".
func cityState(s string) string {
	city, rest, _ := strings.Cut(s, ",")
	st := strings.Fields(rest)
	out := title(city)
	if len(st) > 0 {
		out += " " + st[0]
	}
	return out
}

func title(s string) string {
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

func radioid(c *bot.Ctx, call string, e *Entry, fill bool) error {
	var r struct {
		Results []struct {
			ID      int    `json:"id"`
			Fname   string `json:"fname"`
			City    string `json:"city"`
			State   string `json:"state"`
			Country string `json:"country"`
		} `json:"results"`
	}
	u := c.Bot.Conf.String("radioid.url", "https://radioid.net/api/dmr/user/") + "?" + url.Values{"callsign": {call}}.Encode()
	if err := c.Bot.Web.GetJSON(c, u, 24*time.Hour, &r); err != nil {
		return err
	}
	if len(r.Results) == 0 {
		return errNotFound
	}
	ids := make([]string, 0, 2)
	for i, x := range r.Results {
		if i == 2 {
			break
		}
		ids = append(ids, fmt.Sprint(x.ID))
	}
	e.DMR = strings.Join(ids, ",")
	if fill {
		x := r.Results[0]
		e.Name, e.QTH, e.Country = x.Fname, x.City, x.Country
	}
	return nil
}

type hqResp struct {
	Session struct {
		ID    string `xml:"session_id"`
		Error string `xml:"error"`
	} `xml:"session"`
	Search struct {
		Callsign string `xml:"callsign"`
		Nick     string `xml:"nick"`
		Name     string `xml:"adr_name"`
		QTH      string `xml:"qth"`
		Country  string `xml:"country"`
		Grid     string `xml:"grid"`
		LoTW     string `xml:"lotw"`
		EQSL     string `xml:"eqsl"`
		QSL      string `xml:"qsl"`
		QSLVia   string `xml:"qsl_via"`
	} `xml:"search"`
}

func (w *whois) hamqth(c *bot.Ctx, call string, e *Entry) error {
	base := c.Bot.Conf.String("hamqth.url", "https://www.hamqth.com/xml.php")
	for attempt := 0; attempt < 2; attempt++ {
		sid, err := w.login(c, base)
		if err != nil {
			return err
		}
		var r hqResp
		u := base + "?" + url.Values{"id": {sid}, "callsign": {call}, "prg": {"OMNI"}}.Encode()
		if err := getXML(c, u, &r); err != nil {
			return err
		}
		if r.Session.Error != "" {
			if strings.Contains(strings.ToLower(r.Session.Error), "not found") {
				return errNotFound
			}
			w.mu.Lock()
			w.session = "" // expired: log in again
			w.mu.Unlock()
			continue
		}
		s := r.Search
		e.Name = s.Nick
		if e.Name == "" {
			e.Name = s.Name
		}
		e.QTH, e.Country, e.Grid = s.QTH, s.Country, s.Grid
		var q []string
		if s.LoTW == "Y" {
			q = append(q, "LoTW")
		}
		if s.EQSL == "Y" {
			q = append(q, "eQSL")
		}
		if s.QSL == "Y" {
			q = append(q, "card")
		}
		if s.QSLVia != "" {
			q = append(q, "via "+strings.ToUpper(s.QSLVia))
		}
		e.QSL = strings.Join(q, " ")
		return nil
	}
	return errors.New("session error")
}

func (w *whois) login(c *bot.Ctx, base string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.session != "" && time.Now().Before(w.expires) {
		return w.session, nil
	}
	var r hqResp
	u := base + "?" + url.Values{"u": {c.Bot.Conf.String("hamqth.user", "")}, "p": {c.Bot.Conf.String("hamqth.password", "")}}.Encode()
	if err := getXML(c, u, &r); err != nil {
		return "", err
	}
	if r.Session.ID == "" {
		return "", fmt.Errorf("login failed: %s", r.Session.Error)
	}
	w.session, w.expires = r.Session.ID, time.Now().Add(50*time.Minute)
	return w.session, nil
}

// getXML fetches without caching (session URLs must not be cached).
func getXML(c *bot.Ctx, u string, v any) error {
	b, err := c.Bot.Web.Get(c, u, 0)
	if err != nil {
		return err
	}
	return xml.Unmarshal(b, v)
}
