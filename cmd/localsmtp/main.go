package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.io/razzkumar/localsmtp/internal/api"
	"github.io/razzkumar/localsmtp/internal/auth"
	"github.io/razzkumar/localsmtp/internal/config"
	"github.io/razzkumar/localsmtp/internal/smtpserver"
	"github.io/razzkumar/localsmtp/internal/sse"
	"github.io/razzkumar/localsmtp/internal/store"
)

func main() {
	_ = godotenv.Load()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, config.Load(), logger); err != nil {
		logger.Error("localsmtp stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	db, err := store.Open(ctx, cfg.DBPath, cfg.MaxMessages)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	if err := db.EnsureSchema(ctx); err != nil {
		return fmt.Errorf("ensure schema: %w", err)
	}

	authManager, err := auth.New(cfg.AuthSecret, 30*24*time.Hour)
	if err != nil {
		return fmt.Errorf("init auth: %w", err)
	}
	if cfg.AuthSecret == "" {
		logger.Warn("AUTH_SECRET not set; sessions reset on restart")
	}

	if cfg.SMTPAuthEnabled {
		logger.Info("smtp auth enabled", "username", cfg.SMTPUsername)
	} else {
		logger.Warn("smtp auth disabled; server accepts unauthenticated connections")
	}

	hub := sse.NewHub()
	smtpSrv := smtpserver.New(db, hub, logger, fmt.Sprintf(":%d", cfg.SMTPPort), smtpserver.AuthConfig{
		Enabled:  cfg.SMTPAuthEnabled,
		Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword,
	})
	httpSrv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:           api.NewServer(cfg, db, authManager, hub, logger),
		ReadHeaderTimeout: 10 * time.Second,
	}
	httpSrv.RegisterOnShutdown(hub.Close)

	serverErrors := make(chan error, 2)
	go func() {
		serverErrors <- fmt.Errorf("smtp server: %w", smtpSrv.ListenAndServe())
	}()
	go func() {
		logger.Info("http server listening", "addr", httpSrv.Addr)
		serverErrors <- fmt.Errorf("http server: %w", httpSrv.ListenAndServe())
	}()

	var serverErr error
	select {
	case <-ctx.Done():
	case serverErr = <-serverErrors:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(serverErr, httpSrv.Shutdown(shutdownCtx), smtpSrv.Close())
}
