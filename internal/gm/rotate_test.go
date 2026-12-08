package gm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
)

func useRotateServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	previous := rotateCookiesURL
	rotateCookiesURL = server.URL
	t.Cleanup(func() { rotateCookiesURL = previous })
}

func authWithCookies(cookies map[string]string) *libgm.AuthData {
	auth := libgm.NewAuthData()
	auth.SetCookies(cookies)

	return auth
}

func TestRotateCookiesMergesFreshCookies(t *testing.T) {
	useRotateServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if body, _ := io.ReadAll(r.Body); string(body) != rotateCookiesBody {
			t.Errorf("body = %q", body)
		}
		if c, err := r.Cookie("__Secure-1PSID"); err != nil || c.Value != "psid" {
			t.Errorf("request missing __Secure-1PSID: %v", err)
		}
		http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: "fresh"})
		http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSID", Value: "psid"})
		http.SetCookie(w, &http.Cookie{Name: "SAPISID", Value: "", MaxAge: -1})
	})
	auth := authWithCookies(map[string]string{"__Secure-1PSID": "psid", "__Secure-1PSIDTS": "stale", "SAPISID": "sap"})

	changed, err := RotateCookies(context.Background(), http.DefaultClient, auth)
	if err != nil {
		t.Fatalf("RotateCookies: %v", err)
	}
	if changed != 1 {
		t.Fatalf("changed = %d, want 1", changed)
	}
	if auth.Cookies["__Secure-1PSIDTS"] != "fresh" || auth.Cookies["SAPISID"] != "sap" {
		t.Fatalf("cookies after rotation = %v", auth.Cookies)
	}
}

func TestRotateCookiesReportsUnauthorized(t *testing.T) {
	useRotateServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	auth := authWithCookies(map[string]string{"__Secure-1PSIDTS": "stale"})

	if _, err := RotateCookies(context.Background(), http.DefaultClient, auth); !errors.Is(err, ErrCookieRotationUnauthorized) {
		t.Fatalf("err = %v, want ErrCookieRotationUnauthorized", err)
	}
	if auth.Cookies["__Secure-1PSIDTS"] != "stale" {
		t.Fatal("refused rotation must not change cookies")
	}
}

func TestRunCookieRotationSavesOnChange(t *testing.T) {
	useRotateServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "__Secure-1PSIDTS", Value: "fresh"})
	})
	auth := authWithCookies(map[string]string{"__Secure-1PSIDTS": "stale"})
	var saves atomic.Int32

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunCookieRotation(ctx, auth, CookieRotationInterval, func() { saves.Add(1) }, zerolog.Nop())
	}()
	deadline := time.Now().Add(5 * time.Second)
	for saves.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("first rotation did not save")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestRunCookieRotationSkipsSignedOutSession(t *testing.T) {
	var calls atomic.Int32
	useRotateServer(t, func(http.ResponseWriter, *http.Request) { calls.Add(1) })

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	RunCookieRotation(ctx, libgm.NewAuthData(), 10*time.Millisecond, func() {}, zerolog.Nop())
	if calls.Load() != 0 {
		t.Fatalf("rotation called Google %d times without cookies", calls.Load())
	}
}
