package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetCache(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if r.Header.Get("User-Agent") != "ua" {
			t.Error("ua")
		}
		if r.URL.Path == "/bad" {
			w.WriteHeader(500)
			return
		}
		fmt.Fprintf(w, `{"n":%d}`, n)
	}))
	defer srv.Close()
	c := New("ua")
	ctx := context.Background()
	var v struct{ N int }
	c.GetJSON(ctx, srv.URL+"/a", time.Minute, &v)
	c.GetJSON(ctx, srv.URL+"/a", time.Minute, &v)
	if v.N != 1 || n != 1 {
		t.Errorf("cache: v=%d n=%d", v.N, n)
	}
	c.GetJSON(ctx, srv.URL+"/a", 0, &v)
	if v.N != 2 {
		t.Error("no-cache")
	}
	if _, err := c.Get(ctx, srv.URL+"/bad", time.Minute); err == nil {
		t.Error("status")
	}
}

func TestErrorHidesURL(t *testing.T) {
	c := New("ua")
	_, err := c.Get(context.Background(), "http://127.0.0.1:1/x?p=secret", 0)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaks URL: %v", err)
	}
}
