// Package core provides basic commands: ping, ver, utc.
package core

import (
	"fmt"
	"time"

	"github.com/cstroie/omni/internal/bot"
)

func init() {
	bot.Register(ping{})
	bot.Register(ver{})
	bot.Register(utc{})
}

type ping struct{}

func (ping) Names() []string { return []string{"ping"} }
func (ping) Help() string    { return "ping: check the bot is alive" }
func (ping) Run(c *bot.Ctx) ([]string, error) {
	if c.Text != "" {
		return []string{"pong " + c.Text}, nil
	}
	return []string{"pong"}, nil
}

type ver struct{}

func (ver) Names() []string { return []string{"ver", "version", "info"} }
func (ver) Help() string    { return "ver: bot version, uptime, operator" }
func (ver) Run(c *bot.Ctx) ([]string, error) {
	s := fmt.Sprintf("%s %s up %s", c.Bot.Name, c.Bot.Version, Uptime(time.Since(c.Bot.Started)))
	if c.Bot.Owner != "" {
		s += " op " + c.Bot.Owner
	}
	return []string{s}, nil
}

type utc struct{}

func (utc) Names() []string { return []string{"utc", "time"} }
func (utc) Help() string    { return "utc: current UTC date and time" }
func (utc) Run(c *bot.Ctx) ([]string, error) {
	now := time.Now().UTC()
	return []string{now.Format("2006-01-02 15:04:05Z Mon") + fmt.Sprintf(" doy %d", now.YearDay())}, nil
}

// Uptime formats a duration as "3d4h", "5h12m" or "7m".
func Uptime(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m >= 1440:
		return fmt.Sprintf("%dd%dh", m/1440, m%1440/60)
	case m >= 60:
		return fmt.Sprintf("%dh%dm", m/60, m%60)
	default:
		return fmt.Sprintf("%dm", m)
	}
}
