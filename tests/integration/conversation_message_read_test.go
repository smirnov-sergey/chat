//go:build integration

package integration_test

import (
	"context"
	"errors"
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
	older, _, err := store.Create(ctx, direct.ID, ids[0], "older message", newTestClientMessageID(t))
	if err != nil {
		t.Fatal(err)
	}
	newer, _, err := store.Create(ctx, direct.ID, ids[0], "newer message", newTestClientMessageID(t))
	if err != nil {
		t.Fatal(err)
	}
	if advanced, err := store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID); err != nil || !advanced {
		t.Fatalf("first advance = (%t, %v), want (true, nil)", advanced, err)
	}
	if advanced, err := store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID); err != nil || advanced {
		t.Fatalf("repeated advance = (%t, %v), want (false, nil)", advanced, err)
	}
	if advanced, err := store.AdvanceReadMarker(ctx, direct.ID, ids[2], newer.ID); advanced || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("advance for nonmember = (%t, %v), want (false, not found)", advanced, err)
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
		advanced bool
		err      error
	}
	done := make(chan result, 1)
	go func() {
		advanced, err := store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID)
		done <- result{advanced: advanced, err: err}
	}()
	waitForConversationLock(t, ctx, db, pid)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.advanced || got.err != nil {
			t.Fatalf("delayed advance = (%t, %v), want (false, nil)", got.advanced, got.err)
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
