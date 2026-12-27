//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/logger"
	"chat/internal/model/conversation"
	"chat/internal/model/notification"
	"chat/internal/repository"
	"chat/internal/worker"
)

func TestUserMentionWorkerRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, message, recipientID := enqueueMentionForWorker(t, ctx)

	var subscriptions events.Subscriptions
	mentionWorker := worker.NewUserMentionWorker(db, slog.New(slog.DiscardHandler), &subscriptions)
	runCtx, stop := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		mentionWorker.Run(runCtx)
	}()
	defer func() {
		stop()
		select {
		case <-finished:
		case <-time.After(2 * time.Second):
			t.Error("mention worker did not stop after cancellation")
		}
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var tasks, notifications int
		if err := db.QueryRowContext(ctx, `
			SELECT (SELECT count(*) FROM task_queue),
			       (SELECT count(*) FROM notifications
			        WHERE conversation_message_id = $1 AND recipient_user_id = $2 AND kind = $3)`,
			message.ID, recipientID, notification.KindUserMention).Scan(&tasks, &notifications); err != nil {
			t.Fatal(err)
		}
		if tasks == 0 && notifications == 1 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("worker did not complete the task: %d tasks, %d notifications", tasks, notifications)
		case <-finished:
			t.Fatal("worker stopped before completing the task")
		case <-ticker.C:
		}
	}
}

type mentionNotifierFunc func([]int64)

func (notify mentionNotifierFunc) NotifyLists(userIDs []int64) {
	notify(userIDs)
}

