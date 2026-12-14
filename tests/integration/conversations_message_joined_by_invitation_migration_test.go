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
	addMessage := func(t *testing.T, senderID int64, kind, text string) int64 {
		t.Helper()
		var id int64
		err := db.QueryRowContext(ctx, insertMessage+" RETURNING id", conversationID, senderID, kind, text, now).Scan(&id)
		if err != nil {
			t.Fatalf("insert message of kind %q: %v", kind, err)
		}
		return id
	}
	const sentText = "Привет!"
	const linkText = "anna вступил(а) в группу по ссылке-приглашению"
	const invitationText = "anna вступил(а) в группу по персональному приглашению"
	sentID := addMessage(t, userID, "sent", sentText)
	linkID := addMessage(t, userID, "joined_by_link", linkText)

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply joined_by_invitation migration = (%d, %v), want (1, nil)", count, err)
	}

	assertMessage := func(t *testing.T, id, wantSenderID int64, wantKind, wantText string) {
		t.Helper()
		var senderID int64
		var kind, text string
		var createdAt time.Time
		err := db.QueryRowContext(ctx, `
			SELECT sender_user_id, kind, text, created_at FROM conversations_messages
			WHERE id = $1 AND conversation_id = $2`, id, conversationID).
			Scan(&senderID, &kind, &text, &createdAt)
		if err != nil || senderID != wantSenderID || kind != wantKind || text != wantText || !createdAt.Equal(now) {
			t.Fatalf("message %d = (sender %d, kind %q, text %q, created_at %v, error %v), want sender %d, kind %q and text %q",
				id, senderID, kind, text, createdAt, err, wantSenderID, wantKind, wantText)
		}
	}
	invitationID := addMessage(t, userID, "joined_by_invitation", invitationText)
	assertMessage(t, sentID, userID, "sent", sentText)
	assertMessage(t, linkID, userID, "joined_by_link", linkText)
	assertMessage(t, invitationID, userID, "joined_by_invitation", invitationText)

	_, err = db.ExecContext(ctx, insertMessage, conversationID, userID, "unknown", invitationText, now)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_kind_check" {
		t.Fatalf("insert unknown kind: %v, want conversations_messages_kind_check violation", err)
	}

	_, err = db.ExecContext(ctx, insertMessage, conversationID, nil, "joined_by_invitation", invitationText, now)
	if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != "sender_user_id" {
		t.Fatalf("insert without sender: %v, want NOT NULL violation on sender_user_id", err)
	}

	t.Run("left_group", func(t *testing.T) {
		const leaveMigrationName = "00018_add_left_group_message_kind.sql"
		data, err := fs.ReadFile(files, leaveMigrationName)
		if err != nil {
			t.Fatal(err)
		}
		migrations[leaveMigrationName] = &fstest.MapFile{Data: data}
		if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
			t.Fatalf("apply left_group migration = (%d, %v), want (1, nil)", count, err)
		}

		assertMessage(t, sentID, userID, "sent", sentText)
		assertMessage(t, linkID, userID, "joined_by_link", linkText)
		assertMessage(t, invitationID, userID, "joined_by_invitation", invitationText)

		const leaveText = "anna вышел(а) из группы"
		leaveID := addMessage(t, userID, "left_group", leaveText)
		assertMessage(t, leaveID, userID, "left_group", leaveText)

		_, err = db.ExecContext(ctx, insertMessage, conversationID, userID, "unknown", leaveText, now)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_kind_check" {
			t.Fatalf("insert unknown kind: %v, want conversations_messages_kind_check violation", err)
		}
		_, err = db.ExecContext(ctx, insertMessage, conversationID, nil, "left_group", leaveText, now)
		if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != "sender_user_id" {
			t.Fatalf("insert without sender: %v, want NOT NULL violation on sender_user_id", err)
		}

		t.Run("removed_from_group", func(t *testing.T) {
			const removalMigrationName = "00019_add_removed_from_group_message_kind.sql"
			data, err := fs.ReadFile(files, removalMigrationName)
			if err != nil {
				t.Fatal(err)
			}
			migrations[removalMigrationName] = &fstest.MapFile{Data: data}
			if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
				t.Fatalf("apply removed_from_group migration = (%d, %v), want (1, nil)", count, err)
			}

			assertMessage(t, sentID, userID, "sent", sentText)
			assertMessage(t, linkID, userID, "joined_by_link", linkText)
			assertMessage(t, invitationID, userID, "joined_by_invitation", invitationText)
			assertMessage(t, leaveID, userID, "left_group", leaveText)

			var initiatorID int64
			if err := db.QueryRowContext(ctx, `
				INSERT INTO users (username, name, created_at, updated_at)
				VALUES ('ivan', 'Иван', now(), now()) RETURNING id`).Scan(&initiatorID); err != nil {
				t.Fatal(err)
			}
			const removalText = "ivan исключил(а) anna из группы"
			removalID := addMessage(t, initiatorID, "removed_from_group", removalText)
			assertMessage(t, removalID, initiatorID, "removed_from_group", removalText)

			_, err = db.ExecContext(ctx, insertMessage, conversationID, initiatorID, "unknown", removalText, now)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_kind_check" {
				t.Fatalf("insert unknown kind: %v, want conversations_messages_kind_check violation", err)
			}
			_, err = db.ExecContext(ctx, insertMessage, conversationID, nil, "removed_from_group", removalText, now)
			if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != "sender_user_id" {
				t.Fatalf("insert without sender: %v, want NOT NULL violation on sender_user_id", err)
			}
		})
	})
}
