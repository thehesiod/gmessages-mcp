// Package fi talks to the Google Fi web-calls backend: the Jibe message store that holds call history
// and voicemail (messages.google.com/fiwebcalls). Requests are grpc-web "application/json+protobuf":
// positional JSON arrays, authenticated with the Google cookies + SAPISIDHASH from the libgm session.
package fi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
)

const (
	storeURL = "https://jibemessagestore.clients6.google.com/$rpc/google.communications.jibemessagestore.v1.MessageStore/"
	// Public browser keys of the Fi web-calls app (sent by the page itself, not secrets).
	storeAPIKey  = "AIzaSyC0N9tgNiKIXmX5oAxpHCO2J2-q_lYEqgM"
	peopleURL    = "https://people-pa.clients6.google.com/$rpc/google.internal.people.v2.InternalPeopleService/ListPeopleByKnownId"
	peopleAPIKey = "AIzaSyDlD2PrJA3F3mZr6gJcMf32TGd6FEUjE9U"
	origin       = "https://messages.google.com"
)

type Client struct {
	auth *libgm.AuthData
	http *http.Client
	// OnCookiesChanged is called after a response rotated a cookie, so the caller can persist the session.
	OnCookiesChanged func()
}

func New(auth *libgm.AuthData) *Client {
	return &Client{auth: auth, http: &http.Client{Timeout: 60 * time.Second}}
}

// extension is the trailing {"999": [["PROJECT_FI","US"], <request uuid>]} every store request carries.
func extension() map[string]any {
	return map[string]any{"999": []any{[]any{"PROJECT_FI", "US"}, uuid.NewString()}}
}

// Call invokes a MessageStore RPC with the positional request fields (the extension is appended) and
// returns the decoded positional response.
func (c *Client) Call(ctx context.Context, method string, fields []any) (any, error) {
	body, err := json.Marshal(append(fields, extension()))
	if err != nil {
		return nil, err
	}

	return c.CallRaw(ctx, method, body)
}

// CallRaw posts an already-encoded request body (used by the discovery CLI).
func (c *Client) CallRaw(ctx context.Context, method string, body []byte) (any, error) {
	return c.post(ctx, method, storeURL+method, storeAPIKey, body)
}

// post sends a grpc-web JSON request to a Google API as the messages.google.com page would.
func (c *Client) post(ctx context.Context, method, url, key string, body []byte) (any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json+protobuf")
	req.Header.Set("X-Goog-Api-Key", key)
	req.Header.Set("X-Goog-AuthUser", "0")
	req.Header.Set("X-User-Agent", "grpc-web-javascript/0.1")
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	c.auth.AddCookiesToRequest(req) // cookies + SAPISIDHASH for origin messages.google.com

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()
	before := len(resp.Cookies())
	c.auth.UpdateCookiesFromResponse(resp)
	if before > 0 && c.OnCookiesChanged != nil {
		c.OnCookiesChanged()
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: read body: %w", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d: %s", method, resp.StatusCode, truncate(string(data), 500))
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", method, err)
	}

	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n] + "…"
}
