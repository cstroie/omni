// Package gateway links APRS to email, Telegram, DAPNET and SMS.
//
// APRS-IS source callsigns are not authenticated, so gateways are only
// for callsigns the operator lists in gateway.allow (or the admins), with
// a daily quota, and every message carries its APRS origin. Inbound
// replies reach a station only from addresses or chats it wrote to.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/stats"
	"github.com/cstroie/omni/internal/store"
)

func init() {
	bot.Register(alias{})
	bot.RegisterStatus(quotaStatus)
}

// quotaStatus lists today's gateway use per station.
func quotaStatus(b *bot.Bot) bot.StatusSection {
	sec := bot.StatusSection{Title: "Gateway use today (UTC)", Columns: []string{"Station", "Sent", "Daily limit"},
		Empty: "No gateway messages today."}
	max := strconv.Itoa(b.Conf.Int("gateway.daily", 20))
	quotaMu.Lock()
	defer quotaMu.Unlock()
	if quotaDay != time.Now().UTC().Format("2006-01-02") {
		return sec
	}
	calls := make([]string, 0, len(quota))
	for c := range quota {
		calls = append(calls, c)
	}
	sort.Strings(calls)
	for _, c := range calls {
		sec.Rows = append(sec.Rows, []string{c, strconv.Itoa(quota[c]), max})
	}
	return sec
}

var (
	mOut = stats.NewCounterVec("omni_gateway_out_total", "Messages sent out by gateway", "gw")
	mIn  = stats.NewCounterVec("omni_gateway_in_total", "Messages received from gateways", "gw")
)

// allowed reports whether call may use the gateways.
func allowed(b *bot.Bot, call string) bool {
	if b.IsAdmin(call) || b.Conf.Bool("gateway.open", false) {
		return true
	}
	base := aprs.BaseCall(call)
	for _, a := range b.Conf.List("gateway.allow") {
		if strings.EqualFold(aprs.BaseCall(a), base) {
			return true
		}
	}
	return false
}

var (
	quotaMu  sync.Mutex
	quotaDay string
	quota    = map[string]int{}
)

// spend checks access and takes one unit of the daily quota.
func spend(b *bot.Bot, call string) error {
	if !allowed(b, call) {
		return fmt.Errorf("gateways are for registered stations, ask %s", b.Owner)
	}
	quotaMu.Lock()
	defer quotaMu.Unlock()
	day := time.Now().UTC().Format("2006-01-02")
	if day != quotaDay {
		quotaDay, quota = day, map[string]int{}
	}
	base := aprs.BaseCall(call)
	if max := b.Conf.Int("gateway.daily", 20); quota[base] >= max {
		return fmt.Errorf("daily gateway quota reached (%d)", max)
	}
	quota[base]++
	return nil
}

func bucket(b *bot.Bot, name string) (*store.Bucket, error) {
	if b.Store == nil {
		return nil, fmt.Errorf("storage is not configured")
	}
	return b.Store.Bucket(name)
}

// ---- address book ----

var (
	emailRe = regexp.MustCompile(`^[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}$`)
	phoneRe = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	nameRe  = regexp.MustCompile(`^[a-z0-9_]{1,12}$`)
	tgRe    = regexp.MustCompile(`^(@[A-Za-z0-9_]{5,32}|-?[0-9]{3,15})$`)
)

// Target is a parsed gateway address.
type Target struct {
	Kind string // mail, tg, sms, dapnet
	Addr string
}

// parseTarget reads "user@host", "tg:@name", "tg:12345", "sms:+40...",
// "dapnet:call".
func parseTarget(s string) (Target, bool) {
	switch {
	case emailRe.MatchString(s):
		return Target{"mail", strings.ToLower(s)}, true
	case strings.HasPrefix(strings.ToLower(s), "tg:") && tgRe.MatchString(s[3:]):
		return Target{"tg", s[3:]}, true
	case strings.HasPrefix(strings.ToLower(s), "sms:") && phoneRe.MatchString(s[4:]):
		return Target{"sms", s[4:]}, true
	case strings.HasPrefix(strings.ToLower(s), "dapnet:") && len(s) > 9:
		return Target{"dapnet", strings.ToLower(s[7:])}, true
	}
	return Target{}, false
}

func (t Target) String() string {
	if t.Kind == "mail" {
		return t.Addr
	}
	return t.Kind + ":" + t.Addr
}

func book(b *bot.Bot, call string) (map[string]string, *store.Bucket, error) {
	bk, err := bucket(b, "book")
	if err != nil {
		return nil, nil, err
	}
	m := map[string]string{}
	bk.Get(aprs.BaseCall(call), &m)
	return m, bk, nil
}

