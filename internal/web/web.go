// Package web is a small HTTP client with timeouts, a fixed User-Agent
// and an in-memory TTL cache for GET requests.
package web

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	"github.com/cstroie/omni/internal/stats"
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

// Download fetches a large resource (up to max bytes) without caching.
func (c *Client) Download(ctx context.Context, url string, max int64) ([]byte, error) {
	start := time.Now()
	b, err := c.fetchN(ctx, url, max)
	mUpstream.Observe(host(url), time.Since(start), err)
	return b, err
}

func (c *Client) fetch(ctx context.Context, url string) ([]byte, error) {
	return c.fetchN(ctx, url, MaxBody)
}

// shortErr shows a short text but keeps the cause for errors.Is.
type shortErr struct {
	msg   string
	cause error
}

func (e *shortErr) Error() string { return e.msg }
func (e *shortErr) Unwrap() error { return e.cause }

// HTTPError is a response other than 200 OK.
type HTTPError struct{ Code int }

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d", e.Code) }

func (c *Client) fetchN(ctx context.Context, url string, max int64) ([]byte, error) {
	return c.fetchH(ctx, url, max, nil)
}

func (c *Client) fetchH(ctx context.Context, url string, max int64, hdr http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// Drop the URL from the error: query strings may carry credentials.
		var ue *neturl.Error
		if errors.As(err, &ue) {
			if ue.Timeout() {
				// Short: the reply goes over APRS.
				return nil, &shortErr{host(url) + ": timeout", ue.Err}
			}
			return nil, fmt.Errorf("%s: %w", host(url), ue.Err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{resp.StatusCode}
	}
	if int64(len(body)) > max {
		return nil, fmt.Errorf("response larger than %d bytes", max)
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

// GetJSONAuth fetches url with extra headers (e.g. Authorization) and
// decodes JSON into v. Never cached: the answer depends on the caller.
func (c *Client) GetJSONAuth(ctx context.Context, url string, hdr http.Header, v any) error {
	start := time.Now()
	b, err := c.fetchH(ctx, url, MaxBody, hdr)
	mUpstream.Observe(host(url), time.Since(start), err)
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
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = charsetReader
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("bad XML: %w", err)
	}
	return nil
}

// charsetReader handles the single-byte charsets common in old feeds by
// mapping each byte to the same code point (exact for ISO-8859-1).
func charsetReader(label string, in io.Reader) (io.Reader, error) {
	switch strings.ToLower(label) {
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1", "windows-1252", "cp1252", "us-ascii", "ascii":
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return strings.NewReader(string(r)), nil
	}
	return nil, fmt.Errorf("unsupported charset %q", label)
}
