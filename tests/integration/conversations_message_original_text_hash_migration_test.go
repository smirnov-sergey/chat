//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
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

func TestConversationsMessageOriginalTextHashMigration(t *testing.T) {
	const migrationName = "00025_add_conversation_message_original_text_hash.sql"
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
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 24 {
		t.Fatalf("apply previous migrations = (%d, %v), want (24, nil)", count, err)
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
		t.Fatalf("apply original text hash migration = (%d, %v), want (1, nil)", count, err)
	}
	for _, id := range []int64{sentID, systemID, deletedID} {
		var hash []byte
		if err := db.QueryRowContext(ctx, `SELECT original_text_hash FROM conversations_messages WHERE id = $1`, id).Scan(&hash); err != nil || hash != nil {
			t.Fatalf("existing message %d hash = (%x, %v), want NULL", id, hash, err)
		}
	}
	hash := sha256.Sum256([]byte("Привет"))
	editedAt := now.Add(time.Hour)
	for _, tt := range []struct {
		name     string
		id       int64
		hash     []byte
		editedAt *time.Time
	}{
		{"unedited message", sentID, hash[:], nil},
		{"short hash", sentID, hash[:sha256.Size-1], &editedAt},
		{"long hash", sentID, make([]byte, sha256.Size+1), &editedAt},
		{"system message", systemID, hash[:], nil},
		{"globally deleted message", deletedID, hash[:], &editedAt},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, `UPDATE conversations_messages SET original_text_hash = $1, edited_at = $2 WHERE id = $3`, tt.hash, tt.editedAt, tt.id)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_original_text_hash_check" {
				t.Fatalf("hash update = %v, want original text hash check violation", err)
			}
		})
	}
	// The current message store also reads the file table added by later migrations.
	if _, err := migrate.Up(ctx, db, files); err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)
	if _, err := store.Edit(ctx, group.ID, ownerID, sentID, "Исправление", editedAt); err != nil {
		t.Fatal(err)
	}
	repeated, err := store.Create(ctx, group.ID, ownerID, "Привет", clientID, nil)
	if err != nil || repeated == nil || repeated.Message == nil || repeated.Message.ID != sentID || repeated.Message.Text != "Исправление" {
		t.Fatalf("retry of existing message = (%+v, %v), want edited message", repeated, err)
	}
}
