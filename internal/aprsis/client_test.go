package aprsis

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSession(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 4)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		io.WriteString(conn, "# aprsc 2.1\r\n")
		login, _ := r.ReadString('\n')
		got <- strings.TrimSpace(login)
		io.WriteString(conn, "# logresp OMNI verified, server T2TEST\r\n")
		io.WriteString(conn, "A>B::OMNI     :ping{1\r\n")
		sent, _ := r.ReadString('\n')
		got <- strings.TrimSpace(sent)
	}()

	c := &Client{Servers: []string{ln.Addr().String()}, Call: "OMNI", Pass: 1, Filter: "g/OMNI",
		Software: "OMNI", Version: "0.1", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lines := make(chan string, 1)
	go c.Run(ctx, func(l string) {
		lines <- l
		for !c.Connected() {
			time.Sleep(10 * time.Millisecond)
		}
		if err := c.Send("OMNI>APZOMN,TCPIP*::A        :ack1"); err != nil {
			t.Error(err)
		}
	})
	if l := <-got; l != "user OMNI pass 1 vers OMNI 0.1 filter g/OMNI" {
		t.Errorf("login %q", l)
	}
	if l := <-lines; l != "A>B::OMNI     :ping{1" {
		t.Errorf("rx %q", l)
	}
	if l := <-got; !strings.HasSuffix(l, ":ack1") {
		t.Errorf("tx %q", l)
	}
}
