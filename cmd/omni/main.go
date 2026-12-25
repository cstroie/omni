// Command omni is a multi-service APRS-IS message bot.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/store"
	"github.com/cstroie/omni/plugins/gateway"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	confPath := flag.String("c", "/etc/omni/omni.conf", "config file")
	console := flag.Bool("console", false, "interactive console; no APRS-IS connection")
	as := flag.String("as", "N0CALL", "console: sender callsign")
	showVer := flag.Bool("version", false, "print version and exit")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: omni [-c conf] [-console [-as CALL]]\n       omni passcode CALL\n       omni mail-in MAILDIR < message\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVer {
		fmt.Println("omni", version)
		return
	}
	if flag.NArg() == 2 && flag.Arg(0) == "passcode" {
		fmt.Println(aprs.Passcode(flag.Arg(1)))
		return
	}
	if flag.NArg() == 2 && flag.Arg(0) == "mail-in" {
		// MTA pipe: "omni-gw: |/usr/local/bin/omni mail-in /var/lib/omni/Maildir"
		if err := gateway.MailIn(flag.Arg(1), os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "omni mail-in:", err)
			os.Exit(75) // EX_TEMPFAIL: the MTA retries
		}
		return
	}
	if flag.NArg() > 0 {
		flag.Usage()
		os.Exit(2)
	}

	conf, err := loadConfig(*confPath, *console)
	if err != nil {
		fmt.Fprintln(os.Stderr, "omni:", err)
		os.Exit(1)
	}
	log := newLogger(conf)

	if *console {
		os.Exit(runConsole(conf, log, strings.ToUpper(*as)))
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := runDaemon(ctx, conf, log, *confPath); err != nil && ctx.Err() == nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
	log.Info("stopped")
}

// loadConfig reads the main file and the optional keys file next to it
// (aprsis.keys, default keys.conf). In console mode a missing config is fine.
func loadConfig(path string, console bool) (*config.Config, error) {
	conf, err := config.Load(path)
	if err != nil {
		if !console || !os.IsNotExist(err) {
			return nil, err
		}
		conf = config.New()
	}
	keys := conf.String("bot.keys", "")
	if keys == "" {
		keys = strings.TrimSuffix(path, "omni.conf") + "keys.conf"
	}
	if err := conf.Merge(keys); err != nil {
		return nil, err
	}
	return conf, nil
}

// logLevel is shared by the logger so SIGHUP can change it live.
var logLevel slog.LevelVar

func setLogLevel(conf *config.Config) {
	lvl := slog.LevelInfo
	switch strings.ToLower(conf.String("log.level", "info")) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}
	logLevel.Set(lvl)
}

func newLogger(conf *config.Config) *slog.Logger {
	setLogLevel(conf)
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: &logLevel}))
}

// consoleOut prints what would be sent over APRS.
type consoleOut struct{ maxParts int }

func (o consoleOut) SendMessage(to, text string) { o.reply(to, []string{text}) }
func (o consoleOut) SendRaw(payload string)      { fmt.Printf("  -> raw: %s\n", payload) }

func (o consoleOut) reply(to string, lines []string) {
	for _, p := range split(lines, o.maxParts) {
		fmt.Printf("  -> %s: %s\n", to, p)
	}
}

func runConsole(conf *config.Config, log *slog.Logger, as string) int {
	st, err := store.Open(conf.String("store.dir", ""))
	if err != nil {
		log.Error("store", "err", err)
		return 1
	}
	defer st.Close()
	if !conf.Has("bot.rate_burst") {
		conf.Set("bot.rate_burst", "1000") // no rate limit at the console
	}
	out := consoleOut{maxParts: conf.Int("bot.max_parts", 3)}
	b := bot.New(conf, st, log, out, version)

	// Start only the services that download data (repeaters, satellites):
	// gateways and pollers would send or consume real traffic.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, s := range b.Services() {
		if _, ok := s.(bot.Offline); !ok {
			continue
		}
		go func(s bot.Service) {
			if err := s.Start(ctx, b); err != nil && ctx.Err() == nil {
				log.Error("service stopped", "service", s.Name(), "err", err)
			}
		}(s)
	}
	fmt.Printf("%s %s console, sending as %s. Ctrl-D to quit.\n", b.Name, version, as)
	sc := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print(as + "> ")
		if !sc.Scan() {
			fmt.Println()
			return 0
		}
		text := aprs.Sanitize(sc.Text())
		lines := b.Handle(context.Background(), as, text)
		for _, p := range split(lines, b.MaxParts(text)) {
			fmt.Printf("  -> %s: %s\n", as, p)
		}
	}
}
