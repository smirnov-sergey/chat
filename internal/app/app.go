package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"chat/internal/config"
	"chat/internal/events"
	"chat/internal/handlers"
	"chat/internal/logger"
	"chat/internal/password"
	"chat/internal/photo"
	"chat/internal/postgres"
	"chat/internal/repository"
	"chat/internal/router"
	"chat/internal/service"
	"chat/internal/storage"
	"chat/internal/webui"
	"chat/internal/worker"
)

const sessionLifetime = 7 * 24 * time.Hour

func Run(ctx context.Context, cfg config.Config) (runErr error) {
	l := logger.NewWithLevel(os.Stderr, cfg.LogLevel)

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		ErrorLog:          slog.NewLogLogger(l.With("component", "net/http").Handler(), slog.LevelError),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer listener.Close()

	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	db, err := postgres.Open(connectCtx, cfg.Postgres.ConnectionString())
	cancel()
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close PostgreSQL: %w", err))
		}
	}()

	var subscriptions events.Subscriptions

	userRepository := repository.NewUserRepository(db)
	userRegistrationStore := repository.NewUserRegistrationStore(db)
	sessionService, err := service.NewSessionService(repository.NewSessionRepository(db), sessionLifetime, &subscriptions)
	if err != nil {
		return fmt.Errorf("create session service: %w", err)
	}

	photoStorage, err := storage.NewPhotoStorage(cfg.PhotoStorageDir(), l)
	if err != nil {
		return fmt.Errorf("create photo storage: %w", err)
	}
	defer func() {
		if err := photoStorage.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close photo storage: %w", err))
		}
	}()

	photoProcessor, err := photo.NewProcessor(cfg.MaxPhotoSize)
	if err != nil {
		return fmt.Errorf("create photo processor: %w", err)
	}

	userService, err := service.NewUserService(userRepository, userRegistrationStore, password.Argon2id{}, sessionService, photoProcessor, photoStorage, sessionLifetime)
	if err != nil {
		return fmt.Errorf("create user service: %w", err)
	}

	userHandler := handlers.NewUserHandler(userService, cfg.SessionCookieSecure, cfg.MaxPhotoSize)

	conversationRepository := repository.NewConversationRepository(db)
	conversationDirectStore := repository.NewConversationDirectStore(db)
	conversationPersonalStore := repository.NewConversationPersonalStore(db)
	conversationGroupStore := repository.NewConversationGroupStore(db)
	conversationService := service.NewConversationService(
		userRepository,
		conversationRepository,
		conversationDirectStore,
		conversationPersonalStore,
		conversationGroupStore,
		&subscriptions,
	)
	conversationHandler := handlers.NewConversationHandler(conversationService)

	conversationMessageRepository := repository.NewConversationMessageRepository(db)
	conversationMessageFileRepository := repository.NewConversationMessageFileRepository(db)
	conversationMessageStore := repository.NewConversationMessageStore(db)
	fileStorage, err := storage.NewFileStorage(cfg.FileStorageDir(), cfg.MaxFileSize, l)
	if err != nil {
		return fmt.Errorf("create file storage: %w", err)
	}

	defer func() {
		if err := fileStorage.Close(); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("close file storage: %w", err))
		}
	}()

	conversationMessageService := service.NewConversationMessageService(
		conversationRepository,
		conversationMessageRepository,
		conversationMessageFileRepository,
		conversationMessageStore,
		&subscriptions,
		fileStorage,
		cfg.MaxFileSize,
		l,
	)
	conversationMessageHandler := handlers.NewConversationMessageHandler(conversationMessageService, cfg.MaxFileSize)

	conversationEventsHandler := handlers.NewConversationEventsHandler(conversationService, sessionService, &subscriptions, ctx.Done())

	notificationRepository := repository.NewNotificationRepository(db)
	notificationService := service.NewNotificationService(notificationRepository)
	notificationHandler := handlers.NewNotificationHandler(notificationService)

	appRouter := router.New(
		userHandler,
		conversationHandler,
		conversationMessageHandler,
		conversationEventsHandler,
		notificationHandler,
	)

	requestIDMiddleware := handlers.RequestIDMiddleware()
	loggingMiddleware := handlers.LoggingMiddleware(l)
	recoveryMiddleware := handlers.RecoveryMiddleware(l)
	crossOriginProtectionMiddleware := handlers.CrossOriginProtectionMiddleware()
	authRateLimitMiddleware := handlers.AuthRateLimitMiddleware()
	sessionMiddleware := handlers.SessionMiddleware(sessionService)
	newHandler := requestIDMiddleware(
		loggingMiddleware(
			recoveryMiddleware(
				crossOriginProtectionMiddleware(
					authRateLimitMiddleware(
						sessionMiddleware(appRouter),
					),
				),
			),
		),
	)

	server.Handler = newHandler
	if cfg.FrontendDir != "" {
		root, err := os.OpenRoot(cfg.FrontendDir)
		if err != nil {
			return fmt.Errorf("open frontend directory: %w", err)
		}
		defer root.Close()

		server.Handler, err = webui.NewHandler(newHandler, root.FS())
		if err != nil {
			return err
		}
	}

	l.Info("PostgreSQL connected")
	l.Info("HTTP server listening", "addr", listener.Addr().String())

	mentionWorker := worker.NewUserMentionWorker(db, l.With("component", "user_mention_worker"), &subscriptions)
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})

	go func() {
		defer close(workerDone)
		mentionWorker.Run(workerCtx)
	}()
	defer func() {
		stopWorker()
		<-workerDone
	}()

	if err := serve(ctx, server, listener, 10*time.Second, l); err != nil {
		return err
	}

	l.Info("HTTP server stopped")

	return nil
}
