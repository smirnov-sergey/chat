//go:build integration

package integration_test

import (
	"context"
	"testing"
	"time"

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
	older, _, err := store.Create(ctx, direct.ID, ids[0], "older message")
	if err != nil {
		t.Fatal(err)
	}
	newer, _, err := store.Create(ctx, direct.ID, ids[0], "newer message")
	if err != nil {
		t.Fatal(err)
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
	done := make(chan error, 1)
	go func() {
		done <- store.AdvanceReadMarker(ctx, direct.ID, ids[1], older.ID)
	}()
	waitForConversationLock(t, ctx, db, pid)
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
	var got int64
	if err := db.QueryRowContext(ctx, `
		SELECT last_read_message_id FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`,
		direct.ID, ids[1]).Scan(&got); err != nil || got != newer.ID {
		t.Fatalf("after concurrent requests, mark = (%d, %v), want %d", got, err, newer.ID)
	}
}
