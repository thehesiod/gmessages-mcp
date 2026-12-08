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
