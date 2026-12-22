//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationsMessagePersonalDeletionMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, userIDs[0], userIDs[1], now)
	if err != nil {
		t.Fatal(err)
	}
	var messageIDs [2]int64
	for i := range messageIDs {
		if err := db.QueryRowContext(ctx, `
			INSERT INTO conversations_messages (conversation_id, sender_user_id, text, created_at, client_message_id)
			VALUES ($1, $2, 'Привет', $3, gen_random_uuid()) RETURNING id`, direct.ID, userIDs[0], now).
			Scan(&messageIDs[i]); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages_deletions").Scan(&count); err != nil || count != 0 {
		t.Fatalf("initial personal deletion count = (%d, %v), want 0", count, err)
	}

	const insertDeletion = `INSERT INTO conversations_messages_deletions (conversation_message_id, user_id, deleted_at) VALUES ($1, $2, $3)`
	deletedAt := now.Add(time.Hour)
	for _, pair := range [][2]int64{
		{messageIDs[0], userIDs[0]},
		{messageIDs[0], userIDs[1]},
		{messageIDs[1], userIDs[0]},
	} {
		if _, err := db.ExecContext(ctx, insertDeletion, pair[0], pair[1], deletedAt); err != nil {
			t.Fatal(err)
		}
		var storedDeletedAt time.Time
		if err := db.QueryRowContext(ctx, `SELECT deleted_at FROM conversations_messages_deletions
			WHERE conversation_message_id = $1 AND user_id = $2`, pair[0], pair[1]).Scan(&storedDeletedAt); err != nil || !storedDeletedAt.Equal(deletedAt) {
			t.Fatalf("personal deletion date = (%v, %v), want %v", storedDeletedAt, err, deletedAt)
		}
	}

	for _, tt := range []struct {
		name       string
		messageID  any
		userID     any
		deletedAt  any
		code       string
		constraint string
	}{
		{"duplicate message and user", messageIDs[0], userIDs[0], deletedAt, "23505", "conversations_messages_deletions_pkey"},
		{"unknown message", int64(-1), userIDs[0], deletedAt, "23503", "conversations_messages_deletions_conversation_message_id_fkey"},
		{"unknown user", messageIDs[0], int64(-1), deletedAt, "23503", "conversations_messages_deletions_user_id_fkey"},
		{"missing message ID", nil, userIDs[0], deletedAt, "23502", ""},
		{"missing user ID", messageIDs[0], nil, deletedAt, "23502", ""},
		{"missing deletion date", messageIDs[1], userIDs[1], nil, "23502", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, insertDeletion, tt.messageID, tt.userID, tt.deletedAt)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code ||
				(tt.constraint != "" && pgErr.ConstraintName != tt.constraint) {
				t.Fatalf("insert error = %v, want PostgreSQL code %s, constraint %q", err, tt.code, tt.constraint)
			}
		})
	}

	for _, messageID := range messageIDs {
		var text string
		var globalDeletedAt *time.Time
		if err := db.QueryRowContext(ctx, `SELECT text, deleted_at FROM conversations_messages WHERE id = $1`, messageID).
			Scan(&text, &globalDeletedAt); err != nil || text != "Привет" || globalDeletedAt != nil {
			t.Fatalf("personal deletion must preserve message %d: %v", messageID, err)
		}
	}
}
