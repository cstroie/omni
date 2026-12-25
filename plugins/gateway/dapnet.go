package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
)

func init() {
	bot.Register(dapnet{})
	bot.Register(dapnet{high: true})
	bot.Register(sms{})
}

var dapCallRe = regexp.MustCompile(`^[a-z0-9]{3,8}$`)

type dapnet struct{ high bool }

func (d dapnet) Names() []string {
	if d.high {
		return []string{"dapnethp", "pagehp"}
	}
	return []string{"dapnet", "page"}
}
func (dapnet) RawArgs() {}
func (d dapnet) Help() string {
	if d.high {
		return "dapnethp <call> <text>: DAPNET page with high priority"
	}
	return "dapnet <call> <text>: page a DAPNET pager (80 chars)"
}
func (d dapnet) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) < 2 {
		return nil, fmt.Errorf("usage: %s <call> <text>", d.Names()[0])
	}
	user := c.Bot.Conf.String("dapnet.user", "")
	if user == "" {
		return nil, fmt.Errorf("DAPNET is not configured")
	}
	to := c.Args[0]
	if t, err := resolve(c.Bot, c.From, c.Args[0], "dapnet"); err == nil {
		to = t.Addr
	}
	to = strings.ToLower(aprs.BaseCall(to))
	if !dapCallRe.MatchString(to) {
		return nil, fmt.Errorf("bad DAPNET callsign %q", c.Args[0])
	}
	if err := spend(c.Bot, c.From); err != nil {
		return nil, err
	}
	text := aprs.ASCII(strings.ToUpper(c.From) + ": " + strings.Join(c.Args[1:], " "))
	if len(text) > 80 {
		text = text[:80]
	}
	groups := c.Bot.Conf.List("dapnet.tx_groups")
	if len(groups) == 0 {
		groups = []string{"all"}
	}
	body, _ := json.Marshal(map[string]any{
		"text": text, "callSignNames": []string{to}, "transmitterGroupNames": groups, "emergency": d.high,
	})
	req, _ := http.NewRequest("POST", c.Bot.Conf.String("dapnet.url", "https://hampager.de/api/calls"), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(user, c.Bot.Conf.String("dapnet.password", ""))
	if _, err := do(c, httpClient, req); err != nil {
		return nil, fmt.Errorf("dapnet: %w", err)
	}
	mOut.With("dapnet").Inc()
	return []string{"Page queued for " + strings.ToUpper(to)}, nil
}

// sms sends through any HTTP SMS provider:
//
//	[sms]
//	url = https://api.example.com/send
//	method = POST
//	body = {"to":"{to}","text":"{text}","from":"{from}"}
//	content_type = application/json
//	header = Authorization: Bearer ...   (keys.conf)
//	header2 = Accept: application/json, text/plain
//
// Each header key holds one whole header, commas included: header, then
// header2 to header9.
// Placeholders are escaped for the URL, form or JSON body.
type sms struct{}

func (sms) Names() []string { return []string{"sms"} }
func (sms) Help() string {
	return "sms <alias> <text>: send an SMS (160 chars) to an address book entry"
}
func (sms) RawArgs() {}
func (sms) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) < 2 {
		return nil, fmt.Errorf("usage: sms <alias> <text>")
	}
	conf := c.Bot.Conf
	u := conf.String("sms.url", "")
	if u == "" {
		return nil, fmt.Errorf("SMS is not configured")
	}
	t, err := resolve(c.Bot, c.From, c.Args[0], "sms")
	if err != nil {
		return nil, err
	}
	if err := spend(c.Bot, c.From); err != nil {
		return nil, err
	}
	text := aprs.ASCII(strings.ToUpper(c.From) + " via APRS: " + strings.Join(c.Args[1:], " "))
	if len(text) > 160 {
		text = text[:160]
	}
	vals := map[string]string{"{to}": t.Addr, "{text}": text, "{from}": conf.String("sms.from", c.Bot.Name)}
	fill := func(tmpl string, esc func(string) string) string {
		for k, v := range vals {
			tmpl = strings.ReplaceAll(tmpl, k, esc(v))
		}
		return tmpl
	}
	ct := conf.String("sms.content_type", "application/x-www-form-urlencoded")
	var bodyEsc func(string) string
	if strings.Contains(ct, "json") {
		bodyEsc = func(s string) string { b, _ := json.Marshal(s); return string(b[1 : len(b)-1]) }
	} else {
		bodyEsc = urlQueryEscape
	}
	method := strings.ToUpper(conf.String("sms.method", "POST"))
	var req *http.Request
	if method == "GET" {
		req, err = http.NewRequest("GET", fill(u, urlQueryEscape), nil)
	} else {
		req, err = http.NewRequest(method, fill(u, urlQueryEscape), strings.NewReader(fill(conf.String("sms.body", ""), bodyEsc)))
		if req != nil {
			req.Header.Set("Content-Type", ct)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("sms: bad provider config")
	}
	for _, h := range smsHeaders(conf) {
		if k, v, ok := strings.Cut(h, ":"); ok {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if _, err := do(c, httpClient, req); err != nil {
		return nil, fmt.Errorf("sms: %w", err)
	}
	mOut.With("sms").Inc()
	return []string{"SMS sent to " + c.Args[0]}, nil
}

// smsHeaders returns sms.header, sms.header2 ... sms.header9, in order.
func smsHeaders(conf *config.Config) []string {
	var out []string
	for i := 1; i <= 9; i++ {
		k := "sms.header"
		if i > 1 {
			k += strconv.Itoa(i)
		}
		if v := strings.TrimSpace(conf.String(k, "")); v != "" {
			out = append(out, v)
		}
	}
	return out
}
