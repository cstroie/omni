package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/bottest"
)

const pos = ">APRS:=4539.12N/02535.65E-"

// fakeSMTP accepts one plaintext session per connection and records DATA.
func fakeSMTP(t *testing.T) (addr string, got func() []string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var msgs []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				fmt.Fprint(c, "220 fake\r\n")
				var data strings.Builder
				inData := false
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if inData {
						if l == ".\r\n" {
							inData = false
							mu.Lock()
							msgs = append(msgs, data.String())
							mu.Unlock()
							fmt.Fprint(c, "250 queued\r\n")
						} else {
							data.WriteString(l)
						}
						continue
					}
					switch strings.ToUpper(strings.Fields(l + " x")[0]) {
					case "EHLO":
						fmt.Fprint(c, "250-fake\r\n250 8BITMIME\r\n")
					case "DATA":
						inData = true
						fmt.Fprint(c, "354 go\r\n")
					case "QUIT":
						fmt.Fprint(c, "221 bye\r\n")
						return
					default:
						fmt.Fprint(c, "250 ok\r\n")
					}
				}
			}(c)
		}
	}()
	return ln.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), msgs...)
	}
}

func TestMailRoundTrip(t *testing.T) {
	addr, sent := fakeSMTP(t)
	host, port, _ := net.SplitHostPort(addr)
	md := t.TempDir()
	conf := fmt.Sprintf(`[bot]
owner = YO6OWN
[gateway]
allow = YO6AAA
daily = 3
[smtp]
host = %s
port = %s
tls = none
from = omni@example.org
reply = omni+{call}@example.org
[mail]
maildir = %s
`, host, port, md)
	b := bottest.New(t, conf, http.NotFoundHandler())
	out := bottest.Capture(b)

	if got := bottest.Ask(b, "YO6ZZZ", "mail a@b.org hi"); !strings.Contains(got, "registered stations") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA-9", "alias mom Mom@Example.com"); got != "mom = mom@example.com" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA-9", "mail mom QRV on 2m, home at 8"); got != "Email sent to mom" {
		t.Fatal(got)
	}
	m := sent()
	if len(m) != 1 || !strings.Contains(m[0], "Reply-To: <omni+yo6aaa-9@example.org>") ||
		!strings.Contains(m[0], "To: <mom@example.com>") || !strings.Contains(m[0], "QRV on 2m, home at 8") ||
		!strings.Contains(m[0], "YO6AAA-9 via APRS") {
		t.Errorf("%q", m)
	}
	bottest.Heard(t, b, "YO6AAA-9"+pos)
	if got := bottest.Ask(b, "YO6AAA-9", "posmsg mom on my way"); got != "Position sent to mom" {
		t.Error(got)
	}
	if m := sent(); len(m) != 2 || !strings.Contains(m[1], "openstreetmap.org/?mlat=45.65200&mlon=25.59417") {
		t.Errorf("%q", m)
	}
	bottest.Ask(b, "YO6AAA-9", "mail x@y.org 3")
	if got := bottest.Ask(b, "YO6AAA-9", "mail x@y.org 4"); !strings.Contains(got, "quota") {
		t.Error(got)
	}

	// Replies: from the contact, to the +tag: delivered. Others dropped.
	reply := func(from, to, body string) {
		msg := "From: Mom <" + from + ">\r\nTo: " + to + "\r\nSubject: Re: x\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" + body
		if err := MailIn(md, strings.NewReader(msg)); err != nil {
			t.Fatal(err)
		}
	}
	reply("mom@example.com", "omni+yo6aaa-9@example.org", "Ok, dinner is =\r\nready.\r\n\r\nOn Fri, YO6AAA wrote:\r\n> QRV")
	reply("spam@evil.com", "omni+yo6aaa-9@example.org", "buy now")
	reply("mom@example.com", "omni+yo6bbb@example.org", "wrong call")
	pollMaildir(b, md)
	msgs, _ := out.Take()
	if len(msgs) != 1 || msgs[0] != "YO6AAA-9: EMAIL mom: Ok, dinner is ready." {
		t.Errorf("%q", msgs)
	}
	if n, _ := os.ReadDir(filepath.Join(md, "new")); len(n) != 0 {
		t.Error("new/ not emptied")
	}
}

func TestPlainText(t *testing.T) {
	msg := "Content-Type: multipart/alternative; boundary=XX\r\n\r\n--XX\r\nContent-Type: text/html\r\n\r\n<b>no</b>\r\n" +
		"--XX\r\nContent-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: base64\r\n\r\nQ2Fm6SBvaw==\r\n--XX--\r\n"
	dir := t.TempDir()
	MailIn(dir, strings.NewReader("From: a@b.c\r\n"+msg))
	ents, _ := os.ReadDir(filepath.Join(dir, "new"))
	f, _ := os.Open(filepath.Join(dir, "new", ents[0].Name()))
	defer f.Close()
	m, err := readMsg(f)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := plainText(m); err != nil || s != "Café ok" {
		t.Errorf("%q %v", s, err)
	}
}

