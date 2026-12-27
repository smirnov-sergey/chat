//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func waitForConversationLock(t *testing.T, ctx context.Context, db *sql.DB, blockerPID int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, blockerPID).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("operation did not wait for the conversation lock")
		case <-ticker.C:
		}
	}
}

func TestConversationMessageStoreCreate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)
	for _, tt := range []struct {
		conversationID, senderID int64
		userIDs                  []int64
	}{
		{direct.ID, ids[0], ids[:2]},
		{direct.ID, ids[1], ids[:2]},
		{personal.ID, ids[0], ids[:1]},
	} {
		before := time.Now().UTC().Truncate(time.Microsecond)
		message, userIDs, err := store.Create(ctx, tt.conversationID, tt.senderID, " Привет 👋\n ", newTestClientMessageID(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		if message.ConversationID != tt.conversationID || message.SenderUserID != tt.senderID || message.Text != " Привет 👋\n " || message.CreatedAt.Before(before) || message.CreatedAt.After(time.Now().UTC()) {
			t.Fatalf("unexpected message: %+v", message)
		}
		if !slices.Equal(userIDs, tt.userIDs) {
			t.Fatalf("conversation %d members = %v, want %v", tt.conversationID, userIDs, tt.userIDs)
		}
		assertConversationMessage(t, ctx, db, *message)
	}
	for _, pair := range [][2]int64{{direct.ID, ids[2]}, {personal.ID, ids[1]}, {9223372036854775807, ids[0]}, {0, ids[0]}, {direct.ID, 0}} {
		message, userIDs, err := store.Create(ctx, pair[0], pair[1], "denied", newTestClientMessageID(t), nil)
		if message != nil || userIDs != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("result = (%+v, %v, %v), want not found", message, userIDs, err)
		}
	}
	// Bypass service validation to force an INSERT failure after locking and access checking.
	message, userIDs, err := store.Create(ctx, direct.ID, ids[0], "invalid\x00text", newTestClientMessageID(t), nil)
	if message != nil || userIDs != nil || err == nil {
		t.Fatalf("result = (%+v, %v, %v), want insertion failure", message, userIDs, err)
	}
	canceledCtx, cancelRequest := context.WithCancel(ctx)
	cancelRequest()
	message, userIDs, err = store.Create(canceledCtx, direct.ID, ids[0], "canceled", newTestClientMessageID(t), nil)
	if message != nil || userIDs != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("result = (%+v, %v, %v), want canceled", message, userIDs, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("message count = %d, want 3", count)
	}
	message, _, err = store.Create(ctx, direct.ID, ids[0], "after rollback", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertConversationMessage(t, ctx, db, *message)
}

func TestConversationMessageStoreCreateIdempotently(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Team", ids[0], ids[1:2], time.Now().UTC())
	store := repository.NewConversationMessageStore(db)
	clientMessageID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	const text = "@ivan, привет!"

	type result struct {
		message *conversation.Message
		userIDs []int64
		err     error
	}
	start := make(chan struct{})
	done := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			message, userIDs, err := store.Create(ctx, group.ID, ids[1], text, clientMessageID, nil, "ivan")
			done <- result{message, userIDs, err}
		}()
	}
	close(start)
	var first *conversation.Message
	for range 2 {
		select {
		case got := <-done:
			if got.err != nil || got.message == nil || !slices.Equal(got.userIDs, ids[:2]) {
				t.Fatalf("create = (%+v, %v, %v), want a message and both members", got.message, got.userIDs, got.err)
			}
			if first == nil {
				first = got.message
			}
			if got.message.ID != first.ID || got.message.Text != text || !got.message.CreatedAt.Equal(first.CreatedAt) ||
				got.message.ClientMessageID == nil || *got.message.ClientMessageID != clientMessageID {
				t.Fatalf("unexpected result of concurrent retry: %+v", got.message)
			}
		case <-ctx.Done():
			t.Fatal("concurrent sends did not finish")
		}
	}
	assertConversationMessage(t, ctx, db, *first)

	var messages, tasks int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM conversations_messages WHERE conversation_id = $1 AND kind = 'sent'),
		(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $2)`, group.ID, first.ID).
		Scan(&messages, &tasks); err != nil || messages != 1 || tasks != 1 {
		t.Fatalf("after concurrent sends = (%d messages, %d tasks, %v), want one message and one task", messages, tasks, err)
	}

	// Consume the mention task so that a later retry cannot recreate it.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	queue := repository.NewTaskQueueRepository(tx)
	task, err := queue.LockNextUserMention(ctx, time.Now().UTC())
	if err != nil || task == nil || task.ConversationMessageID != first.ID {
		t.Fatalf("lock task = (%+v, %v), want mention for message %d", task, err, first.ID)
	}
	if _, err := queue.CompleteUserMention(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	repeated, userIDs, err := store.Create(ctx, group.ID, ids[1], text, clientMessageID, nil, "ivan")
	if err != nil || repeated == nil || repeated.ID != first.ID || repeated.Text != first.Text ||
		!repeated.CreatedAt.Equal(first.CreatedAt) || !slices.Equal(userIDs, ids[:2]) {
		t.Fatalf("retry = (%+v, %v, %v), want original message and members", repeated, userIDs, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1", first.ID).
		Scan(&tasks); err != nil || tasks != 0 {
		t.Fatalf("mention tasks after retry = (%d, %v), want zero", tasks, err)
	}
	conflict, userIDs, err := store.Create(ctx, group.ID, ids[1], "different text", clientMessageID, nil)
	if conflict != nil || userIDs != nil || !errors.Is(err, conversation.ErrClientMessageIDConflict) {
		t.Fatalf("conflicting retry = (%+v, %v, %v), want client ID conflict", conflict, userIDs, err)
	}

	newClientID := "49f9fa4b-7ca7-4448-86c1-3d481fab57a4"
	newMessage, _, err := store.Create(ctx, group.ID, ids[1], text, newClientID, nil, "ivan")
	if err != nil || newMessage == nil || newMessage.ID == first.ID {
		t.Fatalf("new send = (%+v, %v), want a different message", newMessage, err)
	}
	if _, err := repository.NewConversationGroupStore(db).RemoveMember(ctx, group.ID, ids[0], ids[1]); err != nil {
		t.Fatal(err)
	}
	denied, userIDs, err := store.Create(ctx, group.ID, ids[1], text, clientMessageID, nil, "ivan")
	if denied != nil || userIDs != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("retry after removal = (%+v, %v, %v), want not found", denied, userIDs, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_messages WHERE conversation_id = $1 AND kind = 'sent'`, group.ID).
		Scan(&messages); err != nil || messages != 2 {
		t.Fatalf("final message count = (%d, %v), want two", messages, err)
	}
}

