//go:build integration

package integration_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
	"time"

	"chat/internal/migrate"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationsMessageDeletionMigration(t *testing.T) {
	const migrationName = "00022_add_conversation_message_deletion.sql"
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db := integrationDB(t)
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve migration directory")
	}
	files := os.DirFS(filepath.Join(filepath.Dir(source), "..", "..", "migrations"))
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	migrations := fstest.MapFS{}
	for _, name := range names {
		if name >= migrationName {
			break
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		migrations[name] = &fstest.MapFile{Data: data}
	}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 21 {
		t.Fatalf("apply previous migrations = (%d, %v), want (21, nil)", count, err)
	}

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	var ownerID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO users (username, name, created_at, updated_at)
		VALUES ('ivan', 'Иван', $1, $1) RETURNING id`, now).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	group, err := repository.NewConversationGroupStore(db).Create(ctx, "Группа", ownerID, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	const insertMessage = `INSERT INTO conversations_messages
		(conversation_id, sender_user_id, kind, text, created_at, client_message_id)
		VALUES ($1, $2, $3, $4, $5, $6)`
	clientID := newTestClientMessageID(t)
	var sentID, systemID int64
	if err := db.QueryRowContext(ctx, insertMessage+" RETURNING id",
		group.ID, ownerID, "sent", "Привет", now, clientID).Scan(&sentID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, insertMessage+" RETURNING id",
		group.ID, ownerID, "joined_by_link", "Системное сообщение", now, nil).Scan(&systemID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE conversations_members SET last_read_message_id = $1
		WHERE conversation_id = $2 AND user_id = $3`, sentID, group.ID, ownerID); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply message deletion migration = (%d, %v), want (1, nil)", count, err)
	}
	for _, tt := range []struct {
		id         int64
		kind, text string
	}{
		{sentID, "sent", "Привет"},
		{systemID, "joined_by_link", "Системное сообщение"},
	} {
		var kind, text string
		var deletedAt *time.Time
		if err := db.QueryRowContext(ctx, `
			SELECT kind, text, deleted_at FROM conversations_messages WHERE id = $1`, tt.id).
			Scan(&kind, &text, &deletedAt); err != nil || kind != tt.kind || text != tt.text || deletedAt != nil {
			t.Fatalf("message %d must remain active with its original content: %v", tt.id, err)
		}
	}

	deletedAt := now.Add(time.Hour)
	for _, tt := range []struct {
		name      string
		id        int64
		text      any
		deletedAt any
	}{
		{"active message without text", sentID, nil, nil},
		{"deleted message with text", sentID, "Привет", deletedAt},
		{"deleted system message", systemID, nil, deletedAt},
		{"deleted system message with text", systemID, "Системное сообщение", deletedAt},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, `UPDATE conversations_messages SET text = $1, deleted_at = $2 WHERE id = $3`,
				tt.text, tt.deletedAt, tt.id)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_deletion_check" {
				t.Fatalf("update error = %v, want deletion check violation", err)
			}
		})
	}
	if _, err := db.ExecContext(ctx, `UPDATE conversations_messages SET deleted_at = $1, text = NULL WHERE id = $2`,
		deletedAt, sentID); err != nil {
		t.Fatal(err)
	}
	var storedConversationID, storedSenderID int64
	var storedText *string
	var storedClientID, storedKind string
	var storedCreatedAt, storedDeletedAt time.Time
	err = db.QueryRowContext(ctx, `
		SELECT conversation_id, sender_user_id, kind, text, client_message_id::text, created_at, deleted_at
		FROM conversations_messages WHERE id = $1`, sentID).
		Scan(&storedConversationID, &storedSenderID, &storedKind, &storedText, &storedClientID, &storedCreatedAt, &storedDeletedAt)
	if err != nil || storedConversationID != group.ID || storedSenderID != ownerID || storedKind != "sent" ||
		storedText != nil || storedClientID != clientID || !storedCreatedAt.Equal(now) || !storedDeletedAt.Equal(deletedAt) {
		t.Fatalf("deleted message must preserve metadata and have NULL text: %v", err)
	}
	var marker int64
	if err := db.QueryRowContext(ctx, `SELECT last_read_message_id FROM conversations_members
		WHERE conversation_id = $1 AND user_id = $2`, group.ID, ownerID).Scan(&marker); err != nil || marker != sentID {
		t.Fatalf("read marker = (%d, %v), want %d", marker, err, sentID)
	}
	_, err = db.ExecContext(ctx, insertMessage, group.ID, ownerID, "sent", "Привет", now, clientID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "conversations_messages_client_message_id_idx" {
		t.Fatalf("duplicate client ID after deletion = %v, want unique violation", err)
	}
}
