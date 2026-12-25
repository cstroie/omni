// Package web is a small HTTP client with timeouts, a fixed User-Agent
// and an in-memory TTL cache for GET requests.
package web

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"sync"
	"time"

	"github.com/cstroie/aprs/internal/stats"
)

var (
	mUpstream = stats.NewTimerVec("omni_upstream", "Upstream HTTP requests by host", "host")
	mCacheHit = stats.NewCounterVec("omni_upstream_cache_hits_total", "Upstream responses served from cache", "host")
)

func host(rawurl string) string {
	if u, err := neturl.Parse(rawurl); err == nil && u.Host != "" {
		return u.Host
	}
	return "invalid"
}

// MaxBody limits response size.
const MaxBody = 2 << 20

// Client wraps http.Client.
type Client struct {
	HTTP      *http.Client
	UserAgent string

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	body []byte
	exp  time.Time
}

// New returns a client with a 15 s timeout.
func New(userAgent string) *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 15 * time.Second},
		UserAgent: userAgent,
		cache:     map[string]entry{},
	}
}

// Get fetches url; a ttl > 0 caches successful responses.
func (c *Client) Get(ctx context.Context, url string, ttl time.Duration) ([]byte, error) {
	if ttl > 0 {
		c.mu.Lock()
		e, ok := c.cache[url]
		c.mu.Unlock()
		if ok && time.Now().Before(e.exp) {
			mCacheHit.With(host(url)).Inc()
			return e.body, nil
		}
	}
	start := time.Now()
	body, err := c.fetch(ctx, url)
	mUpstream.Observe(host(url), time.Since(start), err)
	if err != nil {
		return nil, err
	}
	if ttl > 0 {
		c.mu.Lock()
		now := time.Now()
		if len(c.cache) > 1000 {
			for k, e := range c.cache {
				if now.After(e.exp) {
					delete(c.cache, k)
				}
			}
		}
		c.cache[url] = entry{body: body, exp: now.Add(ttl)}
		c.mu.Unlock()
	}
	return body, nil
}

func (c *Client) fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// GetJSON fetches url and decodes JSON into v.
func (c *Client) GetJSON(ctx context.Context, url string, ttl time.Duration, v any) error {
	b, err := c.Get(ctx, url, ttl)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("bad JSON: %w", err)
	}
	return nil
}

// GetXML fetches url and decodes XML into v.
func (c *Client) GetXML(ctx context.Context, url string, ttl time.Duration, v any) error {
	b, err := c.Get(ctx, url, ttl)
	if err != nil {
		return err
	}
	if err := xml.Unmarshal(b, v); err != nil {
		return fmt.Errorf("bad XML: %w", err)
	}
	return nil
}
