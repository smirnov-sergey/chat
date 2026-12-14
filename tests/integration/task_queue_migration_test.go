//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
	"time"

	"chat/internal/migrate"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestTaskQueueMigration(t *testing.T) {
	const migrationName = "00016_create_task_queue.sql"
	const mentionKind = "notify_user_mention"
	db := integrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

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
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 15 {
		t.Fatalf("apply previous migrations = (%d, %v), want (15, nil)", count, err)
	}

	var userIDs [3]int64
	for i, username := range []string{"ivan", "anna", "boris"} {
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, now(), now()) RETURNING id`, username).Scan(&userIDs[i]); err != nil {
			t.Fatal(err)
		}
	}
	var conversationID, messageID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO conversations (type, created_at) VALUES ('group', now()) RETURNING id`).Scan(&conversationID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		INSERT INTO conversations_messages (conversation_id, sender_user_id, text, created_at)
		VALUES ($1, $2, '@anna @boris', now()) RETURNING id`, conversationID, userIDs[0]).Scan(&messageID); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply task queue migration = (%d, %v), want (1, nil)", count, err)
	}

	addTask := func() int64 {
		t.Helper()
		var id int64
		var attempts int
		var availableAt, createdAt time.Time
		var failedAt sql.NullTime
		var lastError sql.NullString
		err := db.QueryRowContext(ctx, `
			INSERT INTO task_queue (kind) VALUES ($1)
			RETURNING id, attempts, available_at, failed_at, last_error, created_at`, mentionKind).
			Scan(&id, &attempts, &availableAt, &failedAt, &lastError, &createdAt)
		if err != nil {
			t.Fatal(err)
		}
		if id <= 0 || attempts != 0 || createdAt.IsZero() || !availableAt.Equal(createdAt) || failedAt.Valid || lastError.Valid {
			t.Fatalf("task defaults = id %d, attempts %d, available_at %v, failed_at %v, last_error %v, created_at %v",
				id, attempts, availableAt, failedAt, lastError, createdAt)
		}
		return id
	}
	assertConstraint := func(t *testing.T, err error, code, constraint string) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code || pgErr.ConstraintName != constraint {
			t.Fatalf("database error = %v, want PostgreSQL code %s, constraint %s", err, code, constraint)
		}
	}

	_, err = db.ExecContext(ctx, "INSERT INTO task_queue (kind) VALUES ('unknown')")
	assertConstraint(t, err, "23514", "task_queue_kind_check")
	_, err = db.ExecContext(ctx, "INSERT INTO task_queue (kind, attempts) VALUES ($1, -1)", mentionKind)
	assertConstraint(t, err, "23514", "task_queue_attempts_check")

	const insertMention = `
		INSERT INTO task_queue_user_mentions (task_id, conversation_message_id, recipient_user_id)
		VALUES ($1, $2, $3)`
	firstTaskID, secondTaskID := addTask(), addTask()
	if _, err := db.ExecContext(ctx, insertMention, firstTaskID, messageID, userIDs[1]); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name                           string
		taskID, messageID, recipientID int64
		code, constraint               string
	}{
		{"missing task", -1, messageID, userIDs[2], "23503", "task_queue_user_mentions_task_fkey"},
		{"missing message", secondTaskID, -1, userIDs[2], "23503", "task_queue_user_mentions_message_fkey"},
		{"missing recipient", secondTaskID, messageID, -1, "23503", "task_queue_user_mentions_recipient_fkey"},
		{"duplicate mention", secondTaskID, messageID, userIDs[1], "23505", "task_queue_user_mentions_message_recipient_unique"},
		{"second detail for one task", firstTaskID, messageID, userIDs[2], "23505", "task_queue_user_mentions_pkey"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, insertMention, tt.taskID, tt.messageID, tt.recipientID)
			assertConstraint(t, err, tt.code, tt.constraint)
		})
	}

	if _, err := db.ExecContext(ctx, insertMention, secondTaskID, messageID, userIDs[2]); err != nil {
		t.Fatalf("enqueue the same message for another recipient: %v", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM task_queue WHERE id = $1", firstTaskID); err != nil {
		t.Fatal(err)
	}
	var deleted, kept bool
	if err := db.QueryRowContext(ctx, `
		SELECT NOT EXISTS (SELECT 1 FROM task_queue_user_mentions WHERE task_id = $1),
		       EXISTS (SELECT 1 FROM task_queue_user_mentions WHERE task_id = $2)`,
		firstTaskID, secondTaskID).Scan(&deleted, &kept); err != nil || !deleted || !kept {
		t.Fatalf("mention details after task deletion = (deleted %v, kept %v, error %v)", deleted, kept, err)
	}
}
