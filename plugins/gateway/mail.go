package gateway

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"encoding/base64"

	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/geo"
)

func init() {
	bot.Register(mailCmd{})
	bot.Register(posmsg{})
	bot.RegisterService(maildir{})
}

type mailCmd struct{}

func (mailCmd) Names() []string { return []string{"mail", "email"} }
func (mailCmd) Help() string    { return "mail <alias/address> <text>: send an email; replies come back" }
func (mailCmd) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) < 2 {
		return nil, fmt.Errorf("usage: mail <alias/address> <text>")
	}
	if c.Bot.Conf.String("smtp.host", "") == "" {
		return nil, fmt.Errorf("email is not configured")
	}
	t, err := resolve(c.Bot, c.From, c.Args[0], "mail")
	if err != nil {
		return nil, err
	}
	if err := spend(c.Bot, c.From); err != nil {
		return nil, err
	}
	text := strings.Join(c.Args[1:], " ")
	subj := fmt.Sprintf("APRS message from %s", strings.ToUpper(c.From))
	body := text + "\r\n\r\n-- \r\n" + origin(c.Bot, c.From) +
		"\r\nReply to this email to answer: the first lines (134 characters) reach the station."
	if err := sendMail(c, t.Addr, c.From, subj, body); err != nil {
		return nil, err
	}
	remember(c.Bot, t, c.From)
	mOut.With("mail").Inc()
	return []string{"Email sent to " + c.Args[0]}, nil
}
func (mailCmd) RawArgs() {}

type posmsg struct{}

func (posmsg) Names() []string { return []string{"posmsg", "posmail"} }
func (posmsg) Help() string {
	return "posmsg <alias/address> [text]: email your position with a map link"
}
func (posmsg) RawArgs() {}
func (posmsg) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) < 1 {
		return nil, fmt.Errorf("usage: posmsg <alias/address> [text]")
	}
	if c.Bot.Conf.String("smtp.host", "") == "" {
		return nil, fmt.Errorf("email is not configured")
	}
	t, err := resolve(c.Bot, c.From, c.Args[0], "mail")
	if err != nil {
		return nil, err
	}
	p, err := c.Bot.Loc.Station(c, c.From)
	if err != nil {
		return nil, fmt.Errorf("no recent position for you")
	}
	if err := spend(c.Bot, c.From); err != nil {
		return nil, err
	}
	var b strings.Builder
	if len(c.Args) > 1 {
		b.WriteString(strings.Join(c.Args[1:], " ") + "\r\n\r\n")
	}
	fmt.Fprintf(&b, "Position of %s, %s UTC (%s ago):\r\n", strings.ToUpper(c.From),
		p.Time.UTC().Format("2006-01-02 15:04"), time.Since(p.Time).Round(time.Minute))
	fmt.Fprintf(&b, "%.5f, %.5f  locator %s\r\n", p.Lat, p.Lon, geo.ToGrid(p.Lat, p.Lon, 6))
	if p.Speed > 0 {
		fmt.Fprintf(&b, "moving %.0f km/h, course %d\r\n", p.Speed, p.Course)
	}
	if p.HasAlt {
		fmt.Fprintf(&b, "altitude %.0f m\r\n", p.Alt)
	}
	fmt.Fprintf(&b, "https://www.openstreetmap.org/?mlat=%.5f&mlon=%.5f#map=14/%.5f/%.5f\r\n", p.Lat, p.Lon, p.Lat, p.Lon)
	fmt.Fprintf(&b, "https://aprs.fi/#!call=%s\r\n", strings.ToUpper(c.From))
	b.WriteString("\r\n-- \r\n" + origin(c.Bot, c.From))
	if err := sendMail(c, t.Addr, c.From, "APRS position of "+strings.ToUpper(c.From), b.String()); err != nil {
		return nil, err
	}
	remember(c.Bot, t, c.From)
	mOut.With("mail").Inc()
	return []string{"Position sent to " + c.Args[0]}, nil
}

