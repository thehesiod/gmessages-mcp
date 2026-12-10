package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLocalOnly(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := localOnly(ok)
	cases := []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:8766", "", http.StatusOK},
		{"localhost:8766", "", http.StatusOK},
		{"[::1]:8766", "", http.StatusOK},
		{"127.0.0.1:8766", "http://localhost:3000", http.StatusOK},
		{"evil.example:8766", "", http.StatusForbidden},
		{"127.0.0.1.evil.example:8766", "", http.StatusForbidden},
		{"127.0.0.1:8766", "https://evil.example", http.StatusForbidden},
		{"127.0.0.1:8766", "null", http.StatusForbidden},
		{"192.168.1.5:8766", "", http.StatusForbidden},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.RemoteAddr = "127.0.0.1:51000"
		req.Host = c.host
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("host=%q origin=%q: got %d, want %d", c.host, c.origin, rec.Code, c.want)
		}
	}
}

func TestLocalOnlyRejectsRemotePeer(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := localOnly(ok)
	for _, peer := range []string{"203.0.113.7:40000", "[2001:db8::1]:40000", "garbage"} {
		// A remote client can claim a loopback Host and omit Origin; the peer address still gives it away.
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.RemoteAddr = peer
		req.Host = "localhost:8766"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("peer=%q: got %d, want 403", peer, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "[::1]:40000"
	req.Host = "localhost:8766"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("peer=[::1]: got %d, want 200", rec.Code)
	}
}

func TestRequireToken(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	h := requireToken("s3cret", ok)
	cases := []struct {
		auth string
		want int
	}{
		{"Bearer s3cret", http.StatusOK},
		{"", http.StatusUnauthorized},
		{"Bearer wrong", http.StatusUnauthorized},
		{"Bearer s3cre", http.StatusUnauthorized},
		{"s3cret", http.StatusUnauthorized},
		{"Basic s3cret", http.StatusUnauthorized},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		if c.auth != "" {
			req.Header.Set("Authorization", c.auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("auth=%q: got %d, want %d", c.auth, rec.Code, c.want)
		}
	}
}
