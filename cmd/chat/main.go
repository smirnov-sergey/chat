package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"chat/internal/app"
	"chat/internal/config"
	"chat/internal/logger"
)

func main() {
	if err := run(); err != nil {
		logger.New(os.Stderr).Error("Chat failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return app.Run(ctx, cfg)
}
