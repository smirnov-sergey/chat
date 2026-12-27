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

func TestConversationMessageStorePreservesNewerReadMarker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)
	olderResult, err := store.Create(ctx, direct.ID, ids[0], "older message", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	older := olderResult.Message
	newerResult, err := store.Create(ctx, direct.ID, ids[0], "newer message", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	newer := newerResult.Message
	if userIDs, err := store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID); err != nil || !slices.Equal(userIDs, ids[:2]) {
		t.Fatalf("first advance = (%v, %v), want both participants", userIDs, err)
	}
	if userIDs, err := store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID); err != nil || userIDs != nil {
		t.Fatalf("repeated advance = (%v, %v), want (nil, nil)", userIDs, err)
	}
	if userIDs, err := store.AdvanceReadMarker(ctx, direct.ID, ids[2], newer.ID); userIDs != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("advance for nonmember = (%v, %v), want (nil, not found)", userIDs, err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.QueryRowContext(ctx, `
		UPDATE conversations_members SET last_read_message_id = $3
		WHERE conversation_id = $1 AND user_id = $2 RETURNING pg_backend_pid()`,
		direct.ID, ids[1], newer.ID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	type result struct {
		userIDs []int64
		err     error
	}
	done := make(chan result, 1)
	go func() {
		userIDs, err := store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID)
		done <- result{userIDs: userIDs, err: err}
	}()
	waitForConversationLock(t, ctx, db, pid)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.userIDs != nil || got.err != nil {
			t.Fatalf("delayed advance = (%v, %v), want (nil, nil)", got.userIDs, got.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var got int64
	if err := db.QueryRowContext(ctx, `
		SELECT last_read_message_id FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`,
		direct.ID, ids[1]).Scan(&got); err != nil || got != newer.ID {
		t.Fatalf("after concurrent requests, mark = (%d, %v), want %d", got, err, newer.ID)
	}
}

func TestConversationMessageStoreReadMarkerNotificationRecipients(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:], now)
	store := repository.NewConversationMessageStore(db)

	for _, tt := range []struct {
		name           string
		conversationID int64
		senderID       int64
		want           []int64
	}{
		{"direct conversation", direct.ID, ids[1], []int64{ids[0], ids[1]}},
		{"group conversation", group.ID, ids[1], ids[:]},
		{"personal conversation", personal.ID, ids[0], []int64{ids[0]}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			messageResult, err := store.Create(ctx, tt.conversationID, tt.senderID, "message", newTestClientMessageID(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			message := messageResult.Message
			userIDs, err := store.AdvanceReadMarker(ctx, tt.conversationID, ids[0], message.ID)
			if err != nil || !slices.Equal(userIDs, tt.want) {
				t.Fatalf("advance = (%v, %v), want recipients %v", userIDs, err, tt.want)
			}
			var marker int64
			if err := db.QueryRowContext(ctx, `SELECT last_read_message_id FROM conversations_members
				WHERE conversation_id = $1 AND user_id = $2`, tt.conversationID, ids[0]).Scan(&marker); err != nil || marker != message.ID {
				t.Fatalf("committed read marker = (%d, %v), want %d", marker, err, message.ID)
			}
			if userIDs, err := store.AdvanceReadMarker(ctx, tt.conversationID, ids[0], message.ID); err != nil || userIDs != nil {
				t.Fatalf("repeated advance = (%v, %v), want (nil, nil)", userIDs, err)
			}
		})
	}

	if _, err := repository.NewConversationGroupStore(db).RemoveMember(ctx, group.ID, ids[0], ids[2]); err != nil {
		t.Fatal(err)
	}
	olderResult, err := store.Create(ctx, group.ID, ids[0], "older message", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	older := olderResult.Message
	newerResult, err := store.Create(ctx, group.ID, ids[0], "newer message", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	newer := newerResult.Message
	if userIDs, err := store.AdvanceReadMarker(ctx, group.ID, ids[1], newer.ID); err != nil || !slices.Equal(userIDs, ids[:2]) {
		t.Fatalf("advance after removal = (%v, %v), want remaining participants %v", userIDs, err, ids[:2])
	}
	if userIDs, err := store.AdvanceReadMarker(ctx, group.ID, ids[1], older.ID); err != nil || userIDs != nil {
		t.Fatalf("stale group advance = (%v, %v), want (nil, nil)", userIDs, err)
	}
	if userIDs, err := store.AdvanceReadMarker(ctx, group.ID, ids[2], newer.ID); userIDs != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("advance by removed member = (%v, %v), want (nil, not found)", userIDs, err)
	}
}
