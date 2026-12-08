// Package browser launches the sign-in Chromium and copies its Google cookies over CDP.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/coder/websocket"
)

const (
	DefaultPort = 9230
	LoginURL    = "https://messages.google.com/fiwebcalls/voicemail"
	MessagesURL = "https://messages.google.com/web/conversations"
)

// wantedCookies are the Google session cookies libgm and the Fi message store need, keyed by
// name with the domain to prefer when several cookies share a name.
var wantedCookies = map[string]string{
	"SID":               ".google.com",
	"HSID":              ".google.com",
	"SSID":              ".google.com",
	"APISID":            ".google.com",
	"SAPISID":           ".google.com",
	"__Secure-1PSID":    ".google.com",
	"__Secure-3PSID":    ".google.com",
	"__Secure-1PAPISID": ".google.com",
	"__Secure-3PAPISID": ".google.com",
	"__Secure-1PSIDTS":  ".google.com",
	"__Secure-3PSIDTS":  ".google.com",
	"OSID":              "messages.google.com",
}

var requiredCookies = []string{"SID", "HSID", "SSID", "APISID", "SAPISID", "OSID"}

func BaseDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		panic(fmt.Sprintf("no home dir: %v", err))
	}

	return filepath.Join(home, ".gmessages-mcp")
}

func ProfileDir(account string) string {
	return filepath.Join(BaseDir(), "chrome-profiles", account)
}

func FindChromium() (string, error) {
	if env := os.Getenv("GMESSAGES_MCP_CHROMIUM"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env, nil
		}
	}

	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, "Downloads", "chrome-win", "chrome-win", "chrome.exe"),
		filepath.Join(home, "Downloads", "chrome-win", "chrome.exe"),
	}
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			if base := os.Getenv(env); base != "" {
				candidates = append(candidates,
					filepath.Join(base, "Chromium", "Application", "chrome.exe"),
					filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	case "darwin":
		candidates = append(candidates,
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}

	return "", errors.New("Chromium/Chrome not found; set GMESSAGES_MCP_CHROMIUM=<path>")
}

// Launch starts Chromium with a persistent profile and remote debugging, returning once it has started.
func Launch(account string, port int) (*exec.Cmd, error) {
	chromium, err := FindChromium()
	if err != nil {
		return nil, err
	}
	profile := ProfileDir(account)
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, err
	}
	cmd := exec.Command(chromium,
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--user-data-dir="+profile,
		"--no-first-run",
		"--no-default-browser-check",
		LoginURL,
		MessagesURL,
	)

	return cmd, cmd.Start()
}

// Cookies reads the Google session cookies from the Chromium listening on port.
func Cookies(ctx context.Context, port int) (map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/version", port), nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sign-in browser not reachable on port %d (run `gmessages-mcp auth-browser`): %w", port, err)
	}
	defer resp.Body.Close()
	var version struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&version); err != nil {
		return nil, fmt.Errorf("decode CDP version: %w", err)
	}

	ws, _, err := websocket.Dial(ctx, version.WebSocketDebuggerURL, nil)
	if err != nil {
		return nil, fmt.Errorf("connect CDP: %w", err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(64 << 20)

	msg, _ := json.Marshal(map[string]any{"id": 1, "method": "Storage.getCookies"})
	if err := ws.Write(ctx, websocket.MessageText, msg); err != nil {
		return nil, fmt.Errorf("CDP write: %w", err)
	}
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("CDP read: %w", err)
		}
		var reply struct {
			ID     int `json:"id"`
			Result struct {
				Cookies []struct {
					Name   string `json:"name"`
					Value  string `json:"value"`
					Domain string `json:"domain"`
				} `json:"cookies"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(data, &reply); err != nil {
			return nil, fmt.Errorf("decode CDP reply: %w", err)
		}
		if reply.ID != 1 {
			continue
		}
		if reply.Error != nil {
			return nil, fmt.Errorf("Storage.getCookies: %s", reply.Error.Message)
		}

		out := map[string]string{}
		for _, c := range reply.Result.Cookies {
			domain, ok := wantedCookies[c.Name]
			if !ok {
				continue
			}
			// Exact domain only: accounts.google.com also sets an OSID, which messages.google.com rejects.
			if c.Domain == domain {
				out[c.Name] = c.Value
			}
		}
		var missing []string
		for _, name := range requiredCookies {
			if out[name] == "" {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("sign-in browser is missing Google cookies %v; sign in at %s and open %s first", missing, LoginURL, MessagesURL)
		}

		return out, nil
	}
}
