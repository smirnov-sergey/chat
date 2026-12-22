//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationMessageStoreEnqueuesUserMentions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE notifications
		ADD CONSTRAINT reject_mention_notification CHECK (kind <> 'user_mention')`); err != nil {
		t.Fatal(err)
	}

	var subscriptions events.Subscriptions
	store := repository.NewConversationMessageStore(db)
	messages := service.NewConversationMessageService(nil, nil, store, &subscriptions)

	const text = "@Anna, привет! @ANNA, это тебе. @ivan @oleg"
	clientMessageID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	message, err := messages.Create(ctx, group.ID, ids[0], text, clientMessageID)
	if err != nil {
		t.Fatal(err)
	}
	if message.Text != text || message.ClientMessageID == nil || *message.ClientMessageID != clientMessageID {
		t.Fatalf("stored message = %q, want %q", message.Text, text)
	}
	assertConversationMessage(t, ctx, db, *message)

	var count int
	var messageID, recipientUserID int64
	var kind string
	if err := db.QueryRowContext(ctx, `
		SELECT task_queue.kind, task_queue_user_mentions.conversation_message_id,
		       task_queue_user_mentions.recipient_user_id, (SELECT count(*) FROM task_queue)
		FROM task_queue
			JOIN task_queue_user_mentions ON task_queue_user_mentions.task_id = task_queue.id`).
		Scan(&kind, &messageID, &recipientUserID, &count); err != nil {
		t.Fatal(err)
	}
	if count != 1 || kind != "notify_user_mention" || messageID != message.ID || recipientUserID != ids[1] {
		t.Fatalf("queue = (%d tasks, kind %q, message %d, recipient %d), want one mention task for message %d and recipient %d",
			count, kind, messageID, recipientUserID, message.ID, ids[1])
	}
}

func TestConversationMessageStoreRollsBackWhenMentionEnqueueFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE task_queue_user_mentions
		ADD CONSTRAINT reject_mention_task CHECK (recipient_user_id < 0)`); err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)

	clientMessageID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	message, userIDs, err := store.Create(ctx, group.ID, ids[0], "@anna, привет!", clientMessageID, "anna")
	var pgErr *pgconn.PgError
	if message != nil || userIDs != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_mention_task" {
		t.Fatalf("create message = (%+v, %v, %v), want the queue constraint violation", message, userIDs, err)
	}
	page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("history after rollback = (%+v, %v), want empty", page, err)
	}
	var tasks, details int
	if err := db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM task_queue),
		       (SELECT count(*) FROM task_queue_user_mentions)`).Scan(&tasks, &details); err != nil || tasks != 0 || details != 0 {
		t.Fatalf("queue after rollback = (%d tasks, %d details, %v), want empty", tasks, details, err)
	}
	if _, err := db.ExecContext(ctx, "ALTER TABLE task_queue_user_mentions DROP CONSTRAINT reject_mention_task"); err != nil {
		t.Fatal(err)
	}
	message, _, err = store.Create(ctx, group.ID, ids[0], "@anna, привет!", clientMessageID, "anna")
	if err != nil || message == nil || message.ClientMessageID == nil || *message.ClientMessageID != clientMessageID {
		t.Fatalf("retry after rollback = (%+v, %v), want a new message", message, err)
	}
	assertConversationMessage(t, ctx, db, *message)
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).
		Scan(&details); err != nil || details != 1 {
		t.Fatalf("queue after retry = (%d details, %v), want one task", details, err)
	}
}

func TestConversationMessageStoreDeleteMentions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:], now)
	store := repository.NewConversationMessageStore(db)
	message, _, err := store.Create(ctx, group.ID, ids[0], "@anna @oleg", newTestClientMessageID(t), "anna", "oleg")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	queue := repository.NewTaskQueueRepository(tx)
	task, err := queue.LockNextUserMention(ctx, now.Add(time.Hour))
	if err != nil || task == nil || task.ConversationMessageID != message.ID {
		t.Fatalf("lock mention = (%+v, %v)", task, err)
	}
	if err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	other, _, err := store.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), "anna")
	if err != nil {
		t.Fatal(err)
	}
	assertCounts := func(messageID int64, wantTasks, wantNotifications int) {
		t.Helper()
		var tasks, notifications int
		if err := db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1),
			(SELECT count(*) FROM notifications WHERE conversation_message_id = $1)`, messageID).
			Scan(&tasks, &notifications); err != nil || tasks != wantTasks || notifications != wantNotifications {
			t.Fatalf("message %d: tasks = %d, notifications = %d, err = %v; want %d, %d", messageID, tasks, notifications, err, wantTasks, wantNotifications)
		}
	}
	if userIDs, err := store.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeSelf, now); err != nil || len(userIDs) == 0 {
		t.Fatalf("delete for self = (%v, %v)", userIDs, err)
	}
	assertCounts(message.ID, 1, 1)
	if userIDs, err := store.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll, now); err != nil || len(userIDs) == 0 {
		t.Fatalf("delete for all = (%v, %v)", userIDs, err)
	}
	assertCounts(message.ID, 0, 0)
	assertCounts(other.ID, 1, 0)
	var tasks int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue`).Scan(&tasks); err != nil || tasks != 1 {
		t.Fatalf("remaining tasks = (%d, %v), want 1", tasks, err)
	}
}

func TestConversationMessageStoreDeleteMentionsDuringProcessing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], now)
	store := repository.NewConversationMessageStore(db)
	message, _, err := store.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), "anna")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	queue := repository.NewTaskQueueRepository(tx)
	task, err := queue.LockNextUserMention(ctx, now.Add(time.Hour))
	if err != nil || task == nil || task.ConversationMessageID != message.ID {
		t.Fatalf("lock mention = (%+v, %v)", task, err)
	}
	var pid int
	if err := tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	type result struct {
		userIDs []int64
		err     error
	}
	done := make(chan result, 1)
	go func() {
		userIDs, err := store.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll, now)
		done <- result{userIDs, err}
	}()
	waitForConversationLock(t, ctx, db, pid)
	if err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case deleted := <-done:
		if deleted.err != nil || len(deleted.userIDs) == 0 {
			t.Fatalf("delete for all = (%v, %v)", deleted.userIDs, deleted.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var tasks, notifications int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM task_queue),
		(SELECT count(*) FROM notifications WHERE conversation_message_id = $1)`, message.ID).
		Scan(&tasks, &notifications); err != nil || tasks != 0 || notifications != 0 {
		t.Fatalf("remaining tasks and notifications = (%d, %d, %v), want empty", tasks, notifications, err)
	}
}
