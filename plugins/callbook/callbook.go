// Package callbook provides callsign lookup: HamQTH (with an API key),
// callook.info (US, keyless) and RadioID (DMR ids, keyless).
package callbook

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/locate"
	"github.com/cstroie/omni/internal/web"
)

func init() { bot.Register(&whois{}) }

type whois struct{}

func (*whois) Names() []string { return []string{"whois", "call", "qrz", "who"} }
func (*whois) Help() string    { return "whois <call>: name, QTH, country, grid, QSL, DMR id" }

// Entry is a merged callbook record.
type Entry struct {
	Call, Name, QTH, Country, Grid, QSL, Class, DMR string
}

func (e Entry) String() string { return strings.Join(e.Lines(), " ") }

// Lines is the entry as messages: fields (name, place, grid, QSL, DMR)
// are never split across two.
func (e Entry) Lines() []string {
	parts := []string{e.Call + ":"}
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, aprs.ASCII(s))
		}
	}
	add(e.Name)
	add(strings.Trim(strings.Join([]string{e.QTH, e.Country}, ", "), ", "))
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
	if len(parts) == 1 {
		return parts
	}
	parts[1] = parts[0] + " " + parts[1]
	return bot.Pack(parts[1:], " ", 67)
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
	// US calls: callook.info (FCC data) first; HamQTH records are entered
	// by users and may be wrong. Other calls: HamQTH.
	if isUS(base) {
		if err := callook(c, base, &e); err == nil {
			found = true
		} else if !errors.Is(err, errNotFound) {
			errs = append(errs, "callook: "+err.Error())
		}
	}
	if key := c.Bot.Conf.String("hamqth.key", ""); !found && key != "" {
		if err := hamqth(c, key, base, &e); err == nil {
			found = true
		} else if !errors.Is(err, errNotFound) {
			errs = append(errs, "hamqth: "+err.Error())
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
	return e.Lines(), nil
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

// hamqth looks a call up with HamQTH API v2 and a user's API key
// (hqk_...), sent as a bearer token. Keys do not expire; 401 means it was
// revoked or mistyped, so there is no retry.
func hamqth(c *bot.Ctx, key, call string, e *Entry) error {
	base := strings.TrimSuffix(c.Bot.Conf.String("hamqth.api_url", "https://www.hamqth.com/api/v2"), "/")
	var r struct {
		Callsign string `json:"callsign"`
		Nick     string `json:"nick"`
		Name     string `json:"name"`
		QTH      string `json:"qth"`
		Country  string `json:"country"`
		Location struct {
			Grid string `json:"grid"`
		} `json:"location"`
		QSL struct {
			Via    *string `json:"via"`
			Bureau *bool   `json:"bureau"`
			Direct *bool   `json:"direct"`
			LoTW   *bool   `json:"lotw"`
			EQSL   *bool   `json:"eqsl"`
		} `json:"qsl"`
	}
	hdr := http.Header{"Authorization": {"Bearer " + key}}
	err := c.Bot.Web.GetJSONAuth(c, base+"/callbook/"+url.PathEscape(call), hdr, &r)
	var he *web.HTTPError
	switch {
	case errors.As(err, &he) && he.Code == http.StatusNotFound:
		return errNotFound
	case errors.As(err, &he) && he.Code == http.StatusUnauthorized:
		return errors.New("API key rejected (revoked or mistyped)")
	case err != nil:
		return err
	}
	e.Name = r.Nick
	if e.Name == "" {
		e.Name = r.Name
	}
	e.QTH, e.Country, e.Grid = r.QTH, r.Country, r.Location.Grid
	yes := func(b *bool) bool { return b != nil && *b }
	var q []string
	if yes(r.QSL.LoTW) {
		q = append(q, "LoTW")
	}
	if yes(r.QSL.EQSL) {
		q = append(q, "eQSL")
	}
	if yes(r.QSL.Direct) || yes(r.QSL.Bureau) {
		q = append(q, "card")
	}
	if r.QSL.Via != nil && *r.QSL.Via != "" {
		q = append(q, "via "+strings.ToUpper(*r.QSL.Via))
	}
	e.QSL = strings.Join(q, " ")
	return nil
}
