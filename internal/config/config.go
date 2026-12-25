// Package config implements a minimal INI parser.
//
// Syntax: "[section]" headers, "key = value" pairs, '#' or ';' comments.
// Keys outside any section belong to section "".
package config

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Config maps "section.key" to a value.
type Config struct {
	vals map[string]string
}

// New returns an empty config.
func New() *Config { return &Config{vals: map[string]string{}} }

// Load reads and parses the file at path.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c := New()
	if err := c.Parse(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Merge loads path into c, overriding existing keys. Missing file is not an error.
func (c *Config) Merge(path string) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if err := c.Parse(f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// Parse reads INI data from r into c.
func (c *Config) Parse(r io.Reader) error {
	sec := ""
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			if !strings.HasSuffix(line, "]") {
				return fmt.Errorf("line %d: bad section header", n)
			}
			sec = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("line %d: expected key = value", n)
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = v[1 : len(v)-1]
		}
		if k == "" {
			return fmt.Errorf("line %d: empty key", n)
		}
		c.vals[sec+"."+k] = v
	}
	return sc.Err()
}

// Set assigns a value.
func (c *Config) Set(key, val string) { c.vals[strings.ToLower(key)] = val }

// Has reports whether key is set.
func (c *Config) Has(key string) bool { _, ok := c.vals[strings.ToLower(key)]; return ok }

// String returns the value of key or def.
func (c *Config) String(key, def string) string {
	if v, ok := c.vals[strings.ToLower(key)]; ok {
		return v
	}
	return def
}

// Int returns the integer value of key or def.
func (c *Config) Int(key string, def int) int {
	if v, ok := c.vals[strings.ToLower(key)]; ok {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return def
}

// Float returns the float value of key or def.
func (c *Config) Float(key string, def float64) float64 {
	if v, ok := c.vals[strings.ToLower(key)]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

// Bool returns the boolean value of key or def.
func (c *Config) Bool(key string, def bool) bool {
	if v, ok := c.vals[strings.ToLower(key)]; ok {
		switch strings.ToLower(v) {
		case "1", "yes", "true", "on":
			return true
		case "0", "no", "false", "off":
			return false
		}
	}
	return def
}

// Duration returns the duration value of key (e.g. "30s", "5m") or def.
func (c *Config) Duration(key string, def time.Duration) time.Duration {
	if v, ok := c.vals[strings.ToLower(key)]; ok {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

// List returns a comma-separated value as trimmed, non-empty items.
func (c *Config) List(key string) []string {
	v, ok := c.vals[strings.ToLower(key)]
	if !ok {
		return nil
	}
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Sections returns the names of sections under prefix, sorted: with
// [exec.wx] and [exec.dx], Sections("exec") is ["dx", "wx"].
func (c *Config) Sections(prefix string) []string {
	p := strings.ToLower(prefix) + "."
	seen := map[string]bool{}
	var out []string
	for k := range c.vals {
		if !strings.HasPrefix(k, p) {
			continue
		}
		rest := k[len(p):]
		i := strings.LastIndexByte(rest, '.')
		if i <= 0 || seen[rest[:i]] {
			continue
		}
		seen[rest[:i]] = true
		out = append(out, rest[:i])
	}
	sort.Strings(out)
	return out
}
