package community

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/store"
)

func init() {
	bot.Register(join{})
	bot.Register(leave{})
	bot.Register(groups{})
	bot.Register(cq{})
	bot.Register(bln{})
	bot.RegisterService(blnRepeater{})
	bot.RegisterStatus(groupStatus)
}

// groupStatus lists the groups and their members.
func groupStatus(b *bot.Bot) bot.StatusSection {
	sec := bot.StatusSection{Title: "Groups", Columns: []string{"Group", "Members", "Calls"}, Empty: "No groups."}
	bk := gbucket(b)
	if bk == nil {
		return sec
	}
	for _, g := range bk.Keys() {
		m := members(bk, g)
		sec.Rows = append(sec.Rows, []string{g, strconv.Itoa(len(m)), strings.Join(m, " ")})
	}
	return sec
}

var groupRe = regexp.MustCompile(`^[A-Z0-9]{2,9}$`)

func gbucket(b *bot.Bot) *store.Bucket {
	if b.Store == nil {
		return nil
	}
	bk, _ := b.Store.Bucket("groups")
	return bk
}

func members(bk *store.Bucket, g string) []string {
	var l []string
	bk.Get(g, &l)
	return l
}

func groupArg(c *bot.Ctx, usage string) (string, *store.Bucket, error) {
	if len(c.Args) < 1 || !groupRe.MatchString(strings.ToUpper(c.Args[0])) {
		return "", nil, fmt.Errorf("usage: %s", usage)
	}
	bk := gbucket(c.Bot)
	if bk == nil {
		return "", nil, fmt.Errorf("storage is not configured")
	}
	return strings.ToUpper(c.Args[0]), bk, nil
}

type join struct{}

func (join) Names() []string { return []string{"join"} }
func (join) Help() string {
	return "join <group>: join a group (2-9 letters/digits), get its cq messages"
}
func (join) Run(c *bot.Ctx) ([]string, error) {
	g, bk, err := groupArg(c, "join <group>")
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	l := members(bk, g)
	me := strings.ToUpper(c.From)
	for _, m := range l {
		if m == me {
			return []string{fmt.Sprintf("Already in %s (%d members)", g, len(l))}, nil
		}
	}
	if max := c.Bot.Conf.Int("groups.max_members", 30); len(l) >= max {
		return nil, fmt.Errorf("group %s is full (%d)", g, max)
	}
	mine := 0
	for _, k := range bk.Keys() {
		for _, m := range members(bk, k) {
			if m == me {
				mine++
			}
		}
	}
	if mine >= c.Bot.Conf.Int("groups.max_per_call", 5) {
		return nil, fmt.Errorf("you are in %d groups already", mine)
	}
	l = append(l, me)
	if err := bk.Put(g, l); err != nil {
		return nil, err
	}
	return []string{fmt.Sprintf("Joined %s (%d members). Send: cq %s <text>", g, len(l), g)}, nil
}

type leave struct{}

func (leave) Names() []string { return []string{"leave", "part"} }
func (leave) Help() string    { return "leave <group>: leave a group" }
func (leave) Run(c *bot.Ctx) ([]string, error) {
	g, bk, err := groupArg(c, "leave <group>")
	if err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	l := members(bk, g)
	me := strings.ToUpper(c.From)
	out := l[:0]
	for _, m := range l {
		if m != me {
			out = append(out, m)
		}
	}
	if len(out) == len(l) {
		return []string{"Not in " + g}, nil
	}
	if len(out) == 0 {
		err = bk.Delete(g)
	} else {
		err = bk.Put(g, out)
	}
	if err != nil {
		return nil, err
	}
	return []string{"Left " + g}, nil
}

type groups struct{}

