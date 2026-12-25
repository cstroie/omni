// Package bot holds the command registry and dispatcher.
package bot

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/aprs/internal/aprs"
	"github.com/cstroie/aprs/internal/config"
	"github.com/cstroie/aprs/internal/locate"
	"github.com/cstroie/aprs/internal/stats"
	"github.com/cstroie/aprs/internal/store"
	"github.com/cstroie/aprs/internal/web"
)

// Command is one bot command. Run returns reply lines; each line is
// segmented to APRS message length by the caller.
type Command interface {
	Names() []string // first is the canonical name; rest are aliases
	Help() string    // one line: usage and purpose, fits in one message
	Run(c *Ctx) ([]string, error)
}

// Service is a background task (gateway, poller) started with the bot.
type Service interface {
	Name() string
	Start(ctx context.Context, b *Bot) error
}

// Sender delivers a message to an APRS station.
type Sender interface {
	SendMessage(to, text string)
}

// RawSender is implemented by outputs that can send any APRS payload
// (bulletins, objects). Optional.
type RawSender interface {
	SendRaw(payload string)
}

// HeardHook is called (synchronously, keep it fast) for every station
// the bot hears, by position or by message.
type HeardHook func(b *Bot, call string)

var heardHooks []HeardHook

// RegisterHeard adds a heard hook; plugins call it from init().
func RegisterHeard(h HeardHook) {
	regMu.Lock()
	heardHooks = append(heardHooks, h)
	regMu.Unlock()
}

// Heard runs the heard hooks for call.
func (b *Bot) Heard(call string) {
	regMu.Lock()
	hs := heardHooks
	regMu.Unlock()
	for _, h := range hs {
		h(b, call)
	}
}

// Watch asks the APRS-IS link to receive packets from call (it adds the
// station to the server-side filter). No-op without a link.
func (b *Bot) Watch(call string) {
	if b.OnWatch != nil {
		b.OnWatch(call)
	}
}

// IsAdmin reports whether call (any SSID) is the owner or in bot.admins.
// APRS-IS sender calls are not authenticated: admin commands must be
// harmless if spoofed.
func (b *Bot) IsAdmin(call string) bool {
	base := aprs.BaseCall(call)
	if b.Owner != "" && base == aprs.BaseCall(b.Owner) {
		return true
	}
	for _, a := range b.Conf.List("bot.admins") {
		if strings.EqualFold(aprs.BaseCall(a), base) {
			return true
		}
	}
	return false
}

// Ctx is the per-invocation context.
type Ctx struct {
	context.Context
	Bot  *Bot
	From string   // sender callsign with SSID, upper case
	Cmd  string   // command word as typed, lower case
	Args []string // remaining words
	Text string   // full text after the command word

	// Imperial is true if the user asked for imperial units (trailing
	// "imperial"/"imp") or it is the configured default ("metric" overrides).
	Imperial bool
}

var (
	mCommand = stats.NewTimerVec("omni_command", "Bot commands", "cmd")
	mLimited = stats.NewCounter("omni_rate_limited_total", "Requests refused by the rate limiter")
	mUnknown = stats.NewCounter("omni_unknown_commands_total", "Unknown commands")
	mMuted   = stats.NewCounter("omni_muted_total", "Unknown commands ignored (station muted)")
)

var (
	regMu     sync.Mutex
	commands  []Command
	services  []Service
	fallbacks []Fallback
)

// Fallback handles text that is not a command (e.g. a bare location
// means weather). It returns ok=false to pass. Ctx.Cmd is "" and
// Ctx.Args/Text hold the whole message.
type Fallback struct {
	Name string // reported in metrics as the command name
	Run  func(c *Ctx) (lines []string, ok bool, err error)
}

// RegisterFallback adds a fallback; plugins call it from init().
// Fallbacks are tried in registration order.
func RegisterFallback(f Fallback) {
	regMu.Lock()
	fallbacks = append(fallbacks, f)
	regMu.Unlock()
}

