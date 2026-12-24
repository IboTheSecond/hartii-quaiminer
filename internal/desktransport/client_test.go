package desktransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestEndpoints(t *testing.T) {
	for _, s := range []string{"http://example.org", "https://user@example.com", "https://example.com#fragment", "http://localhost:9000", "http://0.0.0.0", "http://127.0.0.1:8000", "https://", "ftp://example.com"} {
		if _, err := New(s, false); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"https://example.org/cyprus1", "http://127.0.0.1:1", "http://[::1]:8080"} {
		if _, err := New(s, true); err != nil {
			t.Error(err)
		}
	}
}
func TestStrictReplies(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":\"0x0\"}", true},
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":null}", false},
		{"{\"jsonrpc\":\"2.0\",\"id\":0,\"result\":\"0x0\"}", false},
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"id\":1,\"result\":\"0x0\"}", false},
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":1,\"error\":{}}", false},
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{}}", false},
		{"{\"id\":1,\"result\":true}", false},
		{"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":1}{}", false},
	} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var v struct {
				Method string
				ID     int
			}
			if json.NewDecoder(r.Body).Decode(&v) != nil || v.Method != "quai_blockNumber" || v.ID != 1 || r.Method != "POST" {
				t.Error("wrong request")
			}
			fmt.Fprint(w, tc.body)
		}))
		c, err := New(ts.URL, true)
		if err != nil {
			ts.Close()
			t.Fatal(err)
		}
		got, err := c.Read(context.Background(), "quai_blockNumber")
		ts.Close()
		if (err == nil) != tc.ok || tc.ok && string(got) != "\"0x0\"" {
			t.Errorf("unexpected response %q (%v)", got, err)
		}
	}
}
func TestNoRedirectOrWrite(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Redirect(w, r, "/other", 307) }))
	defer ts.Close()
	c, e := New(ts.URL, true)
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range []string{"quai_sendTransaction", "quai_getCode"} {
		if _, err := c.Read(context.Background(), m); err == nil {
			t.Fatal("expected refusal")
		}
	}
	if calls.Load() != 1 {
		t.Errorf("wrong outbound count %d", calls.Load())
	}
}
func TestContext(t *testing.T) {
	start := make(chan struct{})
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(start); <-release }))
	defer ts.Close()
	defer close(release)
	c, e := New(ts.URL, true)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan error, 1)
	go func() { _, err := c.Read(ctx, "quai_blockNumber"); ch <- err }()
	select {
	case <-start:
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
	cancel()
	select {
	case err := <-ch:
		if err == nil {
			t.Fatal("cancel ignored")
		}
	case <-time.After(time.Second):
		t.Fatal("context not honored")
	}
}