func (groups) Names() []string { return []string{"groups", "grp"} }
func (groups) Help() string    { return "groups [group]: your groups, or a group's members" }
func (groups) Run(c *bot.Ctx) ([]string, error) {
	bk := gbucket(c.Bot)
	if bk == nil {
		return nil, fmt.Errorf("storage is not configured")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(c.Args) == 1 {
		g := strings.ToUpper(c.Args[0])
		l := members(bk, g)
		if len(l) == 0 {
			return []string{"No group " + g}, nil
		}
		return bot.Pack(append([]string{g + ":"}, l...), " ", 67), nil
	}
	me := strings.ToUpper(c.From)
	var mine []string
	for _, k := range bk.Keys() {
		for _, m := range members(bk, k) {
			if m == me {
				mine = append(mine, fmt.Sprintf("%s(%d)", k, len(members(bk, k))))
			}
		}
	}
	if len(mine) == 0 {
		return []string{"You are in no group. Send: join <group>"}, nil
	}
	sort.Strings(mine)
	return []string{"Your groups: " + strings.Join(mine, " ")}, nil
}

type cq struct{}

func (cq) Names() []string { return []string{"cq"} }
func (cq) Help() string    { return "cq <group> <text>: send text to all members of a group you are in" }
func (cq) Run(c *bot.Ctx) ([]string, error) {
	g, bk, err := groupArg(c, "cq <group> <text>")
	if err != nil {
		return nil, err
	}
	if len(c.Args) < 2 {
		return nil, fmt.Errorf("usage: cq <group> <text>")
	}
	text := strings.Join(c.Args[1:], " ")
	if len(text) > 50 {
		return nil, fmt.Errorf("text too long (max 50)")
	}
	mu.Lock()
	l := members(bk, g)
	mu.Unlock()
	me := strings.ToUpper(c.From)
	in := false
	for _, m := range l {
		if m == me {
			in = true
		}
	}
	if !in {
		return nil, fmt.Errorf("join %s first", g)
	}
	if c.Bot.Out == nil {
		return nil, fmt.Errorf("no output")
	}
	n := 0
	for _, m := range l {
		if m != me {
			c.Bot.Out.SendMessage(m, fmt.Sprintf("%s@%s: %s", me, g, text))
			n++
		}
	}
	return []string{fmt.Sprintf("Sent to %d member(s) of %s", n, g)}, nil
}
func (cq) RawArgs() {}

// ---- bulletins (owner/admins) ----

type bulletin struct {
	Line  string // BLNx addressee
	Text  string
	Left  int
	After time.Time
}

var blns = map[string]*bulletin{}

type bln struct{}

func (bln) Names() []string { return []string{"bln", "bulletin"} }
func (bln) Help() string {
	return "bln [0-9] <text>: send an APRS bulletin, repeated 3 times (admins); bln [0-9] off"
}
func (bln) RawArgs() {}
func (bln) Run(c *bot.Ctx) ([]string, error) {
	if !c.Bot.IsAdmin(c.From) {
		return nil, fmt.Errorf("admins only")
	}
	raw, ok := c.Bot.Out.(bot.RawSender)
	if !ok {
		return nil, fmt.Errorf("bulletins need an APRS-IS link")
	}
	args := c.Args
	id := "0"
	if len(args) > 0 && len(args[0]) == 1 && args[0][0] >= '0' && args[0][0] <= '9' {
		id, args = args[0], args[1:]
	}
	addr := "BLN" + id
	if len(args) == 1 && strings.EqualFold(args[0], "off") {
		mu.Lock()
		delete(blns, addr)
		mu.Unlock()
		return []string{addr + " cancelled"}, nil
	}
	text := aprs.Sanitize(aprs.ASCII(strings.Join(args, " ")))
	if text == "" {
		return nil, fmt.Errorf("usage: bln [0-9] <text>")
	}
	if len(text) > 67 {
		return nil, fmt.Errorf("text too long (max 67)")
	}
	raw.SendRaw(fmt.Sprintf(":%-9s:%s", addr, text))
	mu.Lock()
	blns[addr] = &bulletin{Line: addr, Text: text, Left: c.Bot.Conf.Int("bln.repeat", 3) - 1,
		After: time.Now().Add(c.Bot.Conf.Duration("bln.every", 20*time.Minute))}
	mu.Unlock()
	return []string{addr + " sent: " + text}, nil
}

type blnRepeater struct{}

func (blnRepeater) Name() string { return "bulletins" }
func (blnRepeater) Start(ctx context.Context, b *bot.Bot) error {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-t.C:
			repeatBulletins(b, now)
		}
	}
}

func repeatBulletins(b *bot.Bot, now time.Time) {
	raw, ok := b.Out.(bot.RawSender)
	if !ok {
		return
	}
	every := b.Conf.Duration("bln.every", 20*time.Minute)
	mu.Lock()
	defer mu.Unlock()
	for k, bl := range blns {
		if now.Before(bl.After) {
			continue
		}
		if bl.Left <= 0 {
			delete(blns, k)
			continue
		}
		raw.SendRaw(fmt.Sprintf(":%-9s:%s", bl.Line, bl.Text))
		bl.Left--
		bl.After = now.Add(every)
	}
}
