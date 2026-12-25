package main

import (
	"context"
	"fmt"
	"hash/crc32"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/aprsis"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/msg"
	"github.com/cstroie/omni/internal/stats"
	"github.com/cstroie/omni/internal/status"
	"github.com/cstroie/omni/internal/store"
)

var (
	mMsgRx    = stats.NewCounter("omni_msg_rx_total", "Messages received for the bot")
	mMsgDup   = stats.NewCounter("omni_msg_dup_total", "Duplicate messages ignored (re-acked)")
	mAckRx    = stats.NewCounter("omni_ack_rx_total", "Acks received for our messages")
	mAckTx    = stats.NewCounter("omni_ack_tx_total", "Acks sent")
	mMsgTx    = stats.NewCounter("omni_msg_tx_total", "Message parts sent (first transmission)")
	mRetry    = stats.NewCounter("omni_msg_retry_total", "Message retransmissions")
	mTxDrop   = stats.NewCounter("omni_tx_dropped_total", "Lines dropped: transmit queue full")
	mBeacons  = stats.NewCounter("omni_beacons_total", "Beacons sent")
	mPosHeard = stats.NewCounter("omni_positions_heard_total", "Position packets received")
)

// ToCall identifies OMNI as the APRS destination (experimental APZ range
// until a tocall is registered).
const ToCall = "APZOMN"

// split converts reply lines to APRS-safe message parts, at most maxParts.
func split(lines []string, maxParts int) []string {
	clean := make([]string, len(lines))
	for i, l := range lines {
		clean[i] = aprs.ASCII(aprs.Sanitize(l))
	}
	return msg.SplitLines(clean, msg.MaxText, maxParts)
}

// daemon wires the APRS-IS client, message engine and bot together.
type daemon struct {
	conf     *config.Config
	log      *slog.Logger
	is       *aprsis.Client
	eng      *msg.Engine
	bot      *bot.Bot
	name     string
	tx       chan string
	track    *tracker
	wg       sync.WaitGroup
	services []string // started services, by name
}

// restartKeys are settings read once at startup: a reload reports when
// they change and keeps their old values.
var restartKeys = []string{"aprsis.call", "aprsis.servers", "aprsis.passcode",
	"aprsis.filter", "aprsis.track_keep", "aprsis.track_max", "aprsis.keys",
	"bot.name", "bot.owner", "bot.keys", "store.dir", "http.listen", "http.public_listen",
	"mail.maildir", "mail.poll"}

// needsRestart reports whether a change to key k cannot be applied live.
// The Telegram poller only starts with a token: setting the first one
// needs a restart, changing it does not.
func needsRestart(conf *config.Config, k string) bool {
	if k == "telegram.token" {
		return conf.String(k, "") == ""
	}
	return slices.Contains(restartKeys, k)
}

func runDaemon(ctx context.Context, conf *config.Config, log *slog.Logger, confPath string) error {
	name := strings.ToUpper(conf.String("bot.name", "OMNI"))
	login := strings.ToUpper(conf.String("aprsis.call", name))
	pass := conf.Int("aprsis.passcode", -1)
	if pass < 0 {
		return fmt.Errorf("aprsis.passcode not set (run: omni passcode %s)", login)
	}
	if conf.String("bot.owner", "") == "" {
		return fmt.Errorf("bot.owner (operator callsign) is required")
	}
	servers := conf.List("aprsis.servers")
	if len(servers) == 0 {
		servers = []string{"rotate.aprs2.net:14580"}
	}
	filter := conf.String("aprsis.filter", "g/"+name)

	st, err := store.Open(conf.String("store.dir", "/var/lib/omni"))
	if err != nil {
		return err
	}
	defer st.Close()

	d := &daemon{
		conf: conf, log: log, name: name,
		eng: msg.NewEngine(),
		tx:  make(chan string, 256),
		is: &aprsis.Client{Servers: servers, Call: login, Pass: pass, Filter: filter,
			Software: "OMNI", Version: version, Log: log},
	}
	d.bot = bot.New(conf, st, log, d, version)
	if d.track, err = newTracker(conf, st, filter, d.is.SetFilter); err != nil {
		return err
	}
	d.is.Filter = d.track.Filter()
	d.bot.OnWatch = d.track.Touch

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)

	for _, s := range d.bot.Services() {
		s := s
		d.services = append(d.services, s.Name())
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			if err := s.Start(ctx, d.bot); err != nil && ctx.Err() == nil {
				log.Error("service stopped", "service", s.Name(), "err", err)
			}
		}()
	}
	d.wg.Add(2)
	go func() { defer d.wg.Done(); d.transmitter(ctx) }()
	go func() { defer d.wg.Done(); d.scheduler(ctx, hup, confPath) }()

	d.startHTTP(ctx, st)
	log.Info("starting", "name", name, "login", login, "version", version, "commands", len(d.bot.Commands()))
	err = d.is.Run(ctx, d.receive)
	d.wg.Wait()
	return err
}

