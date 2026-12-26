//go:build integration

package integration_test

import (
	"bytes"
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

func TestConversationsMessageFilesMigration(t *testing.T) {
	const migrationName = "00026_create_conversations_messages_files.sql"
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
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 25 {
		t.Fatalf("apply previous migrations = (%d, %v), want (25, nil)", count, err)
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
	var messageIDs [4]int64
	for i := range messageIDs {
		if err := db.QueryRowContext(ctx, `INSERT INTO conversations_messages
			(conversation_id, sender_user_id, text, created_at, client_message_id)
			VALUES ($1, $2, 'Привет', $3, gen_random_uuid()) RETURNING id`, group.ID, ownerID, now).
			Scan(&messageIDs[i]); err != nil {
			t.Fatal(err)
		}
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	previous[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 1 {
		t.Fatalf("apply files migration = (%d, %v), want (1, nil)", count, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_messages_files`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("initial file count = (%d, %v), want (0, nil)", count, err)
	}
	for _, messageID := range messageIDs {
		var text string
		if err := db.QueryRowContext(ctx, `SELECT text FROM conversations_messages WHERE id = $1`, messageID).Scan(&text); err != nil || text != "Привет" {
			t.Fatalf("existing message %d text = (%q, %v), want Привет", messageID, text, err)
		}
	}

	const insertFile = `INSERT INTO conversations_messages_files
		(conversation_message_id, storage_key, filename, size, mime_type, file_sha256, metadata)
		VALUES ($1, $2::text::uuid, $3, $4, $5, $6, $7::text::jsonb) RETURNING id`
	const imageMetadata = `{"image_width":640,"image_height":480}`
	hash := sha256.Sum256([]byte("image bytes"))
	firstKey := newTestClientMessageID(t)
	secondKey := newTestClientMessageID(t)
	var fileID int64
	if err := db.QueryRowContext(ctx, insertFile, messageIDs[0], firstKey, "Фото.jpg", 11, "image/jpeg", hash[:], imageMetadata).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	var storedMessageID, size int64
	var key, filename, mimeType string
	var storedHash []byte
	var width, height int
	if err := db.QueryRowContext(ctx, `SELECT conversation_message_id, storage_key::text, filename,
		size, mime_type, file_sha256, (metadata->>'image_width')::int, (metadata->>'image_height')::int
		FROM conversations_messages_files WHERE id = $1`, fileID).
		Scan(&storedMessageID, &key, &filename, &size, &mimeType, &storedHash, &width, &height); err != nil {
		t.Fatal(err)
	}
	if storedMessageID != messageIDs[0] || key != firstKey || filename != "Фото.jpg" || size != 11 ||
		mimeType != "image/jpeg" || !bytes.Equal(storedHash, hash[:]) || width != 640 || height != 480 {
		t.Fatal("stored file metadata does not match the inserted values")
	}

	for _, tt := range []struct {
		name       string
		column     int
		value      any
		code       string
		constraint string
	}{
		{"duplicate message", 0, messageIDs[0], "23505", "conversations_messages_files_conversation_message_id_key"},
		{"unknown message", 0, int64(-1), "23503", "conversations_messages_files_conversation_message_id_fkey"},
		{"duplicate storage key", 1, firstKey, "23505", "conversations_messages_files_storage_key_key"},
		{"invalid storage key", 1, "not-a-uuid", "22P02", ""},
		{"empty filename", 2, "", "23514", "conversations_messages_files_filename_check"},
		{"blank filename", 2, "   ", "23514", "conversations_messages_files_filename_check"},
		{"zero size", 3, 0, "23514", "conversations_messages_files_size_check"},
		{"negative size", 3, -1, "23514", "conversations_messages_files_size_check"},
		{"empty MIME type", 4, "", "23514", "conversations_messages_files_mime_type_check"},
		{"blank MIME type", 4, "   ", "23514", "conversations_messages_files_mime_type_check"},
		{"short hash", 5, hash[:sha256.Size-1], "23514", "conversations_messages_files_file_sha256_check"},
		{"long hash", 5, make([]byte, sha256.Size+1), "23514", "conversations_messages_files_file_sha256_check"},
		{"array metadata", 6, `[]`, "23514", "conversations_messages_files_metadata_check"},
		{"scalar metadata", 6, `42`, "23514", "conversations_messages_files_metadata_check"},
		{"JSON null metadata", 6, `null`, "23514", "conversations_messages_files_metadata_check"},
		{"invalid JSON metadata", 6, `{`, "22P02", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := []any{messageIDs[1], secondKey, "photo.jpg", 11, "image/jpeg", hash[:], imageMetadata}
			args[tt.column] = tt.value
			var id int64
			err := db.QueryRowContext(ctx, insertFile, args...).Scan(&id)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code ||
				(tt.constraint != "" && pgErr.ConstraintName != tt.constraint) {
				t.Fatalf("insert error = %v, want PostgreSQL code %s, constraint %q", err, tt.code, tt.constraint)
			}
		})
	}

	for i, column := range []string{"conversation_message_id", "storage_key", "filename", "size", "mime_type", "file_sha256", "metadata"} {
		t.Run("missing "+column, func(t *testing.T) {
			args := []any{messageIDs[1], secondKey, "photo.jpg", 11, "image/jpeg", hash[:], imageMetadata}
			args[i] = nil
			var id int64
			err := db.QueryRowContext(ctx, insertFile, args...).Scan(&id)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != column {
				t.Fatalf("insert error = %v, want NOT NULL violation for %s", err, column)
			}
		})
	}

	var secondID int64
	if err := db.QueryRowContext(ctx, insertFile, messageIDs[1], secondKey, "photo.jpg", 11, "image/jpeg", hash[:], imageMetadata).Scan(&secondID); err != nil || secondID == fileID {
		t.Fatalf("same file content in another message = (%d, %v), want distinct file", secondID, err)
	}
	var pngID int64
	pngHash := sha256.Sum256([]byte("png bytes"))
	if err := db.QueryRowContext(ctx, insertFile, messageIDs[2], newTestClientMessageID(t), "photo.png", 9, "image/png", pngHash[:], `{"image_width":32,"image_height":32}`).Scan(&pngID); err != nil {
		t.Fatal(err)
	}

	// The storage schema supports files without image-specific metadata.
	pdfHash := sha256.Sum256([]byte("pdf bytes"))
	var metadata string
	if err := db.QueryRowContext(ctx, `INSERT INTO conversations_messages_files
		(conversation_message_id, storage_key, filename, size, mime_type, file_sha256)
		VALUES ($1, $2, 'document.pdf', 9, 'application/pdf', $3) RETURNING metadata::text`,
		messageIDs[3], newTestClientMessageID(t), pdfHash[:]).Scan(&metadata); err != nil || metadata != "{}" {
		t.Fatalf("default file metadata = (%q, %v), want {}", metadata, err)
	}
}