// Register adds a command; plugins call it from init().
func Register(c Command) {
	regMu.Lock()
	commands = append(commands, c)
	regMu.Unlock()
}

// Factory builds commands from configuration (e.g. [exec.*] sections).
type Factory func(conf *config.Config, log *slog.Logger) []Command

var factories []Factory

// RegisterFactory adds a command factory; plugins call it from init().
// Factory commands never replace compiled-in command names.
func RegisterFactory(f Factory) {
	regMu.Lock()
	factories = append(factories, f)
	regMu.Unlock()
}

// RegisterService adds a background service; plugins call it from init().
func RegisterService(s Service) {
	regMu.Lock()
	services = append(services, s)
	regMu.Unlock()
}

// Bot dispatches incoming text to commands.
type Bot struct {
	Name    string // APRS alias, e.g. OMNI
	Owner   string // operator callsign
	Version string
	Started time.Time
	Conf    *config.Config
	Store   *store.Store
	Log     *slog.Logger
	Out     Sender
	Timeout time.Duration
	Web     *web.Client
	Loc     *locate.Resolver
	OnWatch func(call string) // set by the daemon: add call to the filter

	cmds    map[string]Command
	order   []string
	limiter *limiter
	unknown *limiter // suppresses stations sending repeated bad commands
}

// New builds a bot from registered commands, minus those listed in
// config key bot.disable.
func New(conf *config.Config, st *store.Store, log *slog.Logger, out Sender, version string) *Bot {
	b := &Bot{
		Name:    strings.ToUpper(conf.String("bot.name", "OMNI")),
		Owner:   strings.ToUpper(conf.String("bot.owner", "")),
		Version: version,
		Started: time.Now(),
		Conf:    conf,
		Store:   st,
		Log:     log,
		Out:     out,
		Timeout: conf.Duration("bot.timeout", 20*time.Second),
		cmds:    map[string]Command{},
		limiter: newLimiter(conf.Int("bot.rate_burst", 5), conf.Duration("bot.rate_every", 12*time.Second)),
		unknown: newLimiter(3, 200*time.Second), // 3 per 10 minutes
	}
	b.Web = web.New(fmt.Sprintf("OMNI-APRS-bot/%s (+https://github.com/cstroie/aprs)", version))
	var pos *store.Bucket
	if st != nil {
		var err error
		if pos, err = st.Bucket("pos"); err != nil {
			log.Warn("position store", "err", err)
		}
	}
	b.Loc = locate.NewResolver(b.Web, pos, conf.String("aprsfi.key", ""))
	if u := conf.String("aprsfi.url", ""); u != "" {
		b.Loc.APRSfiURL = u
	}
	if conf.Has("geo.url") {
		b.Loc.GeoURL = conf.String("geo.url", "")
	}
	disabled := map[string]bool{}
	for _, d := range conf.List("bot.disable") {
		disabled[strings.ToLower(d)] = true
	}
	regMu.Lock()
	defer regMu.Unlock()
	for _, c := range commands {
		names := c.Names()
		if len(names) == 0 || disabled[names[0]] {
			continue
		}
		b.order = append(b.order, names[0])
		for _, n := range names {
			b.cmds[strings.ToLower(n)] = c
		}
	}
	for _, f := range factories {
		for _, c := range f(conf, log) {
			names := c.Names()
			if len(names) == 0 || disabled[names[0]] {
				continue
			}
			if _, dup := b.cmds[strings.ToLower(names[0])]; dup {
				log.Warn("configured command name already taken", "cmd", names[0])
				continue
			}
			b.order = append(b.order, names[0])
			for _, n := range names {
				if _, dup := b.cmds[strings.ToLower(n)]; !dup {
					b.cmds[strings.ToLower(n)] = c
				}
			}
		}
	}
	sort.Strings(b.order)
	return b
}