// transmitter paces outgoing lines.
func (d *daemon) transmitter(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case line := <-d.tx:
			if err := d.is.Send(line); err != nil {
				d.log.Warn("tx failed", "err", err, "line", line)
			} else {
				d.log.Debug("tx", "line", line)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(d.conf.Duration("aprsis.tx_gap", 1500*time.Millisecond)):
			}
		}
	}
}

func (d *daemon) queue(payload string) {
	line := aprs.Header(d.name, ToCall, "TCPIP*") + ":" + payload
	select {
	case d.tx <- line:
	default:
		mTxDrop.Inc()
		d.log.Warn("tx queue full, dropping", "line", line)
	}
}

// SendRaw implements bot.RawSender (bulletins).
func (d *daemon) SendRaw(payload string) { d.queue(payload) }

// SendMessage implements bot.Sender: segment, assign ids, track for retry.
func (d *daemon) SendMessage(to, text string) { d.reply(to, []string{text}) }

func (d *daemon) reply(to string, lines []string) {
	d.replyN(to, lines, d.conf.Int("bot.max_parts", 3))
}

// replyN sends lines in at most max message parts.
func (d *daemon) replyN(to string, lines []string, max int) {
	for _, part := range split(lines, max) {
		id := d.eng.NextID()
		d.eng.Track(to, part, id)
		mMsgTx.Inc()
		d.queue(aprs.MessagePayload(to, part, id))
	}
}

func (d *daemon) scheduler(ctx context.Context, hup <-chan os.Signal, confPath string) {
	retry := time.NewTicker(5 * time.Second)
	defer retry.Stop()
	every := d.conf.Duration("beacon.interval", 30*time.Minute)
	beacon := time.NewTicker(every)
	defer beacon.Stop()
	first := time.After(30 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return
		case <-retry.C:
			for _, o := range d.eng.Due() {
				mRetry.Inc()
				d.queue(aprs.MessagePayload(o.To, o.Text, o.ID))
			}
		case <-first:
			d.beacon()
		case <-beacon.C:
			d.beacon()
		case <-hup:
			d.reload(confPath)
			if e := d.conf.Duration("beacon.interval", 30*time.Minute); e != every && e > 0 {
				every = e
				beacon.Reset(every)
			}
		}
	}
}

func (d *daemon) beacon() {
	mBeacons.Inc()
	c := d.conf
	status := c.String("beacon.status", fmt.Sprintf("%s multi-service bot. Send ? for help. Op %s",
		d.name, strings.ToUpper(c.String("bot.owner", ""))))
	if c.Has("beacon.lat") && c.Has("beacon.lon") {
		sym := c.String("beacon.symbol", "/?")
		if len(sym) != 2 {
			sym = "/?"
		}
		d.queue(aprs.PositionPayload(c.Float("beacon.lat", 0), c.Float("beacon.lon", 0),
			sym[0], sym[1], c.String("beacon.comment", "OMNI APRS bot"), true))
	}
	d.queue(aprs.StatusPayload(status))
}

