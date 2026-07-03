package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Rinsuind/alertyG/internal/clients"
	"github.com/Rinsuind/alertyG/internal/config"
	"github.com/Rinsuind/alertyG/internal/logging"
	"github.com/Rinsuind/alertyG/internal/notifier"
	"github.com/Rinsuind/alertyG/internal/server"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("alertyG", flag.ContinueOnError)
	fs.SetOutput(stderr)

	configPath := fs.String("config", "config.toml", "Path to the configuration file")
	fs.String("addr", "", "Address to listen on as host:port (overrides config file and ALERTYG_ADDR)")
	fs.String("proxy_url", "", "URL of the proxy server to use for outgoing requests (overrides config file and ALERTYG_PROXY_URL)")
	fs.String("log_level", "", "Log level: debug|info|warn|error (overrides config file and ALERTYG_LOG_LEVEL)")
	fs.String("logger", "", "Log format: text|json (overrides config file and ALERTYG_LOGGER)")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	cfg, err := config.Load(*configPath, config.OverridesFromFlags(fs))
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logger := logging.New(stdout, cfg.Application.LogLevel, cfg.Application.Logger)
	slog.SetDefault(logger)

	routes := make(map[string]string, len(cfg.Routes))
	for name, r := range cfg.Routes {
		routes[name] = r.WebhookURL
	}

	logger.Info("starting alertyG",
		"addr", cfg.Application.Addr,
		"log_level", cfg.Application.LogLevel,
		"timezone", cfg.Application.Timezone,
		"routes", len(routes),
	)

	httpClient, err := clients.NewClient(cfg.Application.ProxyURL)
	if err != nil {
		return fmt.Errorf("init http client: %w", err)
	}
	ntf, err := notifier.NewNotifier(
		httpClient,
		logger,
		cfg.Templates.Header,
		cfg.Templates.Message,
		cfg.Application.Timezone,
		notifier.RouteByLabel("channel", routes),
		time.Duration(cfg.Application.ResolvedTTLMinutes)*time.Minute,
	)
	if err != nil {
		return fmt.Errorf("init notifier: %w", err)
	}
	stop := make(chan struct{})
	ntf.StartCleanup(stop)

	srv := server.NewServer(cfg.Application.Addr, ntf, logger)

	serverErr := make(chan error, 1)
	go func() {
		if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case err := <-serverErr:
		close(stop)
		if err != nil {
			return fmt.Errorf("server stopped: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	close(stop)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	return nil
}
