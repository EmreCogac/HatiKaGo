// Command api serves the HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // distroless images have no zoneinfo

	"hatika-go/internal/config"
	httpapi "hatika-go/internal/delivery/http"
	"hatika-go/internal/infrastructure/clock"
	"hatika-go/internal/infrastructure/jwt"
	"hatika-go/internal/infrastructure/postgres"
	"hatika-go/internal/pkg/logger"
	"hatika-go/internal/pkg/password"
	"hatika-go/internal/usecase/auth"
	"hatika-go/internal/usecase/project"
	"hatika-go/internal/usecase/user"
)

const (
	shutdownTimeout = 10 * time.Second
	cleanupInterval = time.Hour
)

func main() {
	var err error
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		err = healthcheck()
	} else {
		err = run()
	}
	if err != nil {
		logger.New(os.Stderr).Error("fatal", "error", err.Error())
		os.Exit(1)
	}
}

// run only wires dependencies and manages the server's lifetime.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	log := logger.New(os.Stdout)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	clk := clock.System{}
	db, err := postgres.Open(ctx, cfg.DatabaseURL, clk)
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("get connection pool: %w", err)
	}
	defer func() { _ = sqlDB.Close() }()
	if cfg.Production() {
		if err := postgres.RejectSuperuser(ctx, db); err != nil {
			return err
		}
	}

	hasher, err := password.NewHasher(password.Cost)
	if err != nil {
		return err
	}
	store := postgres.NewStore(db)
	tokens := jwt.NewManager([]byte(cfg.JWT.Secret), cfg.JWT.Issuer, cfg.JWT.Audience, cfg.JWT.AccessTTL, clk)
	authService := auth.New(store, tokens, hasher, clk, cfg.JWT.RefreshTTL)

	router, err := httpapi.NewRouter(httpapi.Deps{
		Config: cfg, Logger: log, Clock: clk,
		Auth:     authService,
		Users:    user.New(store, hasher, clk),
		Projects: project.New(store, clk),
		Ping:     sqlDB.PingContext,
	})
	if err != nil {
		return err
	}

	go func() {
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			if err := authService.CleanupExpiredTokens(ctx); err != nil && ctx.Err() == nil {
				log.Error("token cleanup", "error", err.Error())
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	log.Info("listening", "port", cfg.Port, "env", cfg.Env)

	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// healthcheck is used by Docker: distroless images have no shell or curl.
func healthcheck() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	url := fmt.Sprintf("http://127.0.0.1:%d/readyz", config.Port())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("not ready: status %d", res.StatusCode)
	}
	return nil
}
