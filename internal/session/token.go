package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

// tokenKey is the keyring entry for the daemon's bearer token. It belongs to the daemon, not to a
// Google account, so it has no account prefix.
const tokenKey = "mcp-token"

// APIToken returns the bearer token MCP clients must send, creating and saving one on first use.
func APIToken() (string, error) {
	token, err := keyring.Get(service, tokenKey)
	if err == nil {
		return token, nil
	}
	if !errors.Is(err, keyring.ErrNotFound) {
		return "", fmt.Errorf("read MCP token from keyring: %w", err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token = hex.EncodeToString(raw)
	if err := keyring.Set(service, tokenKey, token); err != nil {
		return "", fmt.Errorf("save MCP token to keyring: %w", err)
	}

	return token, nil
}
