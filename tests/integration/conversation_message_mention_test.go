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
	messages := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil)

	const text = "@Anna, привет! @ANNA, это тебе. @ivan @oleg"
	clientMessageID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	message, err := messages.Create(ctx, group.ID, ids[0], text, clientMessageID, nil)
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
	created, err := store.Create(ctx, group.ID, ids[0], "@anna, привет!", clientMessageID, nil, "anna")
	var pgErr *pgconn.PgError
	if created != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_mention_task" {
		t.Fatalf("create message = (%+v, %v), want the queue constraint violation", created, err)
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
	created, err = store.Create(ctx, group.ID, ids[0], "@anna, привет!", clientMessageID, nil, "anna")
	if err != nil || created == nil || created.Message == nil || created.Message.ClientMessageID == nil || *created.Message.ClientMessageID != clientMessageID {
		t.Fatalf("retry after rollback = (%+v, %v), want a new message", created, err)
	}
	message := created.Message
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
	messageResult, err := store.Create(ctx, group.ID, ids[0], "@anna @oleg", newTestClientMessageID(t), nil, "anna", "oleg")
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message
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
	if _, err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	otherResult, err := store.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), nil, "anna")
	if err != nil {
		t.Fatal(err)
	}
	other := otherResult.Message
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
	if deletion, err := store.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeSelf, now); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
		t.Fatalf("delete for self = (%v, %v)", deletion, err)
	}
	assertCounts(message.ID, 1, 1)
	if deletion, err := store.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll, now); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
		t.Fatalf("delete for all = (%v, %v)", deletion, err)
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
	messageResult, err := store.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), nil, "anna")
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message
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
		deletion *conversation.MessageDeletionResult
		err      error
	}
	done := make(chan result, 1)
	go func() {
		deletion, err := store.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll, now)
		done <- result{deletion, err}
	}()
	waitForConversationLock(t, ctx, db, pid)
	if _, err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case deleted := <-done:
		if deleted.err != nil || deleted.deletion == nil || deleted.deletion.StorageKey != nil || len(deleted.deletion.UserIDs) == 0 {
			t.Fatalf("delete for all = (%v, %v)", deleted.deletion, deleted.err)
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

func TestConversationMessageStoreEditMentions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC().Truncate(time.Microsecond)
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], now)
	store := repository.NewConversationMessageStore(db)
	messageResult, err := store.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), nil, "anna")
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	queue := repository.NewTaskQueueRepository(tx)
	task, err := queue.LockNextUserMention(ctx, now.Add(time.Hour))
	if err != nil || task == nil || task.RecipientUserID != ids[1] || task.ConversationMessageID != message.ID {
		t.Fatalf("lock mention = (%+v, %v), want Anna's task", task, err)
	}
	if _, err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var notificationID int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM notifications WHERE conversation_message_id = $1 AND recipient_user_id = $2`, message.ID, ids[1]).Scan(&notificationID); err != nil {
		t.Fatal(err)
	}
	readAt := now.Add(time.Minute)
	if err := repository.NewNotificationRepository(db).MarkRead(ctx, ids[1], notificationID, readAt); err != nil {
		t.Fatal(err)
	}

	edit := func(text string, usernames ...string) {
		t.Helper()
		if _, err := store.Edit(ctx, group.ID, ids[0], message.ID, text, now.Add(time.Hour), usernames...); err != nil {
			t.Fatal(err)
		}
	}
	assertCounts := func(wantTasks, wantNotifications int) {
		t.Helper()
		var tasks, notifications int
		if err := db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1),
			(SELECT count(*) FROM notifications WHERE conversation_message_id = $1)`, message.ID).
			Scan(&tasks, &notifications); err != nil || tasks != wantTasks || notifications != wantNotifications {
			t.Fatalf("message mentions = (%d tasks, %d notifications, %v), want (%d, %d)", tasks, notifications, err, wantTasks, wantNotifications)
		}
	}
	assertNotification := func() {
		t.Helper()
		var id int64
		var storedReadAt, createdAt time.Time
		if err := db.QueryRowContext(ctx, `SELECT id, read_at, created_at FROM notifications
			WHERE conversation_message_id = $1 AND recipient_user_id = $2`, message.ID, ids[1]).Scan(&id, &storedReadAt, &createdAt); err != nil ||
			id != notificationID || !storedReadAt.Equal(readAt) || !createdAt.Equal(message.CreatedAt) {
			t.Fatalf("retained notification must preserve ID, read state and date: %v", err)
		}
	}
	edit("@anna @oleg @ivan @unknown", "anna", "oleg", "ivan", "unknown")
	assertCounts(1, 1)
	assertNotification()
	var taskID int64
	if err := db.QueryRowContext(ctx, `SELECT task_id FROM task_queue_user_mentions
		WHERE conversation_message_id = $1 AND recipient_user_id = $2`, message.ID, ids[2]).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	retryAt := now.Add(2 * time.Hour)
	if _, err := db.ExecContext(ctx, `UPDATE task_queue SET attempts = 2, available_at = $1, last_error = 'temporary failure' WHERE id = $2`, retryAt, taskID); err != nil {
		t.Fatal(err)
	}
	assertPendingTask := func() {
		t.Helper()
		var id int64
		var attempts int
		var availableAt time.Time
		var lastError string
		if err := db.QueryRowContext(ctx, `SELECT q.id, q.attempts, q.available_at, q.last_error
			FROM task_queue q JOIN task_queue_user_mentions m ON m.task_id = q.id
			WHERE m.conversation_message_id = $1 AND m.recipient_user_id = $2`, message.ID, ids[2]).Scan(&id, &attempts, &availableAt, &lastError); err != nil ||
			id != taskID || attempts != 2 || !availableAt.Equal(retryAt) || lastError != "temporary failure" {
			t.Fatalf("retained task must preserve ID and retry state: %v", err)
		}
	}
	edit("@anna @oleg, привет!", "anna", "oleg")
	assertCounts(1, 1)
	assertNotification()
	assertPendingTask()
	edit("@oleg", "oleg")
	assertCounts(1, 0)
	assertPendingTask()
	if _, err := db.ExecContext(ctx, `DELETE FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`, group.ID, ids[2]); err != nil {
		t.Fatal(err)
	}
	edit("@oleg, сообщение изменено", "oleg")
	assertCounts(1, 0)
	assertPendingTask()
	edit("Без упоминаний")
	assertCounts(0, 0)
	edit("@oleg @anna", "oleg", "anna")
	assertCounts(1, 0)
	var newRecipientID int64
	if err := db.QueryRowContext(ctx, `SELECT recipient_user_id FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).Scan(&newRecipientID); err != nil || newRecipientID != ids[1] {
		t.Fatalf("new mention recipient = (%d, %v), want current member Anna", newRecipientID, err)
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	for _, conversationID := range []int64{direct.ID, personal.ID} {
		otherResult, err := store.Create(ctx, conversationID, ids[0], "Привет", newTestClientMessageID(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		other := otherResult.Message
		if _, err := store.Edit(ctx, conversationID, ids[0], other.ID, "@anna", now.Add(time.Hour), "anna"); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1`, other.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("non-group edit created mention tasks = (%d, %v), want zero", count, err)
		}
	}
}

