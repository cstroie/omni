package store

import "testing"

type seen struct {
	Call string
	T    int64
}

func TestPersist(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Bucket("seen")
	if err != nil {
		t.Fatal(err)
	}
	b.Put("A", seen{"A", 1})
	b.Put("B", seen{"B", 2})
	b.Put("A", seen{"A", 3})
	b.Delete("B")
	// Reopen without Close: replay of the raw log.
	s2, _ := Open(dir)
	b2, _ := s2.Bucket("seen")
	var v seen
	if ok, err := b2.Get("A", &v); !ok || err != nil || v.T != 3 {
		t.Errorf("A=%v %v %v", v, ok, err)
	}
	if ok, _ := b2.Get("B", &v); ok {
		t.Error("B deleted")
	}
	if k := b2.Keys(); len(k) != 1 {
		t.Errorf("keys %v", k)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2.Close()
}

func TestMemory(t *testing.T) {
	s, _ := Open("")
	b, _ := s.Bucket("x")
	b.Put("k", 1)
	var n int
	if ok, _ := b.Get("k", &n); !ok || n != 1 {
		t.Error("mem")
	}
	if _, err := s.Bucket("../bad"); err == nil {
		t.Error("name check")
	}
	s.Close()
}
