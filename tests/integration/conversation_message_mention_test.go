//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/events"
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
