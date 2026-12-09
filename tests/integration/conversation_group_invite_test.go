//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func TestConversationGroupStoreSetInviteTokenHash(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Now().UTC()
	group, err := store.Create(ctx, "Семья", ids[0], ids[:2], now)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	assertHash := func(t *testing.T, want []byte) {
		t.Helper()
		var got []byte
		err := db.QueryRowContext(ctx, "SELECT invite_token_hash FROM conversations_group WHERE conversation_id = $1", group.ID).Scan(&got)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("unexpected stored invite hash, error = %v", err)
		}
	}

	initialHash := sha256.Sum256([]byte("initial invite"))
	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], initialHash[:]); err != nil {
		t.Fatal(err)
	}
	assertHash(t, initialHash[:])

	nextHash := sha256.Sum256([]byte("replacement invite"))
	for _, tt := range []struct {
		name             string
		groupID, actorID int64
		want             error
	}{
		{"member", group.ID, ids[1], conversation.ErrOwnerRequired},
		{"outsider", group.ID, ids[2], conversation.ErrNotFound},
		{"direct conversation", direct.ID, ids[0], conversation.ErrNotFound},
		{"missing group", -1, ids[0], conversation.ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, hash := range [][]byte{nextHash[:], nil} {
				if err := store.SetInviteTokenHash(ctx, tt.groupID, tt.actorID, hash); !errors.Is(err, tt.want) {
					t.Fatalf("set invite hash error = %v, want %v", err, tt.want)
				}
				assertHash(t, initialHash[:])
			}
		})
	}

	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], nextHash[:]); err != nil {
		t.Fatal(err)
	}
	assertHash(t, nextHash[:])
	for range 2 {
		if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], nil); err != nil {
			t.Fatal(err)
		}
		assertHash(t, nil)
	}
}