// sendMail sends a plain-text email. Reply-To is smtp.reply with {call}
// replaced, e.g. omni+{call}@example.org, so replies find the station.
func sendMail(ctx context.Context, to, call, subject, body string) error {
	b := ctx.(*bot.Ctx).Bot
	conf := b.Conf
	host := conf.String("smtp.host", "")
	port := conf.Int("smtp.port", 587)
	from := conf.String("smtp.from", "")
	if from == "" {
		return fmt.Errorf("smtp.from is not set")
	}
	reply := strings.ReplaceAll(conf.String("smtp.reply", from), "{call}", strings.ToLower(call))
	id := make([]byte, 8)
	rand.Read(id)
	domain := from[strings.LastIndexByte(from, '@')+1:]
	var msg strings.Builder
	hdr := func(k, v string) { msg.WriteString(k + ": " + v + "\r\n") }
	hdr("From", mime.QEncoding.Encode("utf-8", b.Name+" APRS gateway")+" <"+from+">")
	hdr("To", "<"+to+">")
	hdr("Reply-To", "<"+reply+">")
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("Date", time.Now().Format(time.RFC1123Z))
	hdr("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "text/plain; charset=utf-8")
	hdr("Content-Transfer-Encoding", "8bit")
	hdr("Auto-Submitted", "auto-generated")
	hdr("X-APRS-Station", strings.ToUpper(call))
	msg.WriteString("\r\n" + body + "\r\n")

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var conn net.Conn
	var err error
	mode := strings.ToLower(conf.String("smtp.tls", "starttls"))
	d := &net.Dialer{}
	if mode == "tls" {
		conn, err = (&tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: host}}).DialContext(dctx, "tcp", addr)
	} else {
		conn, err = d.DialContext(dctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if dl, ok := dctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: %w", err)
	}
	defer cl.Close()
	if mode == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return fmt.Errorf("smtp: server does not offer STARTTLS")
		}
		if err := cl.StartTLS(&tls.Config{ServerName: host}); err != nil {
			return fmt.Errorf("smtp: %w", err)
		}
	}
	if u := conf.String("smtp.user", ""); u != "" {
		if err := cl.Auth(smtp.PlainAuth("", u, conf.String("smtp.password", ""), host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := cl.Mail(from); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if err := cl.Rcpt(to); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if _, err := io.WriteString(w, msg.String()); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: %w", err)
	}
	return cl.Quit()
}

// ---- inbound: Maildir ----

type maildir struct{}

func (maildir) Name() string { return "maildir" }
func (maildir) Start(ctx context.Context, b *bot.Bot) error {
	dir := b.Conf.String("mail.maildir", "")
	if dir == "" {
		return nil
	}
	for _, sub := range []string{"new", "cur", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o750); err != nil {
			return err
		}
	}
	t := time.NewTicker(b.Conf.Duration("mail.poll", 30*time.Second))
	defer t.Stop()
	for {
		pollMaildir(b, dir)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

var tagRe = regexp.MustCompile(`(?i)\+([a-z0-9]{3,7}(?:-[0-9]{1,2})?)@`)

func pollMaildir(b *bot.Bot, dir string) {
	ents, err := os.ReadDir(filepath.Join(dir, "new"))
	if err != nil {
		b.Log.Warn("maildir", "err", err)
		return
	}
	for _, e := range ents {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		src := filepath.Join(dir, "new", e.Name())
		if err := handleMail(b, src); err != nil {
			b.Log.Info("mail dropped", "file", e.Name(), "why", err)
		}
		os.Rename(src, filepath.Join(dir, "cur", e.Name()+":2,S"))
	}
}

func handleMail(b *bot.Bot, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := readMsg(f)
	if err != nil {
		return err
	}
	if v := strings.ToLower(m.Header.Get("Auto-Submitted")); v != "" && v != "no" {
		return fmt.Errorf("auto-submitted")
	}
	from, err := mail.ParseAddress(m.Header.Get("From"))
	if err != nil {
		return fmt.Errorf("bad From")
	}
	var call string
	for _, h := range []string{"Delivered-To", "X-Original-To", "To", "Cc"} {
		for _, v := range m.Header[h] {
			if mm := tagRe.FindStringSubmatch(v); mm != nil {
				call = strings.ToUpper(mm[1])
				break
			}
		}
		if call != "" {
			break
		}
	}
	if call == "" {
		return fmt.Errorf("no +CALL tag")
	}
	t := Target{"mail", strings.ToLower(from.Address)}
	want, ok := replyTo(b, t, call)
	if !ok || want != call {
		return fmt.Errorf("%s did not write to %s", call, t.Addr)
	}
	text, err := plainText(m)
	if err != nil {
		return err
	}
	text = firstLines(text)
	if text == "" {
		return fmt.Errorf("empty")
	}
	name := from.Address
	if i := strings.IndexByte(name, '@'); i > 0 {
		name = name[:i]
	}
	inbound(b, "email", call, name, text)
	return nil
}

func readMsg(r io.Reader) (*mail.Message, error) { return mail.ReadMessage(io.LimitReader(r, 1<<20)) }

// plainText returns the text/plain body of a message.
func plainText(m *mail.Message) (string, error) {
	ct := m.Header.Get("Content-Type")
	if ct == "" {
		ct = "text/plain"
	}
	return partText(ct, m.Header.Get("Content-Transfer-Encoding"), m.Body, 0)
}

func partText(ct, cte string, r io.Reader, depth int) (string, error) {
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil {
		return "", fmt.Errorf("bad content type")
	}
	switch strings.ToLower(cte) {
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	}
	if strings.HasPrefix(mt, "multipart/") && depth < 3 {
		mr := multipart.NewReader(r, params["boundary"])
		for {
			p, err := mr.NextRawPart()
			if err != nil {
				return "", fmt.Errorf("no text/plain part")
			}
			pct := p.Header.Get("Content-Type")
			if pct == "" {
				pct = "text/plain"
			}
			if s, err := partText(pct, p.Header.Get("Content-Transfer-Encoding"), p, depth+1); err == nil {
				return s, nil
			}
		}
	}
	if mt != "text/plain" {
		return "", fmt.Errorf("not text/plain")
	}
	raw, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return "", err
	}
	if cs := strings.ToLower(params["charset"]); cs == "iso-8859-1" || cs == "latin1" || cs == "windows-1252" {
		rs := make([]rune, len(raw))
		for i, c := range raw {
			rs[i] = rune(c)
		}
		return string(rs), nil
	}
	return string(raw), nil
}

var wroteRe = regexp.MustCompile(`(?i)^(on .+ wrote:|-----original message-----|from: )`)

// firstLines keeps the new text of a reply: lines before the quote, the
// signature or the "On ... wrote:" line.
func firstLines(s string) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, ">") || t == "--" || l == "-- " || wroteRe.MatchString(t) {
			break
		}
		if t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, " ")
}

// MailIn stores a message read from r into maildir dir (for MTA pipes:
// "omni mail-in /var/lib/omni/Maildir").
func MailIn(dir string, r io.Reader) error {
	for _, sub := range []string{"new", "cur", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o750); err != nil {
			return err
		}
	}
	rnd := make([]byte, 6)
	rand.Read(rnd)
	host, _ := os.Hostname()
	name := fmt.Sprintf("%d.%s.%s", time.Now().UnixNano(), hex.EncodeToString(rnd), strings.ReplaceAll(host, "/", "_"))
	tmp := filepath.Join(dir, "tmp", name)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(r, 1<<20)); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "new", name))
}
