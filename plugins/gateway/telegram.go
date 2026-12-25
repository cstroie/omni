package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cstroie/omni/internal/bot"
)

func init() {
	bot.Register(tgCmd{})
	bot.RegisterService(telegram{})
}

func tgBase(b *bot.Bot) string {
	return strings.TrimRight(b.Conf.String("telegram.url", "https://api.telegram.org"), "/") +
		"/bot" + b.Conf.String("telegram.token", "")
}

func tgCall(ctx context.Context, b *bot.Bot, method string, in, out any) error {
	raw, _ := json.Marshal(in)
	req, _ := http.NewRequest("POST", tgBase(b)+"/"+method, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	body, err := do(ctx, httpClient, req)
	if err != nil {
		var e struct {
			Description string `json:"description"`
		}
		if json.Unmarshal(body, &e) == nil && e.Description != "" {
			return fmt.Errorf("telegram: %s", e.Description)
		}
		return fmt.Errorf("telegram: %w", err)
	}
	var r struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return fmt.Errorf("telegram: %w", err)
	}
	if !r.OK {
		return fmt.Errorf("telegram: %s", r.Description)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

func tgSend(ctx context.Context, b *bot.Bot, chat int64, text string) error {
	return tgCall(ctx, b, "sendMessage", map[string]any{"chat_id": chat, "text": text}, nil)
}

type tgCmd struct{}

func (tgCmd) Names() []string { return []string{"tg", "telegram"} }
func (tgCmd) Help() string {
	return "tg <alias/@user> <text>: Telegram message (user must /start the bot); replies come back"
}
func (tgCmd) RawArgs() {}
func (tgCmd) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) < 2 {
		return nil, fmt.Errorf("usage: tg <alias/@user> <text>")
	}
	if c.Bot.Conf.String("telegram.token", "") == "" {
		return nil, fmt.Errorf("Telegram is not configured")
	}
	t, err := resolve(c.Bot, c.From, c.Args[0], "tg")
	if err != nil {
		return nil, err
	}
	chat, err := chatID(c.Bot, t.Addr)
	if err != nil {
		return nil, err
	}
	if err := spend(c.Bot, c.From); err != nil {
		return nil, err
	}
	text := fmt.Sprintf("%s via APRS: %s\n(reply to answer)", strings.ToUpper(c.From), strings.Join(c.Args[1:], " "))
	if err := tgSend(c, c.Bot, chat, text); err != nil {
		return nil, err
	}
	remember(c.Bot, Target{"tg", strconv.FormatInt(chat, 10)}, c.From)
	mOut.With("tg").Inc()
	return []string{"Telegram sent to " + c.Args[0]}, nil
}

// chatID resolves "@user" (who sent /start) or a numeric chat id.
func chatID(b *bot.Bot, addr string) (int64, error) {
	if strings.HasPrefix(addr, "@") {
		bk, err := bucket(b, "tgusers")
		if err != nil {
			return 0, err
		}
		var id int64
		if ok, _ := bk.Get(strings.ToLower(addr[1:]), &id); !ok {
			return 0, fmt.Errorf("%s has not started the bot on Telegram", addr)
		}
		return id, nil
	}
	return strconv.ParseInt(addr, 10, 64)
}

type tgUpdate struct {
	ID      int64 `json:"update_id"`
	Message *struct {
		Text string `json:"text"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		From struct {
			Username  string `json:"username"`
			FirstName string `json:"first_name"`
			IsBot     bool   `json:"is_bot"`
		} `json:"from"`
		ReplyTo *struct {
			Text string `json:"text"`
		} `json:"reply_to_message"`
	} `json:"message"`
}

type telegram struct{}

func (telegram) Name() string { return "telegram" }
func (telegram) Start(ctx context.Context, b *bot.Bot) error {
	if b.Conf.String("telegram.token", "") == "" {
		return nil
	}
	var offset int64
	backoff := time.Second
	for ctx.Err() == nil {
		var ups []tgUpdate
		err := tgCall(ctx, b, "getUpdates", map[string]any{
			"offset": offset, "timeout": 50, "allowed_updates": []string{"message"}}, &ups)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			b.Log.Warn("telegram poll", "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			if backoff < 5*time.Minute {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		for _, u := range ups {
			offset = u.ID + 1
			tgHandle(ctx, b, u)
		}
	}
	return nil
}

var viaRe = regexp.MustCompile(`^([A-Z0-9]{3,7}(?:-[0-9]{1,2})?) via APRS:`)

func tgHandle(ctx context.Context, b *bot.Bot, u tgUpdate) {
	m := u.Message
	if m == nil || m.From.IsBot || m.Text == "" {
		return
	}
	chat := m.Chat.ID
	user := strings.ToLower(m.From.Username)
	bk, err := bucket(b, "tgusers")
	if err != nil {
		return
	}
	switch strings.Fields(m.Text + " x")[0] {
	case "/start":
		if user != "" {
			bk.Put(user, chat)
		}
		who := "your chat id " + strconv.FormatInt(chat, 10)
		if user != "" {
			who = "@" + m.From.Username
		}
		tgSend(ctx, b, chat, fmt.Sprintf("Hi. Radio amateurs can now reach you from APRS with: tg %s <text>. "+
			"Reply to their messages to answer. /stop to opt out.", who))
		return
	case "/stop":
		if user != "" {
			bk.Delete(user)
		}
		tgSend(ctx, b, chat, "Stopped. Stations will not reach you by username.")
		return
	case "/help":
		tgSend(ctx, b, chat, "Reply to a message from a station to answer it (first 134 characters).")
		return
	}
	prefer := ""
	if m.ReplyTo != nil {
		if mm := viaRe.FindStringSubmatch(m.ReplyTo.Text); mm != nil {
			prefer = mm[1]
		}
	}
	call, ok := replyTo(b, Target{"tg", strconv.FormatInt(chat, 10)}, prefer)
	if !ok {
		tgSend(ctx, b, chat, "No station wrote to you in the last days, nothing to reply to.")
		return
	}
	name := m.From.FirstName
	if user != "" {
		name = "@" + m.From.Username
	}
	inbound(b, "tg", call, name, m.Text)
	tgSend(ctx, b, chat, "Sent to "+call)
}
