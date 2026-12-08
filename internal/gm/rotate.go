package gm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
)

// CookieRotationInterval matches how often browsers refresh Google's short-lived session cookies
// (__Secure-1PSIDTS / __Secure-3PSIDTS). Without it an imported session dies within minutes of the
// browser that owned it closing.
const CookieRotationInterval = 10 * time.Minute

// rotateCookiesBody is the fixed payload browsers post to RotateCookies.
const rotateCookiesBody = `[000,"-0000000000000000000"]`

// rotateCookiesURL is a var so tests can point it at a local server.
var rotateCookiesURL = "https://accounts.google.com/RotateCookies"

// ErrCookieRotationUnauthorized means Google refused to rotate: the session is revoked, or it is
// device-bound (Chrome DBSC) and needs the browser's TPM key.
var ErrCookieRotationUnauthorized = errors.New("google refused cookie rotation")

// RotateCookies asks Google to mint fresh short-lived session cookies, as a browser does in the
// background, and merges every cookie Google sets into auth. It reports how many cookies changed.
func RotateCookies(ctx context.Context, httpClient *http.Client, auth *libgm.AuthData) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rotateCookiesURL, strings.NewReader(rotateCookiesBody))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	auth.CookiesLock.RLock()
	for name, value := range auth.Cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	auth.CookiesLock.RUnlock()

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("rotate cookies: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, fmt.Errorf("%w: HTTP %d", ErrCookieRotationUnauthorized, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("rotate cookies: HTTP %d", resp.StatusCode)
	}

	changed := 0
	auth.CookiesLock.Lock()
	defer auth.CookiesLock.Unlock()
	if auth.Cookies == nil {
		return 0, errors.New("rotate cookies: session has no cookies")
	}
	for _, cookie := range resp.Cookies() {
		// Skip deletions: an empty or expired cookie would drop a credential the session needs.
		if cookie.Value == "" || cookie.MaxAge < 0 {
			continue
		}
		if auth.Cookies[cookie.Name] != cookie.Value {
			auth.Cookies[cookie.Name] = cookie.Value
			changed++
		}
	}

	return changed, nil
}

// RunCookieRotation rotates the session's Google cookies now and then every interval until ctx
// ends, calling save after each rotation that changed a cookie. Ticks with no cookies (signed out)
// are skipped; failures are logged and retried at the next tick.
func RunCookieRotation(ctx context.Context, auth *libgm.AuthData, interval time.Duration, save func(), log zerolog.Logger) {
	httpClient := &http.Client{Timeout: 30 * time.Second}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if hasCookies(auth) {
			changed, err := RotateCookies(ctx, httpClient, auth)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				log.Warn().Err(err).Msg("Google cookie rotation failed")
			case changed > 0:
				save()
				log.Info().Int("changed", changed).Msg("rotated Google session cookies")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func hasCookies(auth *libgm.AuthData) bool {
	auth.CookiesLock.RLock()
	defer auth.CookiesLock.RUnlock()

	return len(auth.Cookies) > 0
}
