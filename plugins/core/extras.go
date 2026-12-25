package core

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/cstroie/omni/internal/bot"
)

func init() {
	bot.Register(m8b{})
	bot.Register(set{})
}

var answers = []string{
	"It is certain.", "It is decidedly so.", "Without a doubt.", "Yes, definitely.",
	"You may rely on it.", "As I see it, yes.", "Most likely.", "Outlook good.", "Yes.",
	"Signs point to yes.", "Reply hazy, try again.", "Ask again later.",
	"Better not tell you now.", "Cannot predict now.", "Concentrate and ask again.",
	"Don't count on it.", "My reply is no.", "My sources say no.", "Outlook not so good.",
	"Very doubtful.", "QRM too high, ask again.", "Band is closed on that one.",
}

type m8b struct{}

func (m8b) Names() []string { return []string{"m8b", "8ball"} }
func (m8b) Help() string    { return "m8b <question>: magic 8-ball" }
func (m8b) Run(c *bot.Ctx) ([]string, error) {
	return []string{answers[rand.IntN(len(answers))]}, nil
}
func (m8b) RawArgs() {}

type set struct{}

func (set) Names() []string { return []string{"set", "prefs"} }
func (set) RawArgs()        {}
func (set) Help() string {
	return "set [units metric/imperial] [home <loc>/off]: your preferences"
}
func (set) Run(c *bot.Ctx) ([]string, error) {
	p := c.Bot.GetPrefs(c.From)
	show := func() []string {
		u, h := p.Units, p.Home
		if u == "" {
			u = "default"
		}
		if h == "" {
			h = "none"
		}
		return []string{fmt.Sprintf("Prefs: units %s, home %s", u, h)}
	}
	if len(c.Args) == 0 {
		return show(), nil
	}
	switch strings.ToLower(c.Args[0]) {
	case "units", "unit":
		if len(c.Args) != 2 {
			return nil, fmt.Errorf("usage: set units metric/imperial/default")
		}
		switch u := strings.ToLower(c.Args[1]); u {
		case "metric", "imperial":
			p.Units = u
		case "default", "off":
			p.Units = ""
		default:
			return nil, fmt.Errorf("units: metric or imperial")
		}
	case "home", "qth":
		if len(c.Args) < 2 {
			return nil, fmt.Errorf("usage: set home <grid/lat,lon/place>/off")
		}
		loc := strings.Join(c.Args[1:], " ")
		if strings.EqualFold(loc, "off") {
			p.Home = ""
			break
		}
		if len(loc) > 40 {
			return nil, fmt.Errorf("location too long")
		}
		if _, err := c.Bot.Loc.Resolve(c, c.From, loc); err != nil {
			return nil, err
		}
		p.Home = loc
	default:
		return nil, fmt.Errorf("usage: %s", set{}.Help())
	}
	if err := c.Bot.SetPrefs(c.From, p); err != nil {
		return nil, err
	}
	return show(), nil
}
