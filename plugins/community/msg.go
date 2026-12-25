// Package community adds station-to-station features: seen, store and
// forward messages, groups and bulletins.
package community

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
	"github.com/cstroie/omni/internal/locate"
	"github.com/cstroie/omni/internal/stats"
	"github.com/cstroie/omni/internal/store"
)

func init() {
	bot.Register(seen{})
	bot.Register(msgCmd{})
	bot.Register(inbox{})
	bot.RegisterHeard(deliver)
	bot.RegisterService(expirer{})
	bot.RegisterStatus(safStatus)
}

// safStatus lists the messages waiting for delivery, without their text.
func safStatus(b *bot.Bot) bot.StatusSection {
	sec := bot.StatusSection{Title: "Store and forward", Columns: []string{"To", "From", "Waiting", "Length"},
		Empty: "No messages waiting."}
	bk := bucket(b)
	if bk == nil {
		return sec
	}
	now := time.Now()
	for _, to := range bk.Keys() {
		for _, n := range pending(bk, to) {
			sec.Rows = append(sec.Rows, []string{to, n.From, age(now.Sub(n.Time)), strconv.Itoa(len(n.Text))})
		}
	}
	return sec
}

// age is a short duration: 45m, 3h, 2d.
func age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

var (
	mStored    = stats.NewCounter("omni_saf_stored_total", "Store-and-forward messages accepted")
	mDelivered = stats.NewCounter("omni_saf_delivered_total", "Store-and-forward messages delivered")
	mExpired   = stats.NewCounter("omni_saf_expired_total", "Store-and-forward messages expired")
)

// ---- seen ----

type seen struct{}

func (seen) Names() []string { return []string{"seen", "lastheard", "lh"} }
func (seen) Help() string    { return "seen <call>: when and where a station was last heard" }
func (seen) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) != 1 || !locate.LooksLikeCall(c.Args[0]) {
		return nil, fmt.Errorf("usage: seen <call>")
	}
	call := strings.ToUpper(c.Args[0])
	p, err := c.Bot.Loc.Station(c, call)
	if err != nil {
		return []string{call + " not heard in the last 30 days"}, nil
	}
	s := fmt.Sprintf("%s seen %s ago at %s", p.Name, since(p.Time), p.Grid())
	if me, err := c.Bot.Loc.Station(c, c.From); err == nil && !strings.EqualFold(me.Name, p.Name) {
		d := geo.Distance(me.Lat, me.Lon, p.Lat, p.Lon)
		s += fmt.Sprintf(", %.0fkm %s of you", d, geo.Compass(geo.Bearing(me.Lat, me.Lon, p.Lat, p.Lon)))
	}
	return []string{s + " (" + p.Source + ")"}, nil
}

// ---- store and forward ----

// Note is one stored message.
type Note struct {
	From string    `json:"f"`
	To   string    `json:"t"`
	Text string    `json:"x"`
	Time time.Time `json:"at"`
}

var (
	mu       sync.Mutex
	inflight = map[string]bool{} // recipient -> delivery running
)

func bucket(b *bot.Bot) *store.Bucket {
	if b.Store == nil {
		return nil
	}
	bk, err := b.Store.Bucket("saf")
	if err != nil {
		return nil
	}
	return bk
}

func pending(bk *store.Bucket, to string) []Note {
	var l []Note
	bk.Get(strings.ToUpper(to), &l)
	return l
}

type msgCmd struct{}