func TestConversationMessageStoreEditMentionsRollsBackOnFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], now)
	store := repository.NewConversationMessageStore(db)
	clientID := newTestClientMessageID(t)
	messageResult, err := store.Create(ctx, group.ID, ids[0], "@anna", clientID, nil, "anna")
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message
	var taskID int64
	if err := db.QueryRowContext(ctx, `SELECT task_id FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE task_queue_user_mentions ADD CONSTRAINT reject_new_mention CHECK (recipient_user_id < 0) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	edited, err := store.Edit(ctx, group.ID, ids[0], message.ID, "@oleg", now.Add(time.Minute), "oleg")
	var pgErr *pgconn.PgError
	if edited != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_new_mention" {
		t.Fatalf("edit = (%+v, %v), want mention constraint violation", edited, err)
	}
	stored, err := repository.NewConversationMessageRepository(db).FindByClientMessageID(ctx, group.ID, ids[0], clientID)
	if err != nil || stored == nil || stored.Text != message.Text || stored.EditedAt != nil || stored.OriginalTextHash != nil {
		t.Fatalf("message after rollback = (%+v, %v), want original", stored, err)
	}
	var storedTaskID, recipientID int64
	var count int
	if err := db.QueryRowContext(ctx, `SELECT task_id, recipient_user_id, (SELECT count(*) FROM task_queue)
		FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).Scan(&storedTaskID, &recipientID, &count); err != nil ||
		storedTaskID != taskID || recipientID != ids[1] || count != 1 {
		t.Fatalf("queue after rollback = (%d, %d, %d, %v), want original task", storedTaskID, recipientID, count, err)
	}
}

func TestConversationMessageStoreEditMentionsDuringProcessing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:2], now)
	store := repository.NewConversationMessageStore(db)
	messageResult, err := store.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), nil, "anna")
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message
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
	done := make(chan error, 1)
	go func() {
		_, err := store.Edit(ctx, group.ID, ids[0], message.ID, "Без упоминания", now.Add(time.Minute))
		done <- err
	}()
	waitForConversationLock(t, ctx, db, pid)
	if _, err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var tasks, notifications int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM task_queue),
		(SELECT count(*) FROM notifications WHERE conversation_message_id = $1)`, message.ID).
		Scan(&tasks, &notifications); err != nil || tasks != 0 || notifications != 0 {
		t.Fatalf("removed mention = (%d tasks, %d notifications, %v), want empty", tasks, notifications, err)
	}
}
