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

func TestConversationsMessageEditedAtMigration(t *testing.T) {
	const migrationName = "00024_add_conversation_message_edited_at.sql"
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
	previous := fstest.MapFS{}
	for _, name := range names {
		if name >= migrationName {
			break
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 23 {
		t.Fatalf("apply previous migrations = (%d, %v), want (23, nil)", count, err)
	}

	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	var ownerID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO users (username, name, created_at, updated_at)
		VALUES ('ivan', 'Иван', $1, $1) RETURNING id`, now).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	group, err := repository.NewConversationGroupStore(db).Create(ctx, "Группа", ownerID, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	const insertMessage = `INSERT INTO conversations_messages
		(conversation_id, sender_user_id, kind, text, created_at, client_message_id, deleted_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`
	clientID := newTestClientMessageID(t)
	var sentID, systemID, deletedID int64
	if err := db.QueryRowContext(ctx, insertMessage, group.ID, ownerID, "sent", "Привет", now, clientID, nil).Scan(&sentID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, insertMessage, group.ID, ownerID, "joined_by_link", "Системная запись", now, nil, nil).Scan(&systemID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, insertMessage, group.ID, ownerID, "sent", nil, now, newTestClientMessageID(t), now.Add(time.Minute)).Scan(&deletedID); err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	previous[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 1 {
		t.Fatalf("apply edit timestamp migration = (%d, %v), want (1, nil)", count, err)
	}

	for _, id := range []int64{sentID, systemID, deletedID} {
		var editedAt *time.Time
		if err := db.QueryRowContext(ctx, `SELECT edited_at FROM conversations_messages WHERE id = $1`, id).Scan(&editedAt); err != nil || editedAt != nil {
			t.Fatalf("existing message %d edited_at = (%v, %v), want NULL", id, editedAt, err)
		}
	}

	editedAt := now.Add(time.Hour)
	var storedEditedAt, storedCreatedAt time.Time
	var storedClientID string
	if err := db.QueryRowContext(ctx, `UPDATE conversations_messages SET edited_at = $1 WHERE id = $2
		RETURNING edited_at, created_at, client_message_id::text`, editedAt, sentID).
		Scan(&storedEditedAt, &storedCreatedAt, &storedClientID); err != nil || !storedEditedAt.Equal(editedAt) || !storedCreatedAt.Equal(now) || storedClientID != clientID {
		t.Fatalf("edited message must preserve creation date and client ID: %v", err)
	}
	_, err = db.ExecContext(ctx, `UPDATE conversations_messages SET edited_at = $1 WHERE id = $2`, editedAt, systemID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_edited_at_check" {
		t.Fatalf("system message edit timestamp = %v, want edit check violation", err)
	}
}