// Services returns registered background services not disabled in config.
func (b *Bot) Services() []Service {
	disabled := map[string]bool{}
	for _, d := range b.Conf.List("bot.disable") {
		disabled[strings.ToLower(d)] = true
	}
	regMu.Lock()
	defer regMu.Unlock()
	var out []Service
	for _, s := range services {
		if !disabled[s.Name()] {
			out = append(out, s)
		}
	}
	return out
}

// Commands returns canonical command names, sorted.
func (b *Bot) Commands() []string { return append([]string(nil), b.order...) }

// Lookup finds a command by name or alias.
func (b *Bot) Lookup(name string) (Command, bool) {
	c, ok := b.cmds[strings.ToLower(name)]
	return c, ok
}

// Handle processes one message text from a station and returns replies.
// A nil result means stay silent.
func (b *Bot) Handle(ctx context.Context, from, text string) []string {
	from = strings.ToUpper(from)
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	switch b.limiter.allow(from, time.Now()) {
	case limitDrop:
		mLimited.Inc()
		return nil
	case limitWarn:
		mLimited.Inc()
		return []string{"Rate limit: slow down, try again in a minute."}
	}
	word, rest, _ := strings.Cut(text, " ")
	word = strings.ToLower(word)
	rest = strings.TrimSpace(rest)
	if word == "?" || word == "help" || word == "h" {
		mCommand.Observe("help", 0, nil)
		b.record(from, "help", rest, 0, nil)
		return b.help(rest)
	}
	cmd, ok := b.cmds[word]
	if !ok {
		if lines, handled := b.fallback(ctx, from, text); handled {
			return lines
		}
		mUnknown.Inc()
		if b.unknown.allow(from, time.Now()) != limitOK {
			mMuted.Inc()
			return nil
		}
		b.record(from, word, rest, 0, fmt.Errorf("unknown command"))
		return []string{fmt.Sprintf("Unknown command %q. Send ? for list.", word)}
	}
	imperial := strings.EqualFold(b.Conf.String("bot.units", "metric"), "imperial")
	args := strings.Fields(rest)
	if n := len(args); n > 0 {
		switch strings.ToLower(args[n-1]) {
		case "imperial", "imp":
			imperial, args = true, args[:n-1]
			rest = strings.Join(args, " ")
		case "metric":
			imperial, args = false, args[:n-1]
			rest = strings.Join(args, " ")
		}
	}
	cctx, cancel := context.WithTimeout(ctx, b.Timeout)
	defer cancel()
	c := &Ctx{Context: cctx, Bot: b, From: from, Cmd: word, Args: args, Text: rest, Imperial: imperial}
	start := time.Now()
	lines, err := safeRun(cmd, c)
	name := cmd.Names()[0]
	mCommand.Observe(name, time.Since(start), err)
	b.record(from, name, rest, time.Since(start), err)
	if err != nil {
		b.Log.Warn("command failed", "cmd", word, "from", from, "err", err)
		return []string{word + ": error: " + err.Error()}
	}
	return lines
}

// fallback tries the registered fallbacks for non-command text.
func (b *Bot) fallback(ctx context.Context, from, text string) ([]string, bool) {
	imperial := strings.EqualFold(b.Conf.String("bot.units", "metric"), "imperial")
	args := strings.Fields(text)
	if n := len(args); n > 1 {
		switch strings.ToLower(args[n-1]) {
		case "imperial", "imp":
			imperial, args = true, args[:n-1]
		case "metric":
			imperial, args = false, args[:n-1]
		}
	}
	regMu.Lock()
	fbs := append([]Fallback(nil), fallbacks...)
	regMu.Unlock()
	for _, f := range fbs {
		cctx, cancel := context.WithTimeout(ctx, b.Timeout)
		c := &Ctx{Context: cctx, Bot: b, From: from, Args: args, Text: strings.Join(args, " "), Imperial: imperial}
		start := time.Now()
		lines, ok, err := safeFallback(f, c)
		cancel()
		if !ok && err == nil {
			continue
		}
		mCommand.Observe(f.Name, time.Since(start), err)
		b.record(from, f.Name, c.Text, time.Since(start), err)
		if err != nil {
			return []string{f.Name + ": error: " + err.Error()}, true
		}
		return lines, true
	}
	return nil, false
}

