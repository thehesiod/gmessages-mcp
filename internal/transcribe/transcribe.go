// Package transcribe sends audio to a local OpenAI-compatible speech-to-text endpoint
// (whisper.cpp's whisper-server) and caches the results on disk.
package transcribe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// DefaultURL is whisper-server started with --inference-path /v1/audio/transcriptions.
const DefaultURL = "http://127.0.0.1:9000/v1/audio/transcriptions"

type Result struct {
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
}

type Client struct {
	url      string
	cacheDir string
	http     *http.Client
}

// New refuses non-loopback URLs so voicemail audio never leaves the machine.
func New(endpoint, cacheDir string) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("transcribe URL must be http(s): %q", endpoint)
	}
	if h := u.Hostname(); h != "127.0.0.1" && h != "localhost" && h != "::1" {
		return nil, fmt.Errorf("transcribe URL must be on this machine (loopback), got host %q", h)
	}

	// No redirects: a 307/308 would resend the voicemail audio to wherever the local endpoint points.
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return &Client{url: endpoint, cacheDir: cacheDir, http: &http.Client{Timeout: 10 * time.Minute, CheckRedirect: noRedirect}}, nil
}

func (c *Client) cachePath(id string) string {
	return filepath.Join(c.cacheDir, filepath.Base(id)+".json")
}

// Cached returns a saved transcript, or nil when the voicemail has not been transcribed.
func (c *Client) Cached(id string) (*Result, error) {
	data, err := os.ReadFile(c.cachePath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Result
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("transcript cache %s: %w", id, err)
	}

	return &r, nil
}

// Transcribe sends a WAV file to the speech-to-text service and saves the result under id.
func (c *Client) Transcribe(ctx context.Context, id string, wav []byte) (*Result, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "voicemail.wav")
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(wav); err != nil {
		return nil, err
	}
	if err := mw.WriteField("response_format", "json"); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("speech-to-text service at %s (is whisper-server running?): %w", c.url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("speech-to-text HTTP %d: %.300s", resp.StatusCode, data)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("speech-to-text response: %w", err)
	}
	r := &Result{Text: collapse(out.Text), CreatedAt: time.Now()}
	if err := os.MkdirAll(c.cacheDir, 0o700); err != nil {
		return nil, err
	}
	enc, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(c.cachePath(id), enc, 0o600); err != nil {
		return nil, err
	}

	return r, nil
}

// collapse joins whisper's per-segment lines into one paragraph.
func collapse(s string) string {
	var b bytes.Buffer
	space := false
	for _, r := range s {
		if r == '\n' || r == ' ' || r == '\t' {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}

	return b.String()
}
