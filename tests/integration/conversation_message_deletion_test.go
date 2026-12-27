//go:build integration

package integration_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func TestConversationMessageRepositoryDeletedVisibility(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], now)
	repo := repository.NewConversationMessageRepository(db)
	store := repository.NewConversationMessageStore(db)
	var messageIDs []int64
	for i := 0; i < 53; i++ {
		clientID := newTestClientMessageID(t)
		message := conversation.Message{ConversationID: group.ID, SenderUserID: ids[0], Text: "Привет", CreatedAt: now, ClientMessageID: &clientID}
		if err := repo.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		messageIDs = append(messageIDs, message.ID)
	}
	if deletion, err := store.Delete(ctx, group.ID, ids[0], messageIDs[51], conversation.MessageDeletionScopeSelf, now); err != nil || deletion == nil || deletion.StorageKey != nil || !slices.Equal(deletion.UserIDs, ids[:1]) {
		t.Fatalf("personal deletion = (%v, %v)", deletion, err)
	}
	if deletion, err := store.Delete(ctx, group.ID, ids[0], messageIDs[52], conversation.MessageDeletionScopeAll, now); err != nil || deletion == nil || deletion.StorageKey != nil || !slices.Equal(deletion.UserIDs, ids[:]) {
		t.Fatalf("global deletion = (%v, %v)", deletion, err)
	}
	for _, tt := range []struct {
		userID int64
		want   []int64
	}{
		{ids[0], messageIDs[:51]},
		{ids[1], messageIDs[:52]},
	} {
		assertPages := func(load func(*int64) (*conversation.MessagePage, error), want []int64) {
			t.Helper()
			var cursor *int64
			var got []int64
			for pageNumber := 0; pageNumber < 2; pageNumber++ {
				page, err := load(cursor)
				if err != nil {
					t.Fatal(err)
				}
				for _, message := range page.Messages {
					got = append(got, message.ID)
				}
				if pageNumber == 0 && (len(page.Messages) != 50 || page.NextCursor == nil) {
					t.Fatalf("expected full first page and cursor, got %+v", page)
				}
				cursor = page.NextCursor
			}
			if cursor != nil || !slices.Equal(got, want) {
				t.Fatalf("visible messages = %v, want %v", got, want)
			}
		}
		descending := slices.Clone(tt.want)
		slices.Reverse(descending)
		assertPages(func(cursor *int64) (*conversation.MessagePage, error) {
			return repo.List(ctx, group.ID, tt.userID, cursor)
		}, descending)
		assertPages(func(cursor *int64) (*conversation.MessagePage, error) {
			return repo.Search(ctx, group.ID, tt.userID, "Привет", cursor)
		}, descending)
		assertPages(func(cursor *int64) (*conversation.MessagePage, error) {
			var afterID int64
			if cursor != nil {
				afterID = *cursor
			}
			return repo.ListAfter(ctx, group.ID, tt.userID, afterID)
		}, tt.want)
	}
	for _, messageID := range messageIDs[51:] {
		if _, err := repo.ListGroupMessageReaders(ctx, group.ID, ids[0], messageID); !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("readers for deleted message = %v, want not found", err)
		}
	}
}

func TestConversationMessageRepositoryDeletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	deletedAt := now.Add(time.Hour)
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

	message := create(direct.ID, ids[0], conversation.MessageKindSent)
	personalMessage := create(personal.ID, ids[0], conversation.MessageKindSent)
	groupMessage := create(group.ID, ids[0], conversation.MessageKindSent)
	systemMessage := create(group.ID, ids[0], conversation.MessageKindJoinedByLink)
	formerMemberMessage := create(group.ID, ids[1], conversation.MessageKindSent)
	if _, err := db.ExecContext(ctx, `DELETE FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`,
		group.ID, ids[1]); err != nil {
		t.Fatal(err)
	}

	for _, operation := range []struct {
		name  string
		scope conversation.MessageDeletionScope
	}{
		{"self", conversation.MessageDeletionScopeSelf},
		{"all", conversation.MessageDeletionScopeAll},
	} {
		for _, tt := range []struct {
			name                              string
			conversationID, userID, messageID int64
		}{
			{"another author", direct.ID, ids[1], message.ID},
			{"outside conversation", direct.ID, ids[2], message.ID},
			{"message from another conversation", group.ID, ids[0], message.ID},
			{"missing message", direct.ID, ids[0], -1},
			{"missing conversation", -1, ids[0], message.ID},
			{"system message", group.ID, ids[0], systemMessage.ID},
			{"former group member", group.ID, ids[1], formerMemberMessage.ID},
		} {
			t.Run(operation.name+"/"+tt.name, func(t *testing.T) {
				deletion, err := store.Delete(ctx, tt.conversationID, tt.userID, tt.messageID, operation.scope, deletedAt)
				if !errors.Is(err, conversation.ErrNotFound) || deletion != nil {
					t.Fatalf("delete = (%v, %v), want not found", deletion, err)
				}
			})
		}
	}
	if deletion, err := store.Delete(ctx, personal.ID, ids[0], personalMessage.ID, conversation.MessageDeletionScopeSelf, deletedAt); !errors.Is(err, conversation.ErrInvalidMessageDeletionScope) || deletion != nil {
		t.Fatalf("delete saved message for self = (%v, %v), want invalid scope", deletion, err)
	}
	if deletion, err := store.Delete(ctx, direct.ID, ids[0], message.ID, "invalid", deletedAt); !errors.Is(err, conversation.ErrInvalidMessageDeletionScope) || deletion != nil {
		t.Fatalf("delete with invalid scope = (%v, %v), want invalid scope", deletion, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages_deletions").Scan(&count); err != nil || count != 0 {
		t.Fatalf("personal deletions count = (%d, %v), want 0", count, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages WHERE deleted_at IS NOT NULL").Scan(&count); err != nil || count != 0 {
		t.Fatalf("globally deleted messages count = (%d, %v), want 0", count, err)
	}

	if deletion, err := store.Delete(ctx, direct.ID, ids[0], message.ID, conversation.MessageDeletionScopeSelf, deletedAt); err != nil || deletion == nil || deletion.StorageKey != nil || !slices.Equal(deletion.UserIDs, ids[:1]) {
		t.Fatalf("delete for self = (%v, %v), want successful deletion", deletion, err)
	}
	if deletion, err := store.Delete(ctx, direct.ID, ids[0], message.ID, conversation.MessageDeletionScopeSelf, deletedAt.Add(time.Hour)); err != nil || deletion != nil {
		t.Fatalf("repeated delete for self = (%v, %v), want no changes", deletion, err)
	}
	var storedDeletedAt time.Time
	if err := db.QueryRowContext(ctx, `SELECT deleted_at FROM conversations_messages_deletions
		WHERE conversation_message_id = $1 AND user_id = $2`, message.ID, ids[0]).Scan(&storedDeletedAt); err != nil || !storedDeletedAt.Equal(deletedAt) {
		t.Fatalf("personal deletion date = (%v, %v), want %v", storedDeletedAt, err, deletedAt)
	}
	var text string
	var globalDeletedAt *time.Time
	if err := db.QueryRowContext(ctx, "SELECT text, deleted_at FROM conversations_messages WHERE id = $1", message.ID).
		Scan(&text, &globalDeletedAt); err != nil || text != message.Text || globalDeletedAt != nil {
		t.Fatalf("self deletion must preserve the message text: %v", err)
	}

	for _, tt := range []struct {
		target  conversation.Message
		userIDs []int64
	}{
		{message, ids[:2]},
		{groupMessage, []int64{ids[0], ids[2]}},
		{personalMessage, ids[:1]},
	} {
		target := tt.target
		if deletion, err := store.Delete(ctx, target.ConversationID, ids[0], target.ID, conversation.MessageDeletionScopeAll, deletedAt); err != nil || deletion == nil || deletion.StorageKey != nil || !slices.Equal(deletion.UserIDs, tt.userIDs) {
			t.Fatalf("delete for all = (%v, %v), want (%v, nil)", deletion, err, tt.userIDs)
		}
		if deletion, err := store.Delete(ctx, target.ConversationID, ids[0], target.ID, conversation.MessageDeletionScopeAll, deletedAt.Add(time.Hour)); err != nil || deletion != nil {
			t.Fatalf("repeated delete for all = (%v, %v), want no changes", deletion, err)
		}
		var wantSelfError error
		if target.ConversationID == personal.ID {
			wantSelfError = conversation.ErrInvalidMessageDeletionScope
		}
		if deletion, err := store.Delete(ctx, target.ConversationID, ids[0], target.ID, conversation.MessageDeletionScopeSelf, deletedAt.Add(time.Hour)); !errors.Is(err, wantSelfError) || deletion != nil {
			t.Fatalf("delete for self after global deletion = (%v, %v), want nil, %v", deletion, err, wantSelfError)
		}
		var storedText *string
		var storedClientID string
		var createdAt, storedGlobalDeletedAt time.Time
		if err := db.QueryRowContext(ctx, `SELECT text, client_message_id::text, created_at, deleted_at
			FROM conversations_messages WHERE id = $1`, target.ID).
			Scan(&storedText, &storedClientID, &createdAt, &storedGlobalDeletedAt); err != nil ||
			storedText != nil || storedClientID != *target.ClientMessageID || !createdAt.Equal(target.CreatedAt) || !storedGlobalDeletedAt.Equal(deletedAt) {
			t.Fatalf("global deletion must clear text and preserve message metadata: %v", err)
		}
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages_deletions").Scan(&count); err != nil || count != 1 {
		t.Fatalf("personal deletions count = (%d, %v), want 1", count, err)
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if deletion, err := store.Delete(canceled, group.ID, ids[0], systemMessage.ID, conversation.MessageDeletionScopeAll, deletedAt); deletion != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled global deletion = (%v, %v)", deletion, err)
	}
	if deletion, err := store.Delete(canceled, group.ID, ids[0], systemMessage.ID, conversation.MessageDeletionScopeSelf, deletedAt); deletion != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled personal deletion = (%v, %v)", deletion, err)
	}
}
