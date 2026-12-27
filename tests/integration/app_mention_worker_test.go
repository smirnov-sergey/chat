//go:build integration

package integration_test

import (
	"context"
	"testing"
	"time"

	"chat/internal/app"
	"chat/internal/config"
	"chat/internal/model/notification"
)

func TestAppRunMentionWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, message, recipientID := enqueueMentionForWorker(t, ctx)

	var schema string
	if err := db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGOPTIONS", "-c search_path="+schema)
	cfg := config.Config{
		HTTPAddr:     "127.0.0.1:0",
		Postgres:     testPostgresConfig(t),
		StorageDir:   t.TempDir(),
		MaxPhotoSize: 5 * 1024 * 1024,
		MaxFileSize:  10 * 1024 * 1024,
	}

	appCtx, stop := context.WithCancel(ctx)
	appDone := make(chan struct{})
	var appErr error
	go func() {
		defer close(appDone)
		appErr = app.Run(appCtx, cfg)
	}()
	defer func() {
		stop()
		select {
		case <-appDone:
			if appErr != nil {
				t.Errorf("app.Run: %v", appErr)
			}
		case <-time.After(12 * time.Second):
			t.Error("app.Run did not stop after cancellation")
		}
	}()

	waitCtx, stopWaiting := context.WithTimeout(ctx, 10*time.Second)
	defer stopWaiting()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		var notificationExists, queueEmpty bool
		if err := db.QueryRowContext(waitCtx, `
			SELECT EXISTS (
			    SELECT 1 FROM notifications
			    WHERE conversation_message_id = $1 AND recipient_user_id = $2 AND kind = $3
			), NOT EXISTS (SELECT 1 FROM task_queue)`, message.ID, recipientID, notification.KindUserMention).
			Scan(&notificationExists, &queueEmpty); err != nil {
			t.Fatalf("read mention task state: %v", err)
		}
		if notificationExists && queueEmpty {
			return
		}
		select {
		case <-appDone:
			t.Fatal("app.Run stopped before completing the mention task")
		case <-waitCtx.Done():
			t.Fatal("app.Run did not complete the mention task")
		case <-ticker.C:
		}
	}
}
