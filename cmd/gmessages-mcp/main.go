package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/thehesiod/gmessages-mcp/internal/browser"
	"github.com/thehesiod/gmessages-mcp/internal/fi"
	"github.com/thehesiod/gmessages-mcp/internal/session"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
)

const account = "default"

const usage = `gmessages-mcp — Google Messages (SMS/RCS) + Google Fi calls/voicemail MCP

  gmessages-mcp serve [-addr host:port]  run the MCP daemon (default 127.0.0.1:8766, path /mcp)
  gmessages-mcp call <tool> [json]      call a tool on the running daemon
  gmessages-mcp token                   print the auth header MCP clients must send (JSON, for headersHelper)
  gmessages-mcp auth-browser            launch the sign-in Chromium (CDP port 9230)
  gmessages-mcp save-cookies            copy Google cookies from the sign-in browser into the keyring
  gmessages-mcp fi-raw <Method> <json>  discovery: POST a raw MessageStore request (extension appended)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(ctx, os.Args[2:])
	case "call":
		err = runCall(ctx, os.Args[2:])
	case "token":
		err = runToken()
	case "auth-browser":
		err = runAuthBrowser()
	case "save-cookies":
		err = runSaveCookies(ctx)
	case "people-raw":
		err = runPeopleRaw(ctx, os.Args[2:])
	case "fi-raw":
		err = runFiRaw(ctx, os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runAuthBrowser() error {
	cmd, err := browser.Launch(account, browser.DefaultPort)
	if err != nil {
		return err
	}
	fmt.Printf("Launched %s on CDP port %d (profile %s).\n", cmd.Path, browser.DefaultPort, browser.ProfileDir(account))
	fmt.Println("Sign in to Google Fi there, then call save_session_from_browser (or `gmessages-mcp save-cookies`).")

	return nil
}

func runSaveCookies(ctx context.Context) error {
	cookies, err := browser.Cookies(ctx, browser.DefaultPort)
	if err != nil {
		return err
	}
	auth, err := session.Load(account)
	if errors.Is(err, session.ErrNoSession) {
		auth = libgm.NewAuthData()
	} else if err != nil {
		return err
	}
	auth.SetCookies(cookies)
	if err := session.Save(account, auth); err != nil {
		return err
	}
	fmt.Printf("Saved %d Google cookies to the keyring.\n", len(cookies))

	return nil
}

func runFiRaw(ctx context.Context, args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: fi-raw <Method> <json array of fields>")
	}
	auth, err := session.Load(account)
	if err != nil {
		return err
	}
	var fields []any
	if err := json.Unmarshal([]byte(args[1]), &fields); err != nil {
		return fmt.Errorf("fields: %w", err)
	}
	out, err := fi.New(auth).Call(ctx, args[0], fields)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)

	return enc.Encode(out)
}

func runPeopleRaw(ctx context.Context, numbers []string) error {
	auth, err := session.Load(account)
	if err != nil {
		return err
	}
	out, err := fi.New(auth).LookupRaw(ctx, numbers)
	if err != nil {
		return err
	}

	return json.NewEncoder(os.Stdout).Encode(out)
}
