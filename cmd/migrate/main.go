package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"chat/internal/config"
	"chat/internal/logger"
	"chat/internal/migrate"
	"chat/internal/postgres"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		logger.New(os.Stderr).Error("migration command failed", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 || args[0] != "up" {
		return errors.New("usage: go run ./cmd/migrate up")
	}

	if err := config.LoadDotEnv(); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	connectCtx, cancelConnect := context.WithTimeout(ctx, 5*time.Second)
	db, err := postgres.Open(connectCtx, cfg.Postgres.ConnectionString())
	cancelConnect()
	if err != nil {
		return err
	}
	defer db.Close()

	applied, err := migrate.Up(ctx, db, os.DirFS("migrations"))
	if err != nil {
		return err
	}

	logger.NewWithLevel(os.Stderr, cfg.LogLevel).Info("migrations complete", "applied", applied)

	return nil
}