// reload re-reads the configuration files and applies them live. Keys
// read only at startup (restartKeys, and the set of services) keep their
// old values; the log says which of them changed. Values are never
// logged, only key names: keys.conf holds secrets.
func (d *daemon) reload(path string) {
	conf, err := loadConfig(path, false)
	if err != nil {
		d.log.Error("reload failed, config unchanged", "err", err)
		return
	}
	var restart []string
	for _, k := range keysOf(d.conf, conf) {
		if needsRestart(d.conf, k) {
			restart = append(restart, k)
			if v, ok := d.conf.Lookup(k); ok {
				conf.Set(k, v)
			} else {
				conf.Delete(k)
			}
		}
	}
	changed := d.conf.Replace(conf)
	setLogLevel(d.conf)
	d.bot.Reload()
	var now []string
	for _, s := range d.bot.Services() {
		now = append(now, s.Name())
	}
	if strings.Join(now, ",") != strings.Join(d.services, ",") {
		restart = append(restart, "bot.disable (services)")
	}
	if len(changed) == 0 && len(restart) == 0 {
		d.log.Info("config reloaded, no changes")
		return
	}
	if len(changed) > 0 {
		d.log.Info("config reloaded", "applied", strings.Join(changed, ","))
	}
	if len(restart) > 0 {
		d.log.Warn("config changes need a restart", "keys", strings.Join(restart, ","))
	}
}

// keysOf returns the keys that differ between a and b.
func keysOf(a, b *config.Config) []string {
	var out []string
	for _, k := range a.Keys() {
		va, _ := a.Lookup(k)
		if vb, ok := b.Lookup(k); !ok || va != vb {
			out = append(out, k)
		}
	}
	for _, k := range b.Keys() {
		if !a.Has(k) {
			out = append(out, k)
		}
	}
	return out
}

// receive handles one APRS-IS line.
func (d *daemon) receive(line string) {
	p, err := aprs.Parse(line)
	if err != nil {
		return
	}
	if p.Kind == aprs.KindPosition || p.Kind == aprs.KindObject {
		mPosHeard.Inc()
		d.bot.Loc.Heard(p, time.Now())
		d.bot.Heard(p.Src)
		return
	}
	if p.Addressee != d.name && p.Addressee != d.is.Call {
		return
	}
	switch p.Kind {
	case aprs.KindAck, aprs.KindRej:
		if d.eng.Ack(p.Src, p.MsgID) {
			mAckRx.Inc()
			d.log.Debug("acked", "from", p.Src, "id", p.MsgID)
		}
	case aprs.KindMessage:
		d.log.Info("rx", "from", p.Src, "text", p.Text, "id", p.MsgID)
		mMsgRx.Inc()
		if p.ReplyAck != "" {
			d.eng.Ack(p.Src, p.ReplyAck)
		}
		if p.MsgID != "" {
			mAckTx.Inc()
			d.queue(aprs.AckPayload(p.Src, p.MsgID))
		}
		dupKey := p.MsgID
		if dupKey == "" {
			// No id: dedupe on content, as IGates may deliver copies.
			dupKey = fmt.Sprintf("~%08x", crc32.ChecksumIEEE([]byte(strings.ToLower(p.Text))))
		}
		if d.eng.Incoming(p.Src, dupKey) {
			mMsgDup.Inc()
			return
		}
		if strings.EqualFold(p.Src, d.name) || strings.EqualFold(p.Src, d.is.Call) {
			return // never talk to ourselves
		}
		d.track.Touch(p.Src)
		d.bot.Heard(p.Src)
		go func(from, text string) {
			d.replyN(from, d.bot.Handle(context.Background(), from, text), d.bot.MaxParts(text))
		}(p.Src, p.Text)
	}
}

// startHTTP starts the optional web servers: http.listen serves all pages
// (keep it private), http.public_listen only /commands and /healthz.
func (d *daemon) startHTTP(ctx context.Context, st *store.Store) {
	srv := &status.Server{
		Bot: d.bot, Log: d.log,
		Healthy: d.is.Connected,
		Info: func() status.Info {
			return status.Info{
				APRSIS:      d.is.Status(),
				Tracked:     d.track.Count(),
				Positions:   d.bot.Loc.Count(),
				PendingAcks: d.eng.Pending(),
				TxQueue:     len(d.tx),
				StoreDir:    d.conf.String("store.dir", "/var/lib/omni"),
			}
		},
	}
	for _, l := range []struct {
		key string
		h   func() http.Handler
	}{{"http.listen", srv.Private}, {"http.public_listen", srv.Public}} {
		addr := d.conf.String(l.key, "")
		if addr == "" {
			continue
		}
		h := l.h()
		d.wg.Add(1)
		go func(key, addr string) {
			defer d.wg.Done()
			if err := status.Serve(ctx, addr, h, d.log); err != nil {
				d.log.Error("http server failed", "key", key, "addr", addr, "err", err)
			}
		}(l.key, addr)
	}
}
