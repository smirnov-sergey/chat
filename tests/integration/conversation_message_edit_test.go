//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func TestConversationMessageStoreEdit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	editedAt := now.Add(time.Hour)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], now)
	repo := repository.NewConversationMessageRepository(db)
	store := repository.NewConversationMessageStore(db)
	create := func(conversationID, senderID int64, kind conversation.MessageKind) conversation.Message {
		t.Helper()
		message := conversation.Message{
			ConversationID: conversationID, SenderUserID: senderID, Kind: kind, Text: "Привет", CreatedAt: now,
		}
		if kind == conversation.MessageKindSent {
			clientID := newTestClientMessageID(t)
			message.ClientMessageID = &clientID
		}
		if err := repo.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		return message
	}
	directMessage := create(direct.ID, ids[0], conversation.MessageKindSent)
	personalMessage := create(personal.ID, ids[0], conversation.MessageKindSent)
	groupMessage := create(group.ID, ids[0], conversation.MessageKindSent)
	systemMessage := create(group.ID, ids[0], conversation.MessageKindJoinedByLink)
	formerMemberMessage := create(group.ID, ids[1], conversation.MessageKindSent)
	selfDeleted := create(direct.ID, ids[0], conversation.MessageKindSent)
	allDeleted := create(direct.ID, ids[0], conversation.MessageKindSent)
	if _, err := db.ExecContext(ctx, `DELETE FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`, group.ID, ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Delete(ctx, direct.ID, ids[0], selfDeleted.ID, conversation.MessageDeletionScopeSelf, editedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Delete(ctx, direct.ID, ids[0], allDeleted.ID, conversation.MessageDeletionScopeAll, editedAt); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name                              string
		conversationID, userID, messageID int64
	}{
		{"another author", direct.ID, ids[1], directMessage.ID},
		{"outside conversation", direct.ID, ids[2], directMessage.ID},
		{"message from another conversation", group.ID, ids[0], directMessage.ID},
		{"missing message", direct.ID, ids[0], -1},
		{"missing conversation", -1, ids[0], directMessage.ID},
		{"system message", group.ID, ids[0], systemMessage.ID},
		{"former group member", group.ID, ids[1], formerMemberMessage.ID},
		{"deleted for self", direct.ID, ids[0], selfDeleted.ID},
		{"deleted for all", direct.ID, ids[0], allDeleted.ID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, text := range []string{"Привет", "Изменённый текст", ""} {
				message, userIDs, err := store.Edit(ctx, tt.conversationID, tt.userID, tt.messageID, text, editedAt)
				if message != nil || userIDs != nil || !errors.Is(err, conversation.ErrNotFound) {
					t.Fatalf("edit = (%+v, %v, %v), want not found", message, userIDs, err)
				}
			}
		})
	}
	for _, tt := range []struct {
		name    string
		message conversation.Message
		userIDs []int64
	}{
		{"direct", directMessage, ids[:2]},
		{"personal", personalMessage, ids[:1]},
		{"group", groupMessage, []int64{ids[0], ids[2]}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := tt.message
			wantHash := sha256.Sum256([]byte(original.Text))
			message, userIDs, err := store.Edit(ctx, original.ConversationID, original.SenderUserID, original.ID, original.Text, editedAt)
			if err != nil || message == nil || message.EditedAt != nil || userIDs != nil {
				t.Fatalf("unchanged original = (%+v, %v, %v)", message, userIDs, err)
			}
			assertEdited := func(message *conversation.Message, text string, wantEditedAt time.Time) {
				t.Helper()
				if message == nil || message.ID != original.ID || message.ConversationID != original.ConversationID ||
					message.SenderUserID != original.SenderUserID || message.Kind != original.Kind || message.Text != text ||
					!message.CreatedAt.Equal(original.CreatedAt) || message.ClientMessageID == nil || *message.ClientMessageID != *original.ClientMessageID ||
					message.EditedAt == nil || !message.EditedAt.Equal(wantEditedAt) || !slices.Equal(message.OriginalTextHash, wantHash[:]) {
					t.Fatalf("unexpected edited message: %+v", message)
				}
			}
			const firstText = "  Исправленный текст\n"
			message, userIDs, err = store.Edit(ctx, original.ConversationID, original.SenderUserID, original.ID, firstText, editedAt)
			if err != nil || !slices.Equal(userIDs, tt.userIDs) {
				t.Fatalf("edit = (%+v, %v, %v), want users %v", message, userIDs, err, tt.userIDs)
			}
			assertEdited(message, firstText, editedAt)
			later := editedAt.Add(time.Minute)
			message, userIDs, err = store.Edit(ctx, original.ConversationID, original.SenderUserID, original.ID, firstText, later)
			if err != nil || userIDs != nil {
				t.Fatalf("repeated edit = (%+v, %v, %v), want no change", message, userIDs, err)
			}
			assertEdited(message, firstText, editedAt)
			const secondText = "Второе исправление"
			message, userIDs, err = store.Edit(ctx, original.ConversationID, original.SenderUserID, original.ID, secondText, later)
			if err != nil || !slices.Equal(userIDs, tt.userIDs) {
				t.Fatalf("second edit = (%+v, %v, %v)", message, userIDs, err)
			}
			assertEdited(message, secondText, later)
			if result, recipients, err := store.Edit(ctx, original.ConversationID, original.SenderUserID, original.ID, "", later.Add(time.Minute)); result != nil || recipients != nil || !errors.Is(err, conversation.ErrMessageTextRequired) {
				t.Fatalf("clear text-only message = (%+v, %v, %v), want text required", result, recipients, err)
			}
			stored, err := repo.FindByClientMessageID(ctx, original.ConversationID, original.SenderUserID, *original.ClientMessageID)
			if err != nil {
				t.Fatal(err)
			}
			assertEdited(stored, secondText, later)
			message, userIDs, err = store.Edit(ctx, original.ConversationID, original.SenderUserID, original.ID, "invalid\x00text", later.Add(time.Minute))
			if err == nil || message != nil || userIDs != nil {
				t.Fatalf("failed edit = (%+v, %v, %v), want update failure", message, userIDs, err)
			}
			stored, err = repo.FindByClientMessageID(ctx, original.ConversationID, original.SenderUserID, *original.ClientMessageID)
			if err != nil {
				t.Fatal(err)
			}
			assertEdited(stored, secondText, later)
		})
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if message, userIDs, err := store.Edit(canceled, direct.ID, ids[0], directMessage.ID, "Canceled", editedAt); message != nil || userIDs != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled edit = (%+v, %v, %v)", message, userIDs, err)
	}
}