func TestConversationMessageStoreRetryAfterEditing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], now)
	store := repository.NewConversationMessageStore(db)
	clientID := newTestClientMessageID(t)
	const originalText = "  @anna, Привет!\n"
	const firstEdit = "@anna, Исправление"
	const secondEdit = "@anna, Второе исправление"
	message, _, err := store.Create(ctx, group.ID, ids[0], originalText, clientID, nil, "anna")
	if err != nil {
		t.Fatal(err)
	}
	assertHash := func(want []byte) {
		t.Helper()
		var hash []byte
		if err := db.QueryRowContext(ctx, `SELECT original_text_hash FROM conversations_messages WHERE id = $1`, message.ID).Scan(&hash); err != nil || !slices.Equal(hash, want) {
			t.Fatalf("original text hash = (%x, %v), want %x", hash, err, want)
		}
	}
	assertHash(nil)
	if _, _, err := store.Edit(ctx, group.ID, ids[0], message.ID, originalText, now, "anna"); err != nil {
		t.Fatal(err)
	}
	assertHash(nil)

	hash := sha256.Sum256([]byte(originalText))
	for i, text := range []string{firstEdit, secondEdit} {
		editedAt := now.Add(time.Duration(i+1) * time.Minute).Truncate(time.Microsecond)
		if _, _, err := store.Edit(ctx, group.ID, ids[0], message.ID, text, editedAt, "anna"); err != nil {
			t.Fatal(err)
		}
		assertHash(hash[:])
		repeated, userIDs, err := store.Create(ctx, group.ID, ids[0], originalText, clientID, nil, "anna")
		if err != nil || repeated == nil || repeated.ID != message.ID || repeated.Text != text ||
			!repeated.CreatedAt.Equal(message.CreatedAt) || repeated.EditedAt == nil || !repeated.EditedAt.Equal(editedAt) ||
			repeated.ClientMessageID == nil || *repeated.ClientMessageID != clientID || !slices.Equal(userIDs, ids[:]) {
			t.Fatalf("retry after edit = (%+v, %v, %v), want current edited message", repeated, userIDs, err)
		}
		for _, conflictingText := range []string{text, firstEdit, "@anna, Привет!"} {
			conflict, userIDs, err := store.Create(ctx, group.ID, ids[0], conflictingText, clientID, nil, "anna")
			if conflict != nil || userIDs != nil || !errors.Is(err, conversation.ErrClientMessageIDConflict) {
				t.Fatalf("conflicting retry = (%+v, %v, %v), want conflict", conflict, userIDs, err)
			}
		}
	}
	var messages, tasks int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM conversations_messages WHERE conversation_id = $1 AND kind = 'sent'),
		(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $2)`, group.ID, message.ID).
		Scan(&messages, &tasks); err != nil || messages != 1 || tasks != 1 {
		t.Fatalf("after retries = (%d messages, %d tasks, %v), want one message and one task", messages, tasks, err)
	}
	newMessage, _, err := store.Create(ctx, group.ID, ids[0], secondEdit, newTestClientMessageID(t), nil, "anna")
	if err != nil || newMessage == nil || newMessage.ID == message.ID {
		t.Fatalf("new send = (%+v, %v), want another message", newMessage, err)
	}
	for _, scope := range []conversation.MessageDeletionScope{conversation.MessageDeletionScopeSelf, conversation.MessageDeletionScopeAll} {
		if _, err := store.Delete(ctx, group.ID, ids[0], message.ID, scope, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{originalText, secondEdit} {
			repeated, userIDs, err := store.Create(ctx, group.ID, ids[0], text, clientID, nil, "anna")
			if repeated != nil || userIDs != nil || !errors.Is(err, conversation.ErrMessageDeleted) {
				t.Fatalf("retry after %s deletion = (%+v, %v, %v), want deleted", scope, repeated, userIDs, err)
			}
		}
		if scope == conversation.MessageDeletionScopeSelf {
			assertHash(hash[:])
		} else {
			assertHash(nil)
		}
	}
}

func TestConversationMessageStoreRejectsRetryAfterDeletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], time.Now().UTC())
	store := repository.NewConversationMessageStore(db)
	repo := repository.NewConversationMessageRepository(db)
	for _, tt := range []struct {
		name  string
		scope conversation.MessageDeletionScope
	}{
		{"self", conversation.MessageDeletionScopeSelf},
		{"all", conversation.MessageDeletionScopeAll},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const text = "Привет @anna"
			clientID := newTestClientMessageID(t)
			message, _, err := store.Create(ctx, group.ID, ids[0], text, clientID, nil, "anna")
			if err != nil {
				t.Fatal(err)
			}
			if deletion, err := store.Delete(ctx, group.ID, ids[0], message.ID, tt.scope, time.Now().UTC()); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
				t.Fatalf("delete = (%v, %v)", deletion, err)
			}
			var tasksBeforeRetry int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).
				Scan(&tasksBeforeRetry); err != nil {
				t.Fatal(err)
			}
			if found, err := repo.FindByClientMessageID(ctx, group.ID, ids[0], clientID); found != nil || !errors.Is(err, conversation.ErrMessageDeleted) {
				t.Fatalf("lookup = (%+v, %v), want deleted message error", found, err)
			}
			for _, retryText := range []string{text, "Другой текст"} {
				repeated, recipients, err := store.Create(ctx, group.ID, ids[0], retryText, clientID, nil, "anna")
				if repeated != nil || recipients != nil || !errors.Is(err, conversation.ErrMessageDeleted) {
					t.Fatalf("retry = (%+v, %v, %v), want deleted message error", repeated, recipients, err)
				}
			}
			var messageCount, taskCount int
			if err := db.QueryRowContext(ctx, `SELECT
				(SELECT count(*) FROM conversations_messages WHERE conversation_id = $1 AND sender_user_id = $2 AND client_message_id = $3),
				(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $4)`,
				group.ID, ids[0], clientID, message.ID).Scan(&messageCount, &taskCount); err != nil || messageCount != 1 || taskCount != tasksBeforeRetry {
				t.Fatalf("after retries = (%d messages, %d tasks, %v), want one message and %d tasks", messageCount, taskCount, err, tasksBeforeRetry)
			}
			newMessage, _, err := store.Create(ctx, group.ID, ids[0], text, newTestClientMessageID(t), nil)
			if err != nil || newMessage == nil || newMessage.ID == message.ID {
				t.Fatalf("new send = (%+v, %v), want new message", newMessage, err)
			}
		})
	}
}

func TestConversationMessageStoreSerializesWrites(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationMessageStore(db)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var id int64
	var pid int
	if err := tx.QueryRowContext(ctx, "SELECT id, pg_backend_pid() FROM conversations WHERE id = $1 FOR NO KEY UPDATE", direct.ID).Scan(&id, &pid); err != nil {
		t.Fatal(err)
	}
	firstClientID := newTestClientMessageID(t)
	first := conversation.Message{ConversationID: direct.ID, SenderUserID: ids[0], Text: "first", CreatedAt: time.Now().UTC(), ClientMessageID: &firstClientID}
	if err := repository.NewConversationMessageRepository(tx).Create(ctx, &first); err != nil {
		t.Fatal(err)
	}
	type result struct {
		message *conversation.Message
		err     error
	}
	done := make(chan result, 1)
	secondClientID := newTestClientMessageID(t)
	go func() {
		message, _, err := store.Create(ctx, direct.ID, ids[1], "second", secondClientID, nil)
		done <- result{message, err}
	}()
	waitForConversationLock(t, ctx, db, pid)
	// Ordinary reads and a different conversation must complete while this lock is held.
	probeCtx, cancelProbe := context.WithTimeout(ctx, 3*time.Second)
	defer cancelProbe()
	page, err := repository.NewConversationMessageRepository(db).List(probeCtx, direct.ID, ids[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 0 {
		t.Fatal("uncommitted messages must not be visible")
	}
	other, _, err := store.Create(probeCtx, personal.ID, ids[0], "independent", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	assertConversationMessage(t, ctx, db, *other)
	select {
	case got := <-done:
		t.Fatalf("writer finished before lock release: %+v", got)
	default:
	}
	releasedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		if got.message.ID <= other.ID || got.message.ID <= first.ID || got.message.CreatedAt.Before(releasedAt) {
			t.Fatalf("ID and timestamp must be assigned after waiting: %+v", got.message)
		}
		assertConversationMessage(t, ctx, db, *got.message)
		page, err = repository.NewConversationMessageRepository(db).List(ctx, direct.ID, ids[0], nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) != 2 || page.Messages[0].ID != got.message.ID || page.Messages[1].ID != first.ID {
			t.Fatal("history must contain both committed messages in descending order")
		}
	case <-ctx.Done():
		t.Fatal("writer did not finish after lock release")
	}
}

func TestConversationMessageStoreChecksAccessAfterWaiting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var id int64
	var pid int
	if err := tx.QueryRowContext(ctx, "SELECT id, pg_backend_pid() FROM conversations WHERE id = $1 FOR NO KEY UPDATE", direct.ID).Scan(&id, &pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM conversations_members WHERE conversation_id = $1 AND user_id = $2", direct.ID, ids[1]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	clientMessageID := newTestClientMessageID(t)
	go func() {
		message, userIDs, err := repository.NewConversationMessageStore(db).Create(ctx, direct.ID, ids[1], "revoked", clientMessageID, nil)
		if message != nil || userIDs != nil {
			done <- errors.New("failed creation returned a message or members")
			return
		}
		done <- err
	}()
	waitForConversationLock(t, ctx, db, pid)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("error = %v, want not found after access revocation", err)
		}
	case <-ctx.Done():
		t.Fatal("writer did not finish")
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("revoked participant must not write messages")
	}
}
