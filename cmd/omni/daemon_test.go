package main

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/aprs"
	"github.com/cstroie/omni/internal/bot"
	"github.com/cstroie/omni/internal/config"
	"github.com/cstroie/omni/internal/msg"
)

// TestDaemonRoundTrip runs the daemon against a fake APRS-IS server:
// a message to OMNI must be acked and answered.
func TestDaemonRoundTrip(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	conf := config.New()
	conf.Parse(strings.NewReader(`
[bot]
name = OMNI
owner = YO6XXX
[aprsis]
servers = ` + ln.Addr().String() + `
passcode = 1234
tx_gap = 10ms
[store]
dir = ` + t.TempDir() + `
[repeater]
hearham_url =
repeatermap_url =
[sat]
tle_urls =
satnogs_url =
`))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	done := make(chan error, 1)
	go func() { done <- runDaemon(ctx, conf, log, "/nonexistent/omni.conf") }()

	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	login, _ := r.ReadString('\n')
	if !strings.HasPrefix(login, "user OMNI pass 1234 vers OMNI ") || !strings.Contains(login, "filter g/OMNI") {
		t.Fatalf("login %q", login)
	}
	io.WriteString(conn, "# logresp OMNI verified, server TEST\r\n")
	io.WriteString(conn, "YO6XXX-9>APDR16,TCPIP*,qAC,TEST::OMNI     :ping{7\r\n")
	io.WriteString(conn, "YO6XXX-9>APDR16,TCPIP*,qAC,TEST::OMNI     :ping{7\r\n") // retry: ack again, no 2nd reply

	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var acks, replies int
	var replyID string
	var filter bool
	for acks < 2 || replies < 1 || !filter {
		l, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v (acks=%d replies=%d)", err, acks, replies)
		}
		l = strings.TrimSpace(l)
		if l == "#filter g/OMNI b/YO6XXX-9" {
			filter = true
			continue
		}
		if !strings.HasPrefix(l, "OMNI>APZOMN,TCPIP*::YO6XXX-9 :") {
			continue
		}
		body := strings.TrimPrefix(l, "OMNI>APZOMN,TCPIP*::YO6XXX-9 :")
		switch {
		case body == "ack7":
			acks++
		case strings.HasPrefix(body, "pong{"):
			replies++
			replyID = strings.TrimPrefix(body, "pong{")
		default:
			t.Errorf("unexpected %q", l)
		}
	}
	// Ack our reply; nothing more should arrive.
	io.WriteString(conn, "YO6XXX-9>APDR16,TCPIP*,qAC,TEST::OMNI     :ack"+replyID+"\r\n")
	conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if l, err := r.ReadString('\n'); err == nil && strings.Contains(l, "pong") {
		t.Errorf("duplicate reply %q", l)
	}

	// A heard Mic-E position is used by location commands.
	io.WriteString(conn, "YO6XXX-9>453Y12,WIDE1-1,qAR,YO6IGT:`5?]\x1c\x1c\x1c>/\r\n")
	io.WriteString(conn, "YO6XXX-9>APDR16,TCPIP*,qAC,TEST::OMNI     :grid{8\r\n")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("grid reply: %v", err)
		}
		if strings.Contains(l, ":YO6XXX-9 :YO6XXX-9: KN25tp") {
			break
		}
	}
	cancel()
	<-done
}

// TestHelpTexts checks every compiled-in command's help is APRS-safe and
// fits one message part.
func TestHelpTexts(t *testing.T) {
	conf := config.New()
	b := bot.New(conf, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, "t")
	if len(b.CommandList()) < 10 {
		t.Fatalf("only %d commands", len(b.CommandList()))
	}
	seen := map[string]string{}
	for _, c := range b.CommandList() {
		if aprs.Sanitize(c.Help) != c.Help {
			t.Errorf("%s: help has characters APRS forbids: %q", c.Name, c.Help)
		}
		if n := len(c.Help); n > 2*msg.MaxText {
			t.Errorf("%s: help too long (%d)", c.Name, n)
		}
		for _, n := range append([]string{c.Name}, c.Aliases...) {
			if other, dup := seen[n]; dup {
				t.Errorf("name %q used by %s and %s", n, other, c.Name)
			}
			seen[n] = c.Name
		}
	}
}