// resolve turns an alias or a literal address into a target of kind.
func resolve(b *bot.Bot, call, word, kind string) (Target, error) {
	if m, _, err := book(b, call); err == nil {
		if v, ok := m[strings.ToLower(word)]; ok {
			t, _ := parseTarget(v)
			if t.Kind != kind {
				return Target{}, fmt.Errorf("alias %s is %s, not %s", word, t.Kind, kind)
			}
			return t, nil
		}
	}
	lit := word
	if kind != "mail" && !strings.Contains(word, ":") {
		lit = kind + ":" + word
	}
	t, ok := parseTarget(lit)
	if !ok || t.Kind != kind {
		return Target{}, fmt.Errorf("unknown alias or bad address %q", word)
	}
	if kind == "sms" && !b.Conf.Bool("sms.allow_numbers", false) {
		return Target{}, fmt.Errorf("add the number with: alias <name> sms:%s", t.Addr)
	}
	return t, nil
}

type alias struct{}

func (alias) Names() []string { return []string{"alias", "book"} }
func (alias) Help() string {
	return "alias [name [addr/tg:@user/sms:+num/dapnet:call/del]]: your address book"
}
func (alias) RawArgs() {}
func (alias) Run(c *bot.Ctx) ([]string, error) {
	if !allowed(c.Bot, c.From) {
		return nil, fmt.Errorf("gateways are for registered stations, ask %s", c.Bot.Owner)
	}
	m, bk, err := book(c.Bot, c.From)
	if err != nil {
		return nil, err
	}
	switch len(c.Args) {
	case 0:
		if len(m) == 0 {
			return []string{"Address book empty. alias <name> <address>"}, nil
		}
		var l []string
		for k := range m {
			l = append(l, k)
		}
		sort.Strings(l)
		return bot.Pack(append([]string{"Aliases:"}, l...), " ", 67), nil
	case 1:
		n := strings.ToLower(c.Args[0])
		if v, ok := m[n]; ok {
			return []string{n + " = " + v}, nil
		}
		return []string{"No alias " + n}, nil
	}
	n := strings.ToLower(c.Args[0])
	if !nameRe.MatchString(n) {
		return nil, fmt.Errorf("alias names: 1-12 of a-z 0-9 _")
	}
	if strings.EqualFold(c.Args[1], "del") {
		delete(m, n)
		return []string{"Deleted " + n}, bk.Put(aprs.BaseCall(c.From), m)
	}
	t, ok := parseTarget(c.Args[1])
	if !ok {
		return nil, fmt.Errorf("bad address %q", c.Args[1])
	}
	if _, exists := m[n]; !exists && len(m) >= c.Bot.Conf.Int("gateway.max_aliases", 20) {
		return nil, fmt.Errorf("address book full")
	}
	m[n] = t.String()
	return []string{n + " = " + t.String()}, bk.Put(aprs.BaseCall(c.From), m)
}

// ---- contacts: who may reply to whom ----

type contact struct {
	Call string    `json:"c"`
	Time time.Time `json:"t"`
}

var contactMu sync.Mutex

// remember records that call wrote to t, so replies from t are routed
// back to call. Keeps the last 5 stations per target.
func remember(b *bot.Bot, t Target, call string) {
	bk, err := bucket(b, "contacts")
	if err != nil {
		return
	}
	contactMu.Lock()
	defer contactMu.Unlock()
	var l []contact
	bk.Get(t.String(), &l)
	out := []contact{{strings.ToUpper(call), time.Now().UTC()}}
	for _, c := range l {
		if c.Call != strings.ToUpper(call) && len(out) < 5 {
			out = append(out, c)
		}
	}
	bk.Put(t.String(), out)
}

// replyTo returns the station a reply from t goes to: prefer, if it wrote
// to t, else the most recent one, within gateway.reply_window (7 days).
func replyTo(b *bot.Bot, t Target, prefer string) (string, bool) {
	bk, err := bucket(b, "contacts")
	if err != nil {
		return "", false
	}
	contactMu.Lock()
	var l []contact
	bk.Get(t.String(), &l)
	contactMu.Unlock()
	win := b.Conf.Duration("gateway.reply_window", 7*24*time.Hour)
	for _, c := range l {
		if strings.EqualFold(c.Call, prefer) && time.Since(c.Time) <= win {
			return c.Call, true
		}
	}
	if len(l) > 0 && time.Since(l[0].Time) <= win {
		return l[0].Call, true
	}
	return "", false
}

// do runs an HTTP request; errors never include the URL (it may hold a
// token).
func do(ctx context.Context, cl *http.Client, req *http.Request) ([]byte, error) {
	req = req.WithContext(ctx)
	resp, err := cl.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return body, fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return body, nil
}

var httpClient = &http.Client{Timeout: 70 * time.Second}

// inbound delivers a gateway message to an APRS station.
func inbound(b *bot.Bot, gw, call, from, text string) {
	if b.Out == nil {
		return
	}
	text = strings.Join(strings.Fields(text), " ")
	if max := b.Conf.Int("gateway.in_max", 134); len(text) > max {
		text = text[:max-2] + ".."
	}
	mIn.With(gw).Inc()
	b.Out.SendMessage(call, fmt.Sprintf("%s %s: %s", strings.ToUpper(gw), from, text))
}

func origin(b *bot.Bot, call string) string {
	return fmt.Sprintf("Sent by radio amateur %s via APRS (%s). Unverified source.", strings.ToUpper(call), b.Name)
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }
