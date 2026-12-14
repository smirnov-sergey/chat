//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/notification"
	"chat/internal/repository"
	"chat/internal/service"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationMessageStoreCreatesMentionNotifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
	var subscriptions events.Subscriptions
	store := repository.NewConversationMessageStore(db)
	messages := service.NewConversationMessageService(nil, nil, store, &subscriptions)

	const text = "@Anna, привет! @ANNA, это тебе. @ivan @oleg"
	message, err := messages.Create(ctx, group.ID, ids[0], text)
	if err != nil {
		t.Fatal(err)
	}
	if message.Text != text {
		t.Fatalf("stored message = %q, want %q", message.Text, text)
	}
	assertConversationMessage(t, ctx, db, *message)

	notifications := repository.NewNotificationRepository(db)
	items, err := notifications.ListByRecipient(ctx, ids[1])
	if err != nil || len(items) != 1 || items[0].Kind != notification.KindUserMention ||
		items[0].ConversationID != group.ID || items[0].ReadAt != nil {
		t.Fatalf("recipient notifications = (%+v, %v), want one unread mention", items, err)
	}
	var messageID int64
	if err := db.QueryRowContext(ctx, "SELECT conversation_message_id FROM notifications WHERE id = $1", items[0].ID).
		Scan(&messageID); err != nil || messageID != message.ID {
		t.Fatalf("notification message = (%d, %v), want %d", messageID, err, message.ID)
	}
	for _, notRecipientID := range []int64{ids[0], ids[2]} {
		items, err := notifications.ListByRecipient(ctx, notRecipientID)
		if err != nil || len(items) != 0 {
			t.Fatalf("notifications for user %d = (%+v, %v), want empty", notRecipientID, items, err)
		}
	}
}

func TestConversationMessageStoreRollsBackWhenMentionNotificationFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE notifications
		ADD CONSTRAINT reject_mention_notification CHECK (kind <> 'user_mention')`); err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)

	message, userIDs, err := store.Create(ctx, group.ID, ids[0], "@anna, привет!", "anna")
	var pgErr *pgconn.PgError
	if message != nil || userIDs != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_mention_notification" {
		t.Fatalf("create message = (%+v, %v, %v), want the notification constraint violation", message, userIDs, err)
	}
	page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, nil)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("history after rollback = (%+v, %v), want empty", page, err)
	}
	items, err := repository.NewNotificationRepository(db).ListByRecipient(ctx, ids[1])
	if err != nil || len(items) != 0 {
		t.Fatalf("notifications after rollback = (%+v, %v), want empty", items, err)
	}
}