func safeFallback(f Fallback, c *Ctx) (lines []string, ok bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			ok, err = true, fmt.Errorf("internal error")
			c.Bot.Log.Error("fallback panic", "fallback", f.Name, "panic", r)
		}
	}()
	return f.Run(c)
}

// record adds a request to the recent-activity log. Arguments are kept
// only if http.show_args is set (gateway messages may be private).
func (b *Bot) record(from, cmd, args string, d time.Duration, err error) {
	e := stats.Event{Time: time.Now(), From: from, Cmd: cmd, Dur: d}
	if b.Conf.Bool("http.show_args", false) {
		e.Args = args
	}
	if err != nil {
		e.Error = err.Error()
	}
	stats.Recent.Add(e)
}

// CommandInfo describes one command for documentation.
type CommandInfo struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	Help    string   `json:"help"`
}

// CommandList returns all enabled commands, sorted by name.
func (b *Bot) CommandList() []CommandInfo {
	out := make([]CommandInfo, 0, len(b.order))
	for _, n := range b.order {
		c := b.cmds[n]
		names := c.Names()
		out = append(out, CommandInfo{Name: names[0], Aliases: names[1:], Help: c.Help()})
	}
	return out
}

func safeRun(cmd Command, c *Ctx) (lines []string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error")
			c.Bot.Log.Error("command panic", "cmd", c.Cmd, "panic", r)
		}
	}()
	return cmd.Run(c)
}

func (b *Bot) help(arg string) []string {
	if arg != "" {
		c, ok := b.cmds[strings.ToLower(strings.Fields(arg)[0])]
		if !ok {
			return []string{fmt.Sprintf("No command %q. Send ? for list.", arg)}
		}
		h := c.Help()
		if names := c.Names(); len(names) > 1 {
			h += " (aka " + strings.Join(names[1:], ",") + ")"
		}
		return []string{h}
	}
	max := b.Conf.Int("bot.max_parts", 3)
	url := b.Conf.String("bot.help_url", "")
	tail := "Send ? <cmd> for help."
	if url != "" {
		tail = "? <cmd> for help. All: " + url
	}
	words := append([]string{"Cmds:"}, b.order...)
	words = append(words, tail)
	lines := Pack(words, " ", 67)
	if len(lines) <= max {
		return lines
	}
	// Too long: keep what fits and end with the tail on the last part.
	fit := Pack(words[:len(words)-1], " ", 67)
	out := fit[:max-1]
	last := Pack(append(strings.Fields(fit[max-1]), "..", tail), " ", 67)
	if len(last) > 1 {
		last = []string{tail}
	}
	return append(out, last[0])
}

// Pack joins items into lines of at most width runes separated by sep,
// never splitting an item (an item longer than width gets its own line).
func Pack(items []string, sep string, width int) []string {
	var out []string
	cur := ""
	for _, it := range items {
		switch {
		case cur == "":
			cur = it
		case len([]rune(cur))+len([]rune(sep))+len([]rune(it)) <= width:
			cur += sep + it
		default:
			out = append(out, cur)
			cur = it
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// TopN extracts a "topN" (or "N" 1-20) argument; it returns n (default
// def, max 10) and the remaining args.
func TopN(args []string, def int) (int, []string) {
	var rest []string
	n := def
	for _, a := range args {
		l := strings.ToLower(a)
		if strings.HasPrefix(l, "top") {
			if v, err := strconv.Atoi(l[3:]); err == nil && v > 0 {
				n = v
				continue
			}
		}
		rest = append(rest, a)
	}
	if n > 10 {
		n = 10
	}
	return n, rest
}