func TestUserMentionWorkerNotifiesAfterEdit(t *testing.T) {
	for _, tt := range []struct {
		name          string
		alreadyExists bool
	}{
		{name: "new mention"},
		{name: "existing notification", alreadyExists: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db, userIDs := conversationTestDB(t, ctx)
			ownerID, recipientID := userIDs[0], userIDs[1]
			group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, userIDs[1:2], time.Now().UTC())
			store := repository.NewConversationMessageStore(db)
			messageResult, err := store.Create(ctx, group.ID, ownerID, "Без упоминания", newTestClientMessageID(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			message := messageResult.Message
			if _, err := store.Edit(ctx, group.ID, ownerID, message.ID, "@anna", time.Now().UTC(), "anna"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, "UPDATE task_queue SET available_at = $1", time.Now().UTC().Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			if tt.alreadyExists {
				if _, err := db.ExecContext(ctx, `
					INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
					VALUES ($1, $2, $3, $4, $5)`, group.ID, recipientID, notification.KindUserMention, message.ID, message.CreatedAt); err != nil {
					t.Fatal(err)
				}
			}

			var subscriptions events.Subscriptions
			first, unsubscribeFirst := subscriptions.SubscribeList(recipientID, []byte("recipient-session"))
			defer unsubscribeFirst()
			second, unsubscribeSecond := subscriptions.SubscribeList(recipientID, []byte("recipient-other-session"))
			defer unsubscribeSecond()
			owner, unsubscribeOwner := subscriptions.SubscribeList(ownerID, []byte("owner-session"))
			defer unsubscribeOwner()
			notifier := mentionNotifierFunc(func(userIDs []int64) {
				items := listTestNotifications(t, ctx, repository.NewNotificationRepository(db), recipientID)
				if len(items) != 1 || items[0].ConversationMessageID == nil || *items[0].ConversationMessageID != message.ID {
					t.Fatalf("notifications at signal = %+v, want the committed notification for message %d", items, message.ID)
				}
				subscriptions.NotifyLists(userIDs)
			})
			mentionWorker := worker.NewUserMentionWorker(db, slog.New(slog.DiscardHandler), notifier)
			if processed, err := mentionWorker.ProcessNext(ctx); err != nil || !processed {
				t.Fatalf("process edited mention = (%v, %v), want success", processed, err)
			}
			for _, signals := range []<-chan struct{}{first, second} {
				select {
				case <-signals:
					if tt.alreadyExists {
						t.Error("received signal for an existing notification")
					}
				default:
					if !tt.alreadyExists {
						t.Error("recipient did not receive notification signal")
					}
				}
			}
			select {
			case <-owner:
				t.Error("owner received another user's notification signal")
			default:
			}
			items := listTestNotifications(t, ctx, repository.NewNotificationRepository(db), recipientID)
			if len(items) != 1 || items[0].ConversationMessageID == nil || *items[0].ConversationMessageID != message.ID {
				t.Fatalf("notifications after editing = %+v, want the notification for message %d", items, message.ID)
			}
		})
	}
}

func TestUserMentionWorkerRetries(t *testing.T) {
	for _, tt := range []struct {
		name        string
		failures    int
		wantSuccess bool
	}{
		{name: "recovers after a failed completion", failures: 1, wantSuccess: true},
		{name: "stops after the sixth failure", failures: 6},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db, message, recipientID := enqueueMentionForWorker(t, ctx)
			if _, err := db.ExecContext(ctx, `
				CREATE TABLE mention_task_delete_guard (
					task_id BIGINT PRIMARY KEY REFERENCES task_queue (id)
				)`); err != nil {
				t.Fatal(err)
			}
			var taskID int64
			if err := db.QueryRowContext(ctx, `
				INSERT INTO mention_task_delete_guard
				SELECT id FROM task_queue
				RETURNING task_id`).Scan(&taskID); err != nil {
				t.Fatal(err)
			}

			var output bytes.Buffer
			var subscriptions events.Subscriptions
			signals, unsubscribe := subscriptions.SubscribeList(recipientID, []byte("recipient-session"))
			defer unsubscribe()
			mentionWorker := worker.NewUserMentionWorker(db, logger.New(&output), &subscriptions)
			assertLog := func(level slog.Level, logMessage string, attempt int) {
				t.Helper()
				var entry struct {
					Level                 string `json:"level"`
					Message               string `json:"msg"`
					TaskID                int64  `json:"task_id"`
					ConversationMessageID int64  `json:"conversation_message_id"`
					Attempt               int    `json:"attempt"`
					Error                 string `json:"error"`
				}
				if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
					t.Fatalf("read worker log %q: %v", output.String(), err)
				}
				output.Reset()
				if entry.Level != level.String() || entry.Message != logMessage ||
					entry.TaskID != taskID || entry.ConversationMessageID != message.ID || entry.Attempt != attempt {
					t.Fatalf("worker log = %+v, want %s %q for task %d, message %d, attempt %d",
						entry, level, logMessage, taskID, message.ID, attempt)
				}
				if (entry.Error != "") != (level == slog.LevelWarn) {
					t.Fatalf("worker log error = %q for level %s", entry.Error, level)
				}
			}
			delays := []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 5 * time.Minute, 5 * time.Minute}
			for attempt := 1; attempt <= tt.failures; attempt++ {
				readyAt := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
				if _, err := db.ExecContext(ctx, "UPDATE task_queue SET available_at = $1", readyAt); err != nil {
					t.Fatal(err)
				}
				startedAt := time.Now().UTC().Truncate(time.Microsecond)
				processed, err := mentionWorker.ProcessNext(ctx)
				finishedAt := time.Now().UTC()
				if err != nil || !processed {
					t.Fatalf("process attempt %d = (%v, %v), want a saved failure", attempt, processed, err)
				}
				assertLog(slog.LevelWarn, "user mention task failed", attempt)
				select {
				case <-signals:
					t.Fatal("received notification signal for a rolled back completion")
				default:
				}

				var attempts, notifications int
				var lastError string
				var availableAt time.Time
				var failedAt sql.NullTime
				if err := db.QueryRowContext(ctx, `
					SELECT attempts, last_error, available_at, failed_at,
					       (SELECT count(*) FROM notifications WHERE conversation_message_id = $1)
					FROM task_queue`, message.ID).Scan(&attempts, &lastError, &availableAt, &failedAt, &notifications); err != nil {
					t.Fatal(err)
				}
				if attempts != attempt || !strings.Contains(lastError, "mention_task_delete_guard_task_id_fkey") || notifications != 0 {
					t.Fatalf("after attempt %d: attempts = %d, last_error = %q, notifications = %d", attempt, attempts, lastError, notifications)
				}
				if attempt <= len(delays) {
					delay := delays[attempt-1]
					if failedAt.Valid || availableAt.Before(startedAt.Add(delay)) || availableAt.After(finishedAt.Add(delay)) {
						t.Fatalf("after attempt %d: available_at = %v, failed_at = %v, want retry after %v", attempt, availableAt, failedAt, delay)
					}
				} else if !failedAt.Valid || failedAt.Time.Before(startedAt) || failedAt.Time.After(finishedAt) ||
					!availableAt.Equal(readyAt) {
					t.Fatalf("after final attempt: available_at = %v, failed_at = %v", availableAt, failedAt)
				}
			}

			if tt.wantSuccess {
				if _, err := db.ExecContext(ctx, "DROP TABLE mention_task_delete_guard"); err != nil {
					t.Fatal(err)
				}
				if _, err := db.ExecContext(ctx, "UPDATE task_queue SET available_at = $1", time.Now().UTC().Add(-time.Hour)); err != nil {
					t.Fatal(err)
				}
				if processed, err := mentionWorker.ProcessNext(ctx); err != nil || !processed {
					t.Fatalf("process recovered task = (%v, %v), want success", processed, err)
				}
				assertLog(slog.LevelInfo, "user mention task completed", tt.failures+1)
				select {
				case <-signals:
				default:
					t.Fatal("recipient did not receive a signal after recovery")
				}
				items := listTestNotifications(t, ctx, repository.NewNotificationRepository(db), recipientID)
				if len(items) != 1 || items[0].ConversationMessageID == nil ||
					*items[0].ConversationMessageID != message.ID || !items[0].CreatedAt.Equal(message.CreatedAt) {
					t.Fatalf("notifications after recovery = %+v, want the notification for message %d", items, message.ID)
				}
			}

			if processed, err := mentionWorker.ProcessNext(ctx); err != nil || processed {
				t.Fatalf("process next task = (%v, %v), want no ready tasks", processed, err)
			}
			if output.Len() != 0 {
				t.Fatalf("worker logged with no ready tasks: %s", output.String())
			}
		})
	}
}

func enqueueMentionForWorker(t *testing.T, ctx context.Context) (*sql.DB, *conversation.Message, int64) {
	t.Helper()
	db, userIDs := conversationTestDB(t, ctx)
	ownerID, recipientID := userIDs[0], userIDs[1]
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, userIDs[1:2], time.Now().UTC())
	messageResult, err := repository.NewConversationMessageStore(db).Create(ctx, group.ID, ownerID, "@anna", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := repository.NewTaskQueueRepository(tx).EnqueueUserMentions(ctx, group.ID, message.ID, []string{"anna"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE task_queue SET available_at = $1", time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db, message, recipientID
}
