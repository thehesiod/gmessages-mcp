// Package session persists the libgm AuthData (Google cookies + Messages pairing keys) in the OS keyring.
//
// Windows Credential Manager caps a credential blob at 2560 bytes and the serialized AuthData is larger,
// so the JSON is split across numbered entries: "<account>#n" holds the chunk count, "<account>#<i>" the chunks.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/zalando/go-keyring"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
)

const (
	service   = "gmessages-mcp"
	chunkSize = 2000
)

var ErrNoSession = errors.New("no saved session; run save_session_from_browser after signing in with `gmessages-mcp auth-browser`")

func countKey(account string) string { return account + "#n" }

func chunkKey(account string, i int) string { return fmt.Sprintf("%s#%d", account, i) }

func storedChunks(account string) (int, error) {
	raw, err := keyring.Get(service, countKey(account))
	if errors.Is(err, keyring.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read keyring chunk count: %w", err)
	}

	return strconv.Atoi(raw)
}

// Save writes the session, replacing any previous one for the account.
func Save(account string, auth *libgm.AuthData) error {
	data, err := json.Marshal(auth)
	if err != nil {
		return fmt.Errorf("marshal session: %w", err)
	}
	old, err := storedChunks(account)
	if err != nil {
		return err
	}

	s := string(data)
	n := 0
	for ; len(s) > 0; n++ {
		part := s[:min(chunkSize, len(s))]
		s = s[len(part):]
		if err := keyring.Set(service, chunkKey(account, n), part); err != nil {
			return fmt.Errorf("write keyring chunk %d: %w", n, err)
		}
	}
	if err := keyring.Set(service, countKey(account), strconv.Itoa(n)); err != nil {
		return fmt.Errorf("write keyring chunk count: %w", err)
	}
	for i := n; i < old; i++ {
		if err := keyring.Delete(service, chunkKey(account, i)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return fmt.Errorf("delete stale keyring chunk %d: %w", i, err)
		}
	}

	return nil
}

// Load returns the saved session, or ErrNoSession.
func Load(account string) (*libgm.AuthData, error) {
	n, err := storedChunks(account)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNoSession
	}

	var sb strings.Builder
	for i := range n {
		part, err := keyring.Get(service, chunkKey(account, i))
		if err != nil {
			return nil, fmt.Errorf("read keyring chunk %d: %w", i, err)
		}
		sb.WriteString(part)
	}
	auth := libgm.NewAuthData()
	if err := json.Unmarshal([]byte(sb.String()), auth); err != nil {
		return nil, fmt.Errorf("decode session: %w", err)
	}

	return auth, nil
}
