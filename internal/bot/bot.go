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
	"sync/atomic"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/locate"
	"github.com/cstroie/omni/internal/stats"
	"github.com/cstroie/omni/internal/store"
	"github.com/cstroie/omni/internal/web"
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

// Offline is implemented by services that are safe in console mode: they
// only download or tidy local data, never send or consume anything.
type Offline interface{ Offline() }

// PartsLimiter is implemented by commands whose replies may use a
// different number of messages than bot.max_parts (def).
type PartsLimiter interface{ MaxParts(b *Bot, def int) int }

// MaxParts is the message limit for the reply to text: bot.max_parts,
// unless its command sets its own.
func (b *Bot) MaxParts(text string) int {
	def := b.Conf.Int("bot.max_parts", 3)
	word, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	if c, ok := b.Lookup(word); ok {
		if l, ok := c.(PartsLimiter); ok {
			return l.MaxParts(b, def)
		}
	}
	return def
}

// RawArgs is implemented by commands whose arguments may end in
// "imperial" or "metric" as data, not as a units suffix.
type RawArgs interface{ RawArgs() }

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

// StatusSection is a table a plugin adds to the private status page.
type StatusSection struct {
	Title   string     `json:"title"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	Empty   string     `json:"-"` // shown when there are no rows
}

var statusFuncs []func(b *Bot) StatusSection

// RegisterStatus adds a status page section; plugins call it from init().
func RegisterStatus(f func(b *Bot) StatusSection) {
	regMu.Lock()
	statusFuncs = append(statusFuncs, f)
	regMu.Unlock()
}

// StatusSections returns the plugin sections of the status page.
func (b *Bot) StatusSections() []StatusSection {
	regMu.Lock()
	fs := append([]func(*Bot) StatusSection(nil), statusFuncs...)
	regMu.Unlock()
	out := make([]StatusSection, 0, len(fs))
	for _, f := range fs {
		out = append(out, f(b))
	}
	return out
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
	Web     *web.Client
	Loc     *locate.Resolver
	OnWatch func(call string) // set by the daemon: add call to the filter

	cmds    atomic.Pointer[cmdSet] // swapped whole by Reload
	limiter *limiter
	unknown *limiter // suppresses stations sending repeated bad commands
}

// cmdSet is the enabled commands: by lower-case name and alias, and the
// canonical names sorted.
type cmdSet struct {
	byName map[string]Command
	order  []string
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
		limiter: newLimiter(conf.Int("bot.rate_burst", 5), conf.Duration("bot.rate_every", 12*time.Second)),
		unknown: newLimiter(3, 200*time.Second), // 3 per 10 minutes
	}
	b.Web = web.New(fmt.Sprintf("OMNI-APRS-bot/%s (+https://github.com/cstroie/omni)", version))
	var pos *store.Bucket
	if st != nil {
		var err error
		if pos, err = st.Bucket("pos"); err != nil {
			log.Warn("position store", "err", err)
		}
	}
	b.Loc = locate.NewResolver(b.Web, pos, "")
	b.Loc.Home = func(call string) string { return b.GetPrefs(call).Home }
	b.apply()
	return b
}

// Reload applies b.Conf after it has been replaced with a reloaded file:
// enabled commands ([exec.*] and bot.disable), rate limits and lookup
// sources. Settings that commands read on each call need nothing.
// bot.name and bot.owner keep their startup values.
func (b *Bot) Reload() { b.apply() }

func (b *Bot) apply() {
	conf := b.Conf
	b.limiter.set(conf.Int("bot.rate_burst", 5), conf.Duration("bot.rate_every", 12*time.Second))
	// An empty aprsfi.url keeps the default; an empty geo.url turns
	// geocoding off.
	aprsfiURL := conf.String("aprsfi.url", "")
	if aprsfiURL == "" {
		aprsfiURL = locate.DefaultAPRSfiURL
	}
	b.Loc.SetSources(conf.String("aprsfi.key", ""), aprsfiURL, conf.String("geo.url", locate.DefaultGeoURL))
	b.cmds.Store(b.build())
}

// timeout is the time limit for one command (bot.timeout).
func (b *Bot) timeout() time.Duration { return b.Conf.Duration("bot.timeout", 20*time.Second) }

// build makes the command set from the registry and configuration.
func (b *Bot) build() *cmdSet {
	conf, log := b.Conf, b.Log
	set := &cmdSet{byName: map[string]Command{}}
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
		set.order = append(set.order, names[0])
		for _, n := range names {
			set.byName[strings.ToLower(n)] = c
		}
	}
	for _, f := range factories {
		for _, c := range f(conf, log) {
			names := c.Names()
			if len(names) == 0 || disabled[names[0]] {
				continue
			}
			if _, dup := set.byName[strings.ToLower(names[0])]; dup {
				log.Warn("configured command name already taken", "cmd", names[0])
				continue
			}
			set.order = append(set.order, names[0])
			for _, n := range names {
				if _, dup := set.byName[strings.ToLower(n)]; !dup {
					set.byName[strings.ToLower(n)] = c
				}
			}
		}
	}
	sort.Strings(set.order)
	return set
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
func (b *Bot) Commands() []string { return append([]string(nil), b.cmds.Load().order...) }

// Lookup finds a command by name or alias.
func (b *Bot) Lookup(name string) (Command, bool) {
	c, ok := b.cmds.Load().byName[strings.ToLower(name)]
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
	cmd, ok := b.Lookup(word)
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
	imperial := b.imperial(from)
	args := strings.Fields(rest)
	if _, raw := cmd.(RawArgs); raw {
		// Command parses "imperial"/"metric" itself.
	} else if n := len(args); n > 0 {
		switch strings.ToLower(args[n-1]) {
		case "imperial", "imp":
			imperial, args = true, args[:n-1]
			rest = strings.Join(args, " ")
		case "metric":
			imperial, args = false, args[:n-1]
			rest = strings.Join(args, " ")
		}
	}
	cctx, cancel := context.WithTimeout(ctx, b.timeout())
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

// Prefs are a station's saved preferences (set command).
type Prefs struct {
	Units string `json:"u,omitempty"` // metric, imperial
	Home  string `json:"h,omitempty"` // location used when no position is heard
}

func (b *Bot) prefsBucket() *store.Bucket {
	if b.Store == nil {
		return nil
	}
	bk, _ := b.Store.Bucket("prefs")
	return bk
}

// GetPrefs returns call's preferences (by base callsign).
func (b *Bot) GetPrefs(call string) Prefs {
	var p Prefs
	if bk := b.prefsBucket(); bk != nil {
		bk.Get(aprs.BaseCall(call), &p)
	}
	return p
}

// SetPrefs saves call's preferences.
func (b *Bot) SetPrefs(call string, p Prefs) error {
	bk := b.prefsBucket()
	if bk == nil {
		return fmt.Errorf("storage is not configured")
	}
	if p == (Prefs{}) {
		return bk.Delete(aprs.BaseCall(call))
	}
	return bk.Put(aprs.BaseCall(call), p)
}

func (b *Bot) imperial(from string) bool {
	if u := b.GetPrefs(from).Units; u != "" {
		return u == "imperial"
	}
	return strings.EqualFold(b.Conf.String("bot.units", "metric"), "imperial")
}

// fallback tries the registered fallbacks for non-command text.
func (b *Bot) fallback(ctx context.Context, from, text string) ([]string, bool) {
	imperial := b.imperial(from)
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
		cctx, cancel := context.WithTimeout(ctx, b.timeout())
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
	set := b.cmds.Load()
	out := make([]CommandInfo, 0, len(set.order))
	for _, n := range set.order {
		c := set.byName[n]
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
	if n, err := strconv.Atoi(strings.TrimSpace(arg)); err == nil {
		return b.helpPage(n)
	}
	if arg != "" {
		c, ok := b.Lookup(strings.Fields(arg)[0])
		if !ok {
			return []string{fmt.Sprintf("No command %q. Send ? for list.", arg)}
		}
		h := c.Help()
		if names := c.Names(); len(names) > 1 {
			h += " (aka " + strings.Join(names[1:], ",") + ")"
		}
		return []string{h}
	}
	return b.helpPage(1)
}

// helpPage returns page n of the command list: each page fits in
// bot.max_parts messages and ends with how to get the next one.
func (b *Bot) helpPage(n int) []string {
	max := b.Conf.Int("bot.max_parts", 3)
	final := "Send ? <cmd> for help."
	if url := b.Conf.String("bot.help_url", ""); url != "" {
		final = "? <cmd> for help. All: " + url
	}
	pack := func(head string, names []string, tail string) []string {
		w := append(append([]string{head}, names...), tail)
		return Pack(w, " ", 67)
	}
	names := b.cmds.Load().order
	for page, i := 1, 0; i < len(names) || page == 1; page++ {
		head := "Cmds:"
		if page > 1 {
			head = fmt.Sprintf("Cmds %d:", page)
		}
		if l := pack(head, names[i:], final); len(l) <= max {
			if page == n {
				return l
			}
			break
		}
		more := fmt.Sprintf("More: ? %d", page+1)
		j := i + 1
		for j < len(names) && len(pack(head, names[i:j+1], more)) <= max {
			j++
		}
		if page == n {
			return pack(head, names[i:j], more)
		}
		i = j
	}
	return []string{fmt.Sprintf("No help page %d. Send ? for list.", n)}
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
