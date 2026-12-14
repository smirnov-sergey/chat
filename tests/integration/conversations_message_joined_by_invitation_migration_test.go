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

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationsMessageJoinedByInvitationMigration(t *testing.T) {
	const migrationName = "00017_add_joined_by_invitation_message_kind.sql"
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
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 16 {
		t.Fatalf("apply previous migrations = (%d, %v), want (16, nil)", count, err)
	}

	var userID, conversationID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO users (username, name, created_at, updated_at)
		VALUES ('anna', 'Анна', now(), now()) RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `
		INSERT INTO conversations (type, created_at) VALUES ('group', now()) RETURNING id`).Scan(&conversationID); err != nil {
		t.Fatal(err)
	}

	const insertMessage = `
		INSERT INTO conversations_messages (conversation_id, sender_user_id, kind, text, created_at)
		VALUES ($1, $2, $3, $4, $5)`
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	addMessage := func(kind, text string) int64 {
		t.Helper()
		var id int64
		err := db.QueryRowContext(ctx, insertMessage+" RETURNING id", conversationID, userID, kind, text, now).Scan(&id)
		if err != nil {
			t.Fatalf("insert message of kind %q: %v", kind, err)
		}
		return id
	}
	const sentText = "Привет!"
	const linkText = "anna вступил(а) в группу по ссылке-приглашению"
	const invitationText = "anna вступил(а) в группу по персональному приглашению"
	sentID := addMessage("sent", sentText)
	linkID := addMessage("joined_by_link", linkText)

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply joined_by_invitation migration = (%d, %v), want (1, nil)", count, err)
	}

	invitationID := addMessage("joined_by_invitation", invitationText)
	for _, tt := range []struct {
		id         int64
		kind, text string
	}{
		{sentID, "sent", sentText},
		{linkID, "joined_by_link", linkText},
		{invitationID, "joined_by_invitation", invitationText},
	} {
		var senderID int64
		var kind, text string
		var createdAt time.Time
		err := db.QueryRowContext(ctx, `
			SELECT sender_user_id, kind, text, created_at FROM conversations_messages
			WHERE id = $1 AND conversation_id = $2`, tt.id, conversationID).
			Scan(&senderID, &kind, &text, &createdAt)
		if err != nil || senderID != userID || kind != tt.kind || text != tt.text || !createdAt.Equal(now) {
			t.Fatalf("message %d = (sender %d, kind %q, text %q, created_at %v, error %v)",
				tt.id, senderID, kind, text, createdAt, err)
		}
	}

	_, err = db.ExecContext(ctx, insertMessage, conversationID, userID, "unknown", invitationText, now)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_kind_check" {
		t.Fatalf("insert unknown kind: %v, want conversations_messages_kind_check violation", err)
	}

	_, err = db.ExecContext(ctx, insertMessage, conversationID, nil, "joined_by_invitation", invitationText, now)
	if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != "sender_user_id" {
		t.Fatalf("insert without sender: %v, want NOT NULL violation on sender_user_id", err)
	}
}
