package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/rs/zerolog"

	"github.com/thehesiod/gmessages-mcp/internal/browser"
	"github.com/thehesiod/gmessages-mcp/internal/server"
	"github.com/thehesiod/gmessages-mcp/internal/transcribe"
)

const defaultAddr = "127.0.0.1:8766"

func runServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", defaultAddr, "listen address")
	sttURL := fs.String("transcribe-url", transcribe.DefaultURL, "local OpenAI-compatible speech-to-text endpoint (whisper-server)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	logPath := filepath.Join(browser.BaseDir(), "gmessages-mcp.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	log := zerolog.New(zerolog.MultiLevelWriter(logFile, zerolog.ConsoleWriter{Out: os.Stderr})).
		With().Timestamp().Logger().Level(zerolog.InfoLevel)

	stt, err := transcribe.New(*sttURL, filepath.Join(browser.BaseDir(), "transcripts"))
	if err != nil {
		return err
	}
	srv, err := server.New(ctx, account, log, stt)
	if err != nil {
		return err
	}
	defer srv.Close()

	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()
	log.Info().Str("addr", *addr).Msg("serving MCP at /mcp")

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// runCall invokes one tool on the running daemon: gmessages-mcp call <tool> [json args].
func runCall(ctx context.Context, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("usage: call <tool> [json object of arguments]")
	}
	toolArgs := map[string]any{}
	if len(args) == 2 {
		if err := json.Unmarshal([]byte(args[1]), &toolArgs); err != nil {
			return fmt.Errorf("arguments: %w", err)
		}
	}
	addr := os.Getenv("GMESSAGES_MCP_ADDR")
	if addr == "" {
		addr = defaultAddr
	}
	c, err := client.NewStreamableHttpClient("http://" + addr + "/mcp")
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Start(ctx); err != nil {
		return err
	}
	init := mcp.InitializeRequest{}
	init.Params.ClientInfo = mcp.Implementation{Name: "gmessages-mcp-cli", Version: "0.1.0"}
	if _, err := c.Initialize(ctx, init); err != nil {
		return fmt.Errorf("initialize (is `gmessages-mcp serve` running on %s?): %w", addr, err)
	}
	req := mcp.CallToolRequest{}
	req.Params.Name = args[0]
	req.Params.Arguments = toolArgs
	res, err := c.CallTool(ctx, req)
	if err != nil {
		return err
	}
	for _, content := range res.Content {
		if t, ok := content.(mcp.TextContent); ok {
			fmt.Println(t.Text)
		}
	}
	if res.IsError {
		return errors.New("tool returned an error")
	}

	return nil
}
