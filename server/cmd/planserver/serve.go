package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/newtovaux/planserver/internal/api"
	"github.com/newtovaux/planserver/internal/config"
	"github.com/newtovaux/planserver/internal/db"
	"github.com/newtovaux/planserver/internal/store"
)

// openStore loads the config, opens the database and applies migrations.
func openStore(ctx context.Context) (config.Config, *db.DB, *store.Store, error) {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return cfg, nil, nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	d, err := db.Open(cfg.DBPath)
	if err != nil {
		return cfg, nil, nil, err
	}
	if err := d.Migrate(ctx); err != nil {
		d.Close()
		return cfg, nil, nil, err
	}
	return cfg, d, store.New(d, store.Options{SessionIdle: cfg.SessionIdle, SessionMax: cfg.SessionMax}), nil
}

func migrate() error {
	_, d, _, err := openStore(context.Background())
	if err != nil {
		return err
	}
	fmt.Println("database is up to date")
	return d.Close()
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	cfg, d, st, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer d.Close()
	srv, err := api.New(cfg, st, log)
	if err != nil {
		return err
	}

	hs := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelError),
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("listening", "addr", cfg.ListenAddr, "origin", cfg.AppOrigin)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// healthcheck asks the server on LISTEN_ADDR for /healthz. It needs no other configuration, so a container
// healthcheck can run it. The image has no curl or shell.
func healthcheck() error {
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("LISTEN_ADDR %q is not host:port", addr)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %s", resp.Status)
	}
	return nil
}
