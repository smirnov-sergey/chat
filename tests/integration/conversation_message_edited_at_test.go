//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func TestConversationMessageRepositoryEditedAt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)
	clientID := newTestClientMessageID(t)
	message := conversation.Message{
		ConversationID: direct.ID, SenderUserID: ids[0], ClientMessageID: &clientID,
		Text: "Привет", CreatedAt: now,
	}
	if err := repo.Create(ctx, &message); err != nil || message.EditedAt != nil {
		t.Fatalf("created message = (%+v, %v), want no edit timestamp", message, err)
	}

	editedAt := now.Add(time.Minute)
	var wantHash []byte
	for _, want := range []*time.Time{nil, &editedAt} {
		if want != nil {
			if _, err := repository.NewConversationMessageStore(db).Edit(ctx, direct.ID, ids[0], message.ID, "Привет ещё раз", *want); err != nil {
				t.Fatal(err)
			}
			hash := sha256.Sum256([]byte(message.Text))
			wantHash = hash[:]
		}
		assertMessage := func(t *testing.T, got *conversation.Message) {
			t.Helper()
			if got == nil || got.ID != message.ID || !got.CreatedAt.Equal(now) {
				t.Fatalf("unexpected message: %+v", got)
			}
			if (want == nil && got.EditedAt != nil) || (want != nil && (got.EditedAt == nil || !got.EditedAt.Equal(*want))) {
				t.Fatalf("edited_at = %v, want %v", got.EditedAt, want)
			}
			if !slices.Equal(got.OriginalTextHash, wantHash) {
				t.Fatalf("original text hash = %x, want %x", got.OriginalTextHash, wantHash)
			}
		}
		for _, tt := range []struct {
			name string
			load func() (*conversation.MessagePage, error)
		}{
			{"history", func() (*conversation.MessagePage, error) { return repo.List(ctx, direct.ID, ids[1], nil) }},
			{"after cursor", func() (*conversation.MessagePage, error) { return repo.ListAfter(ctx, direct.ID, ids[1], 0) }},
			{"search", func() (*conversation.MessagePage, error) {
				return repo.Search(ctx, direct.ID, ids[1], "Привет", nil)
			}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				page, err := tt.load()
				if err != nil || page == nil || len(page.Messages) != 1 {
					t.Fatalf("message page = (%+v, %v), want one message", page, err)
				}
				assertMessage(t, &page.Messages[0])
			})
		}
		got, err := repo.FindByClientMessageID(ctx, direct.ID, ids[0], clientID)
		if err != nil {
			t.Fatal(err)
		}
		assertMessage(t, got)
		items, err := listRepositoryConversations(ctx, repository.NewConversationRepository(db), ids[1])
		if err != nil || len(items) != 1 || items[0].ID != direct.ID {
			t.Fatalf("conversation list = (%+v, %v), want direct conversation", items, err)
		}
		assertMessage(t, items[0].LastMessage)
	}
}