func TestConversationMessageStoreEditAfterConcurrentDeletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)
	message, _, err := store.Create(ctx, direct.ID, ids[0], "Привет", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.QueryRowContext(ctx, `SELECT pg_backend_pid() FROM conversations WHERE id = $1 FOR NO KEY UPDATE`, direct.ID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE conversations_messages SET text = NULL, deleted_at = $1 WHERE id = $2`, now, message.ID); err != nil {
		t.Fatal(err)
	}
	type result struct {
		message *conversation.Message
		userIDs []int64
		err     error
	}
	done := make(chan result, 1)
	go func() {
		edited, userIDs, err := store.Edit(ctx, direct.ID, ids[0], message.ID, "Исправление", now.Add(time.Hour))
		done <- result{edited, userIDs, err}
	}()
	waitForConversationLock(t, ctx, db, pid)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.message != nil || got.userIDs != nil || !errors.Is(got.err, conversation.ErrNotFound) {
		t.Fatalf("edit after deletion = (%+v, %v, %v), want not found", got.message, got.userIDs, got.err)
	}
	var text *string
	var editedAt *time.Time
	if err := db.QueryRowContext(ctx, `SELECT text, edited_at FROM conversations_messages WHERE id = $1`, message.ID).Scan(&text, &editedAt); err != nil || text != nil || editedAt != nil {
		t.Fatalf("deleted message must remain unchanged: (%v, %v, %v)", text, editedAt, err)
	}
}
