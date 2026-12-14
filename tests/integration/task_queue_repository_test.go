//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/model/taskqueue"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestTaskQueueRepositoryLockNextUserMention(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	group := createGroupWithMembers(t, ctx, db, "Семья", userIDs[0], userIDs[1:2], now)
	messages := repository.NewConversationMessageStore(db)
	addTask := func(availableAt time.Time, failedAt *time.Time, attempts int) taskqueue.UserMentionTask {
		t.Helper()
		message, _, err := messages.Create(ctx, group.ID, userIDs[0], "@anna")
		if err != nil {
			t.Fatal(err)
		}
		task := taskqueue.UserMentionTask{
			ConversationMessageID: message.ID,
			RecipientUserID:       userIDs[1],
			Attempts:              attempts,
		}
		if err := db.QueryRowContext(ctx, `
			INSERT INTO task_queue (kind, attempts, available_at, failed_at)
			VALUES ('notify_user_mention', $1, $2, $3) RETURNING id`,
			attempts, availableAt, failedAt).Scan(&task.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO task_queue_user_mentions (task_id, conversation_message_id, recipient_user_id)
			VALUES ($1, $2, $3)`, task.ID, task.ConversationMessageID, task.RecipientUserID); err != nil {
			t.Fatal(err)
		}
		return task
	}

	addTask(now.Add(time.Hour), nil, 0)
	addTask(now.Add(-2*time.Hour), &now, 6)
	firstAtNow := addTask(now, nil, 0)
	secondAtNow := addTask(now, nil, 0)
	oldest := addTask(now.Add(-time.Hour), nil, 2)

	begin := func() *sql.Tx {
		t.Helper()
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Rollback() })
		if _, err := tx.ExecContext(ctx, "SET LOCAL lock_timeout = '1s'"); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	assertNext := func(tx *sql.Tx, want taskqueue.UserMentionTask) {
		t.Helper()
		task, err := repository.NewTaskQueueRepository(tx).LockNextUserMention(ctx, now)
		if err != nil || task == nil || *task != want {
			t.Fatalf("locked task = (%+v, %v), want %+v", task, err, want)
		}
	}

	firstTx := begin()
	assertNext(firstTx, oldest)
	assertNext(begin(), firstAtNow)
	assertNext(begin(), secondAtNow)

	lastTx := begin()
	task, err := repository.NewTaskQueueRepository(lastTx).LockNextUserMention(ctx, now)
	if err != nil || task != nil {
		t.Fatalf("locked task = (%+v, %v), want none while all ready tasks are locked", task, err)
	}
	if err := firstTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertNext(lastTx, oldest)
}

func TestTaskQueueRepositoryEnqueueUserMentions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	ownerID, annaID, olegID := userIDs[0], userIDs[1], userIDs[2]
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, userIDs[1:], now)
	var outsiderID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO users (username, name, created_at, updated_at)
		VALUES ('boris', 'Борис', $1, $1) RETURNING id`, now).Scan(&outsiderID); err != nil {
		t.Fatal(err)
	}
	groups := repository.NewConversationGroupStore(db)
	if err := groups.CreateInvitations(ctx, group.ID, ownerID, []int64{outsiderID}, now); err != nil {
		t.Fatal(err)
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ownerID, annaID, now)
	if err != nil {
		t.Fatal(err)
	}

	store := repository.NewConversationMessageStore(db)
	createMessage := func(conversationID int64, text string) int64 {
		t.Helper()
		message, _, err := store.Create(ctx, conversationID, ownerID, text)
		if err != nil {
			t.Fatal(err)
		}
		return message.ID
	}
	groupMessageID := createMessage(group.ID, "@ivan @anna @anna @oleg @boris @unknown")
	otherGroupMessageID := createMessage(group.ID, "@ivan @boris @unknown")
	directMessageID := createMessage(direct.ID, "@anna")

	usernames := []string{"ivan", "anna", "anna", "oleg", "boris", "unknown"}
	for _, tt := range []struct {
		conversationID, messageID int64
		usernames                 []string
	}{
		{group.ID, otherGroupMessageID, nil},
		{group.ID, otherGroupMessageID, []string{"ivan", "boris", "unknown"}},
		{direct.ID, directMessageID, usernames},
		{group.ID, directMessageID, usernames},
		{group.ID, groupMessageID, []string{"anna"}},
		{group.ID, groupMessageID, usernames},
		{group.ID, groupMessageID, usernames},
	} {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := repository.NewTaskQueueRepository(tx).EnqueueUserMentions(ctx, tt.conversationID, tt.messageID, tt.usernames); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := db.QueryContext(ctx, `
		SELECT q.kind, m.conversation_message_id, m.recipient_user_id
		FROM task_queue q
		LEFT JOIN task_queue_user_mentions m ON m.task_id = q.id
		ORDER BY m.recipient_user_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var recipients []int64
	for rows.Next() {
		var kind string
		var messageID, recipientUserID int64
		if err := rows.Scan(&kind, &messageID, &recipientUserID); err != nil {
			t.Fatalf("read mention task and its details: %v", err)
		}
		if kind != "notify_user_mention" || messageID != groupMessageID {
			t.Fatalf("task kind = %q, message = %d, want notify_user_mention for %d", kind, messageID, groupMessageID)
		}
		recipients = append(recipients, recipientUserID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []int64{annaID, olegID}; !slices.Equal(recipients, want) {
		t.Fatalf("task recipients = %v, want %v", recipients, want)
	}

	var lastTaskID, lastIssuedID int64
	if err := db.QueryRowContext(ctx, `
		SELECT max(id), pg_sequence_last_value(pg_get_serial_sequence('task_queue', 'id')::regclass)
		FROM task_queue`).Scan(&lastTaskID, &lastIssuedID); err != nil {
		t.Fatal(err)
	}
	if lastIssuedID != lastTaskID {
		t.Fatalf("repeat enqueue issued task ID %d, want the ID sequence to stay at %d", lastIssuedID, lastTaskID)
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM notifications WHERE kind = 'user_mention'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("mention notifications = (%d, %v), want (0, nil)", count, err)
	}
}

func TestTaskQueueRepositoryEnqueueUserMentionsRollsBackOnFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", userIDs[0], userIDs[1:2], now)
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE task_queue_user_mentions
		ADD CONSTRAINT reject_mention_task CHECK (recipient_user_id < 0)`); err != nil {
		t.Fatal(err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	message := &conversation.Message{
		ConversationID: group.ID,
		SenderUserID:   userIDs[0],
		Text:           "@anna",
		CreatedAt:      now,
	}
	if err := repository.NewConversationMessageRepository(tx).Create(ctx, message); err != nil {
		t.Fatal(err)
	}
	err = repository.NewTaskQueueRepository(tx).EnqueueUserMentions(ctx, group.ID, message.ID, []string{"anna"})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "reject_mention_task" {
		t.Fatalf("enqueue error = %v, want reject_mention_task violation", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	var messages, tasks int
	if err := db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM conversations_messages WHERE id = $1),
		       (SELECT count(*) FROM task_queue)`, message.ID).Scan(&messages, &tasks); err != nil {
		t.Fatal(err)
	}
	if messages != 0 || tasks != 0 {
		t.Fatalf("after rollback = %d messages and %d tasks, want none", messages, tasks)
	}
}
