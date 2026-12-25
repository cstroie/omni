// Package exec turns external programs into commands, qrmbot style:
//
//	[exec.fortune]
//	cmd = /usr/games/fortune -s
//	help = fortune: a short fortune
//	aliases = fort
//	timeout = 10s
//
// The program runs without a shell. Arguments are the command line split
// on spaces, then the user's words. Environment: OMNI_FROM (sender call),
// OMNI_LAT/OMNI_LON (sender position, if known), PATH, LANG=C. The first
// lines of stdout (at most 1 KiB) are the reply.
package exec

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
)

func init() { bot.RegisterFactory(build) }

func build(conf *config.Config, log *slog.Logger) []bot.Command {
	var out []bot.Command
	for _, name := range conf.Sections("exec") {
		p := "exec." + name + "."
		argv := strings.Fields(conf.String(p+"cmd", ""))
		if len(argv) == 0 {
			log.Warn("exec command without cmd", "name", name)
			continue
		}
		names := append([]string{strings.ToLower(name)}, conf.List(p+"aliases")...)
		out = append(out, &cmd{
			names:   names,
			help:    conf.String(p+"help", name+": external command"),
			argv:    argv,
			timeout: conf.Duration(p+"timeout", 10*time.Second),
			noArgs:  !conf.Bool(p+"args", true),
		})
	}
	return out
}

type cmd struct {
	names   []string
	help    string
	argv    []string
	timeout time.Duration
	noArgs  bool
}

func (c *cmd) Names() []string { return c.names }
func (c *cmd) Help() string    { return c.help }

// limitedBuffer keeps the first n bytes written.
type limitedBuffer struct {
	bytes.Buffer
	n int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.n - l.Len(); room > 0 {
		if len(p) > room {
			l.Buffer.Write(p[:room])
		} else {
			l.Buffer.Write(p)
		}
	}
	return len(p), nil
}

func (c *cmd) Run(x *bot.Ctx) ([]string, error) {
	ctx, cancel := context.WithTimeout(x, c.timeout)
	defer cancel()
	args := append([]string{}, c.argv[1:]...)
	if !c.noArgs {
		for _, a := range x.Args {
			// No option injection: user words never start with "-".
			args = append(args, strings.TrimLeft(a, "-"))
		}
	}
	e := exec.CommandContext(ctx, c.argv[0], args...)
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C", "OMNI_FROM=" + strings.ToUpper(x.From)}
	if p, err := x.Bot.Loc.Station(x, x.From); err == nil {
		env = append(env, fmt.Sprintf("OMNI_LAT=%.5f", p.Lat), fmt.Sprintf("OMNI_LON=%.5f", p.Lon))
	}
	e.Env = env
	out := &limitedBuffer{n: 1024}
	e.Stdout = out
	e.WaitDelay = time.Second
	err := e.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("timed out")
	}
	var lines []string
	for _, l := range strings.Split(out.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if err != nil && len(lines) == 0 {
		return nil, fmt.Errorf("failed: %v", err)
	}
	return lines, nil
}
