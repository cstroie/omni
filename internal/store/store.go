// Package store is a tiny persistent key/value store: one append-only
// JSON-lines log per bucket, replayed on open and compacted on close.
package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
)

// Store owns a directory of buckets.
type Store struct {
	dir     string
	mu      sync.Mutex
	buckets map[string]*Bucket
}

// Bucket is a named key/value map persisted to dir/name.jsonl.
type Bucket struct {
	path  string
	mu    sync.Mutex
	data  map[string]json.RawMessage
	f     *os.File
	lines int
}

type record struct {
	K string          `json:"k"`
	V json.RawMessage `json:"v,omitempty"` // absent = delete
}

var nameRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// Open creates dir if needed and returns a store. An empty dir yields an
// in-memory store.
func Open(dir string) (*Store, error) {
	if dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir, buckets: map[string]*Bucket{}}, nil
}

// Bucket returns (opening if necessary) the named bucket.
func (s *Store) Bucket(name string) (*Bucket, error) {
	if !nameRe.MatchString(name) {
		return nil, errors.New("store: invalid bucket name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.buckets[name]; ok {
		return b, nil
	}
	b := &Bucket{data: map[string]json.RawMessage{}}
	if s.dir != "" {
		b.path = filepath.Join(s.dir, name+".jsonl")
		if err := b.load(); err != nil {
			return nil, err
		}
	}
	s.buckets[name] = b
	return b, nil
}

// Close compacts and closes all buckets.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first error
	for _, b := range s.buckets {
		if err := b.close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (b *Bucket) load() error {
	f, err := os.Open(b.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var r record
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				continue // skip torn line
			}
			b.lines++
			if r.V == nil {
				delete(b.data, r.K)
			} else {
				b.data[r.K] = r.V
			}
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return err
		}
	}
	return b.compact()
}

// compact rewrites the log with current data. Caller holds b.mu or is in load.
func (b *Bucket) compact() error {
	if b.f != nil {
		b.f.Close()
		b.f = nil
	}
	tmp := b.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for k, v := range b.data {
		if err := enc.Encode(record{K: k, V: v}); err != nil {
			f.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	if err := os.Rename(tmp, b.path); err != nil {
		return err
	}
	b.lines = len(b.data)
	b.f, err = os.OpenFile(b.path, os.O_APPEND|os.O_WRONLY, 0o640)
	return err
}

func (b *Bucket) close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.path == "" {
		return nil
	}
	err := b.compact()
	if b.f != nil {
		b.f.Close()
		b.f = nil
	}
	return err
}

func (b *Bucket) append(r record) error {
	if b.f == nil {
		return nil
	}
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err := b.f.Write(append(line, '\n')); err != nil {
		return err
	}
	b.lines++
	if b.lines > 1000 && b.lines > 2*len(b.data) {
		return b.compact()
	}
	return nil
}

// Get decodes the value of key into v; it reports whether key exists.
func (b *Bucket) Get(key string, v any) (bool, error) {
	b.mu.Lock()
	raw, ok := b.data[key]
	b.mu.Unlock()
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

// Put stores v under key.
func (b *Bucket) Put(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data[key] = raw
	return b.append(record{K: key, V: raw})
}

// Delete removes key.
func (b *Bucket) Delete(key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.data[key]; !ok {
		return nil
	}
	delete(b.data, key)
	return b.append(record{K: key})
}

// Keys returns all keys, sorted.
func (b *Bucket) Keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	keys := make([]string, 0, len(b.data))
	for k := range b.data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Len returns the number of keys.
func (b *Bucket) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.data)
}