func (msgCmd) Names() []string { return []string{"msg", "tell", "saf"} }
func (msgCmd) Help() string {
	return "msg <call> <text>: deliver text when the station is next heard (7 days)"
}
func (msgCmd) RawArgs() {}
func (msgCmd) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) < 2 || !locate.LooksLikeCall(c.Args[0]) {
		return nil, fmt.Errorf("usage: msg <call> <text>")
	}
	to := strings.ToUpper(c.Args[0])
	if strings.EqualFold(to, c.From) {
		return nil, fmt.Errorf("that is you")
	}
	if aprs.BaseCall(to) == aprs.BaseCall(c.Bot.Name) {
		return nil, fmt.Errorf("cannot message the bot")
	}
	bk := bucket(c.Bot)
	if bk == nil {
		return nil, fmt.Errorf("storage is not configured")
	}
	text := strings.TrimSpace(strings.Join(c.Args[1:], " "))
	maxLen := c.Bot.Conf.Int("saf.max_len", 200)
	if len(text) > maxLen {
		return nil, fmt.Errorf("text too long (max %d)", maxLen)
	}
	mu.Lock()
	l := pending(bk, to)
	if len(l) >= c.Bot.Conf.Int("saf.max_per_call", 5) {
		mu.Unlock()
		return nil, fmt.Errorf("%s already has %d messages waiting", to, len(l))
	}
	mine := 0
	for _, k := range bk.Keys() {
		for _, n := range pending(bk, k) {
			if strings.EqualFold(n.From, c.From) {
				mine++
			}
		}
	}
	if mine >= c.Bot.Conf.Int("saf.max_per_sender", 10) {
		mu.Unlock()
		return nil, fmt.Errorf("you have %d messages waiting already", mine)
	}
	l = append(l, Note{From: strings.ToUpper(c.From), To: to, Text: text, Time: time.Now().UTC()})
	err := bk.Put(to, l)
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	mStored.Inc()
	c.Bot.Watch(to)
	reply := fmt.Sprintf("Stored for %s, delivered when heard (7 days)", to)
	// Recently heard: deliver now.
	if p, err := c.Bot.Loc.Station(c, to); err == nil && p.Source == "heard" && time.Since(p.Time) < 30*time.Minute {
		go deliver(c.Bot, to)
		reply = fmt.Sprintf("Stored for %s, heard %s ago, sending now", to, since(p.Time))
	}
	return []string{reply}, nil
}

// inbox lets a recipient pull its messages, e.g. from another SSID.
type inbox struct{}

func (inbox) Names() []string { return []string{"inbox"} }
func (inbox) Help() string    { return "inbox: get stored messages for you now" }
func (inbox) Run(c *bot.Ctx) ([]string, error) {
	bk := bucket(c.Bot)
	if bk == nil || len(pending(bk, c.From)) == 0 {
		return []string{"No messages for " + strings.ToUpper(c.From)}, nil
	}
	go deliver(c.Bot, c.From)
	return []string{fmt.Sprintf("%d message(s) follow", len(pending(bk, c.From)))}, nil
}

// deliver sends stored messages for call. Runs as a heard hook; returns
// fast when there is nothing to do.
func deliver(b *bot.Bot, call string) {
	bk := bucket(b)
	if bk == nil || b.Out == nil {
		return
	}
	call = strings.ToUpper(call)
	mu.Lock()
	l := pending(bk, call)
	if len(l) == 0 || inflight[call] {
		mu.Unlock()
		return
	}
	inflight[call] = true
	bk.Delete(call)
	mu.Unlock()
	go func() {
		defer func() {
			mu.Lock()
			delete(inflight, call)
			mu.Unlock()
		}()
		notify := b.Conf.Bool("saf.notify", true)
		for _, n := range l {
			b.Out.SendMessage(call, fmt.Sprintf("%s %s ago: %s", n.From, since(n.Time), n.Text))
			mDelivered.Inc()
			if notify {
				b.Out.SendMessage(n.From, fmt.Sprintf("Delivered to %s: %s", call, short(n.Text, 30)))
			}
		}
	}()
}

type expirer struct{}

func (expirer) Name() string { return "saf-expiry" }
func (expirer) Start(ctx context.Context, b *bot.Bot) error {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		expire(b, time.Now())
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func expire(b *bot.Bot, now time.Time) {
	bk := bucket(b)
	if bk == nil {
		return
	}
	keep := b.Conf.Duration("saf.keep", 7*24*time.Hour)
	mu.Lock()
	defer mu.Unlock()
	for _, k := range bk.Keys() {
		l := pending(bk, k)
		var fresh []Note
		for _, n := range l {
			if now.Sub(n.Time) < keep {
				fresh = append(fresh, n)
			} else {
				mExpired.Inc()
			}
		}
		switch {
		case len(fresh) == 0:
			bk.Delete(k)
		case len(fresh) < len(l):
			bk.Put(k, fresh)
		default:
			b.Watch(k) // keep the recipient in the filter after restarts
		}
	}
}

// Waiting returns recipients with pending messages, for the status page.
func Waiting(b *bot.Bot) []string {
	bk := bucket(b)
	if bk == nil {
		return nil
	}
	k := bk.Keys()
	sort.Strings(k)
	return k
}

func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-2] + ".."
}

func since(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
