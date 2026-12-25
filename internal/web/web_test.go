package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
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
