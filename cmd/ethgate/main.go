// Command ethgate runs an HTTP JSON-RPC 2.0 proxy for Ethereum nodes
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bitsarebits/ethgate/internal/config"
	"github.com/bitsarebits/ethgate/internal/proxy"
	"github.com/bitsarebits/ethgate/internal/upstream"
)

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "ethgate: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("ethgate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "", "path of the YAML configuration file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if fs.NArg() > 0 {
		fs.Usage()
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	slogLevel, err := cfg.Server.SlogLevel()
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slogLevel}))

	client, err := upstream.NewClient(upstream.Config{
		URL:              cfg.Upstream.URL,
		Name:             cfg.Upstream.Name,
		Timeout:          cfg.Upstream.Timeout,
		MaxResponseBytes: cfg.Upstream.MaxResponseBytes,
	})
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()

	proxyHandler, err := proxy.NewHandler(client, logger, cfg.Proxy.MaxBodyBytes)
	if err != nil {
		return err
	}

	// enforces the POST / contract strictly (returning 404 on /unknown),
	// keeps proxy.Handler's 405 + Allow: POST behavior on GET /
	mux := http.NewServeMux()
	mux.Handle("/{$}", proxyHandler)

	httpServer := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	ln, err := net.Listen("tcp", cfg.Server.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Server.ListenAddr, err)
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("starting http server",
		"listen_addr", ln.Addr().String(),
		"log_level", strings.ToLower(slogLevel.String()),
		"shutdown_timeout", cfg.Server.ShutdownTimeout.String(),
		"max_body_bytes", cfg.Proxy.MaxBodyBytes,
		"upstream_timeout", cfg.Upstream.Timeout.String(),
		"upstream_max_response_bytes", cfg.Upstream.MaxResponseBytes,
		"upstream_name", client.Name(),
	)

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- httpServer.Serve(ln)
	}()

	select {
	case err := <-doneCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "err", err)
			return fmt.Errorf("http server failed: %w", err)
		}
	case <-sigCtx.Done():
		logger.Info("shutting down http server", "timeout", cfg.Server.ShutdownTimeout.String())
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
		defer cancel()
		stop()

		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			logger.Error("shutdown failed", "err", err)
			_ = httpServer.Close()
			if serveErr := <-doneCh; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				logger.Error("http server failed during shutdown", "err", serveErr)
			}
			return fmt.Errorf("shutdown failed: %w", err)
		}

		if err := <-doneCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed during shutdown", "err", err)
			return fmt.Errorf("http server failed: %w", err)
		}

		logger.Info("http server stopped")
	}

	return nil
}
