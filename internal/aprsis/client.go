// Package aprsis is an APRS-IS client with automatic reconnection.
package aprsis

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/aprs/internal/stats"
)

var (
	mConnects = stats.NewCounter("omni_aprsis_connects_total", "APRS-IS connections established")
	mRx       = stats.NewCounter("omni_aprsis_rx_lines_total", "APRS-IS lines received (excluding comments)")
	mTx       = stats.NewCounter("omni_aprsis_tx_lines_total", "APRS-IS lines sent")
	mTxErr    = stats.NewCounter("omni_aprsis_tx_errors_total", "APRS-IS send failures")
)

// Status is a snapshot of the connection.
type Status struct {
	Server    string    `json:"server"`
	Connected bool      `json:"connected"`
	Verified  bool      `json:"verified"`
	Since     time.Time `json:"since,omitempty"`
	Filter    string    `json:"filter"`
	LastRx    time.Time `json:"last_rx,omitempty"`
}

// Client connects to one of Servers and delivers received lines.
type Client struct {
	Servers  []string // host:port, tried in order
	Call     string
	Pass     int
	Filter   string
	Software string
	Version  string
	Log      *slog.Logger

	ReadTimeout time.Duration // reconnect if nothing received (default 3m)

	mu       sync.Mutex
	conn     net.Conn
	w        *bufio.Writer
	verified bool
	server   string
	since    time.Time
	lastRx   time.Time
}

// Status returns the current connection state.
func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{Server: c.server, Connected: c.w != nil, Verified: c.verified,
		Since: c.since, Filter: c.Filter, LastRx: c.lastRx}
}

// ErrNotConnected is returned by Send while disconnected.
var ErrNotConnected = errors.New("aprsis: not connected")

// Run connects and calls handle for each non-comment line until ctx ends.
func (c *Client) Run(ctx context.Context, handle func(line string)) error {
	if c.ReadTimeout == 0 {
		c.ReadTimeout = 3 * time.Minute
	}
	backoff := 5 * time.Second
	for i := 0; ; i++ {
		srv := c.Servers[i%len(c.Servers)]
		start := time.Now()
		err := c.session(ctx, srv, handle)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(start) > 2*time.Minute {
			backoff = 5 * time.Second
		}
		c.Log.Warn("aprs-is disconnected", "server", srv, "err", err, "retry", backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > 5*time.Minute {
			backoff = 5 * time.Minute
		}
	}
}

func (c *Client) session(ctx context.Context, srv string, handle func(string)) error {
	d := net.Dialer{Timeout: 15 * time.Second, KeepAlive: 60 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", srv)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	defer conn.Close()

	c.mu.Lock()
	c.conn, c.w, c.verified = conn, bufio.NewWriter(conn), false
	c.server, c.since = srv, time.Now()
	c.mu.Unlock()
	mConnects.Inc()
	defer func() {
		c.mu.Lock()
		c.conn, c.w, c.verified = nil, nil, false
		c.mu.Unlock()
	}()

	login := fmt.Sprintf("user %s pass %d vers %s %s", c.Call, c.Pass, c.Software, c.Version)
	if c.Filter != "" {
		login += " filter " + c.Filter
	}
	if err := c.write(login); err != nil {
		return err
	}
	c.Log.Info("aprs-is connected", "server", srv, "call", c.Call)

	r := bufio.NewReaderSize(conn, 4096)
	for {
		conn.SetReadDeadline(time.Now().Add(c.ReadTimeout))
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		if line[0] == '#' {
			if strings.HasPrefix(line, "# logresp") {
				ok := strings.Contains(line, " verified") && !strings.Contains(line, "unverified")
				c.mu.Lock()
				c.verified = ok
				c.mu.Unlock()
				if ok {
					c.Log.Info("aprs-is login verified")
				} else {
					c.Log.Error("aprs-is login NOT verified; cannot transmit", "resp", line)
				}
			}
			continue
		}
		mRx.Inc()
		c.mu.Lock()
		c.lastRx = time.Now()
		c.mu.Unlock()
		handle(line)
	}
}

func (c *Client) write(line string) error {
	if c.w == nil {
		return ErrNotConnected
	}
	c.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if _, err := c.w.WriteString(line + "\r\n"); err != nil {
		return err
	}
	return c.w.Flush()
}

// Send transmits one line. It fails while disconnected or unverified.
func (c *Client) Send(line string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.w == nil {
		return ErrNotConnected
	}
	if !c.verified && !strings.HasPrefix(line, "#") {
		mTxErr.Inc()
		return errors.New("aprsis: login not verified")
	}
	if err := c.write(line); err != nil {
		mTxErr.Inc()
		return err
	}
	mTx.Inc()
	return nil
}

// SetFilter changes the server-side filter on the live connection and
// for future logins.
func (c *Client) SetFilter(f string) error {
	c.mu.Lock()
	c.Filter = f
	c.mu.Unlock()
	err := c.Send("#filter " + f)
	if errors.Is(err, ErrNotConnected) {
		return nil
	}
	return err
}

// Connected reports whether a verified session is up.
func (c *Client) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.w != nil && c.verified
}