func TestTelegramDapnetSMS(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	polled := 0
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/botTOKEN/getUpdates":
			polled++
			if polled == 1 {
				fmt.Fprint(w, `{"ok":true,"result":[{"update_id":7,"message":{"text":"/start","chat":{"id":555},"from":{"username":"Friend"}}}]}`)
				return
			}
			time.Sleep(50 * time.Millisecond)
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
		case r.URL.Path == "/botTOKEN/sendMessage":
			calls = append(calls, "tg "+string(body))
			fmt.Fprint(w, `{"ok":true,"result":{}}`)
		case r.URL.Path == "/dapnet":
			u, p, _ := r.BasicAuth()
			calls = append(calls, "dapnet "+u+":"+p+" "+string(body))
			w.WriteHeader(201)
		case r.URL.Path == "/sms":
			calls = append(calls, "sms "+r.Header.Get("Authorization")+" ["+r.Header.Get("Accept")+"] "+string(body))
		}
	})
	conf := `[gateway]
allow = YO6AAA
[telegram]
token = TOKEN
url = {{URL}}
[dapnet]
user = yo6own
password = pw
url = {{URL}}/dapnet
[sms]
url = {{URL}}/sms
body = {"to":"{to}","msg":"{text}"}
content_type = application/json
header = Authorization: Bearer K
header2 = Accept: application/json, text/plain
`
	b := bottest.New(t, conf, h)
	out := bottest.Capture(b)
	take := func() []string {
		mu.Lock()
		defer mu.Unlock()
		l := calls
		calls = nil
		return l
	}

	if got := bottest.Ask(b, "YO6AAA", "tg @friend hi"); !strings.Contains(got, "has not started the bot") {
		t.Error(got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { telegram{}.Start(ctx, b); close(done) }()
	time.Sleep(150 * time.Millisecond)
	cancel()
	<-done
	if l := take(); len(l) != 1 || !strings.Contains(l[0], `"chat_id":555`) || !strings.Contains(l[0], "tg @Friend") {
		t.Errorf("%q", l)
	}
	if got := bottest.Ask(b, "YO6AAA-7", "tg @friend Hello there"); got != "Telegram sent to @friend" {
		t.Fatal(got)
	}
	if l := take(); len(l) != 1 || !strings.Contains(l[0], `YO6AAA-7 via APRS: Hello there`) {
		t.Errorf("%q", l)
	}
	// Reply from the chat goes back to YO6AAA-7.
	var u tgUpdate
	json.Unmarshal([]byte(`{"update_id":8,"message":{"text":"hi back","chat":{"id":555},"from":{"username":"Friend"},
		"reply_to_message":{"text":"YO6AAA-7 via APRS: Hello there"}}}`), &u)
	tgHandle(context.Background(), b, u)
	if m, _ := out.Take(); len(m) != 1 || m[0] != "YO6AAA-7: TG @Friend: hi back" {
		t.Errorf("%q", m)
	}
	// A stranger's chat cannot reach anyone.
	json.Unmarshal([]byte(`{"update_id":9,"message":{"text":"spam","chat":{"id":999},"from":{"username":"x"}}}`), &u)
	tgHandle(context.Background(), b, u)
	if m, _ := out.Take(); len(m) != 0 {
		t.Errorf("stranger delivered: %q", m)
	}
	take()

	if got := bottest.Ask(b, "YO6AAA", "dapnethp yo6bbb-9 call me"); got != "Page queued for YO6BBB" {
		t.Error(got)
	}
	if l := take(); len(l) != 1 || !strings.Contains(l[0], "yo6own:pw") || !strings.Contains(l[0], `"emergency":true`) ||
		!strings.Contains(l[0], `"callSignNames":["yo6bbb"]`) || !strings.Contains(l[0], `"text":"YO6AAA: call me"`) {
		t.Errorf("%q", l)
	}
	if got := bottest.Ask(b, "YO6AAA", "sms +40722000000 x"); !strings.Contains(got, "alias <name> sms:+40722000000") {
		t.Error(got)
	}
	bottest.Ask(b, "YO6AAA", "alias xyl sms:+40722000000")
	if got := bottest.Ask(b, "YO6AAA", `sms xyl late "QSO"`); got != "SMS sent to xyl" {
		t.Error(got)
	}
	if l := take(); len(l) != 1 || l[0] != `sms Bearer K [application/json, text/plain] {"to":"+40722000000","msg":"YO6AAA via APRS: late \"QSO\""}` {
		t.Errorf("%q", l)
	}
	if got := bottest.Ask(b, "YO6AAA", "mail xyl x"); !strings.Contains(got, "not configured") {
		t.Error(got)
	}
	for _, sec := range b.StatusSections() {
		if sec.Title == "Gateway use today (UTC)" && (len(sec.Rows) != 1 || sec.Rows[0][0] != "YO6AAA" || sec.Rows[0][2] != "20") {
			t.Errorf("quota section %q", sec.Rows)
		}
	}
	if got := bottest.Ask(b, "YO6AAA", "tg xyl x"); !strings.Contains(got, "alias xyl is sms, not tg") {
		t.Error(got)
	}
}
