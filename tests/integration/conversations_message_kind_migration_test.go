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

func TestConversationsMessageKindMigration(t *testing.T) {
	const migrationName = "00011_add_conversation_message_kind.sql"
	db := integrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve migration directory")
	}
	files := os.DirFS(filepath.Join(filepath.Dir(source), "..", "..", "migrations"))
	previous := fstest.MapFS{}
	for _, pattern := range []string{"0000[1-9]_*.sql", "00010_*.sql"} {
		names, err := fs.Glob(files, pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			data, err := fs.ReadFile(files, name)
			if err != nil {
				t.Fatal(err)
			}
			previous[name] = &fstest.MapFile{Data: data}
		}
	}
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 10 {
		t.Fatalf("apply previous migrations = (%d, %v), want (10, nil)", count, err)
	}

	now := time.Date(2026, 12, 9, 12, 0, 0, 123456000, time.UTC)
	const message = "Привет!\nВторая строка"
	var ownerID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO users (username, name, created_at, updated_at)
		VALUES ('ivan', 'Иван', $1, $1) RETURNING id`, now).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	group, err := repository.NewConversationGroupStore(db).Create(ctx, "Семья", ownerID, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	const insertText = `INSERT INTO conversations_messages
		(conversation_id, sender_user_id, text, created_at) VALUES ($1, $2, $3, $4)`
	var oldID int64
	if err := db.QueryRowContext(ctx, insertText+" RETURNING id", group.ID, ownerID, message, now).Scan(&oldID); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	previous[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 1 {
		t.Fatalf("apply message kind migration = (%d, %v), want (1, nil)", count, err)
	}

	var conversationID, senderID int64
	var kind, text string
	var createdAt time.Time
	if err := db.QueryRowContext(ctx, `
		SELECT conversation_id, sender_user_id, kind, text, created_at
		FROM conversations_messages WHERE id = $1`, oldID).
		Scan(&conversationID, &senderID, &kind, &text, &createdAt); err != nil {
		t.Fatal(err)
	}
	if conversationID != group.ID || senderID != ownerID || kind != "sent" || text != message || !createdAt.Equal(now) {
		t.Fatalf("unexpected migrated message: conversation=%d sender=%d kind=%q text=%q created_at=%v",
			conversationID, senderID, kind, text, createdAt)
	}

	var newID int64
	if err := db.QueryRowContext(ctx, insertText+" RETURNING id, kind", group.ID, ownerID, "Новое сообщение", now).
		Scan(&newID, &kind); err != nil || kind != "sent" || newID <= oldID {
		t.Fatalf("new text message = (id=%d, kind=%q, %v), want id > %d and kind sent", newID, kind, err, oldID)
	}

	const insert = `INSERT INTO conversations_messages
		(conversation_id, sender_user_id, kind, text, created_at) VALUES ($1, $2, $3, $4, $5)`
	var systemID, systemSender, joinedUserID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO users (username, name, created_at, updated_at)
		VALUES ('anna', 'Анна', $1, $1) RETURNING id`, now).Scan(&joinedUserID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, insert+" RETURNING id, sender_user_id, kind",
		group.ID, joinedUserID, "joined_by_link", "anna вступил(а) в группу по ссылке-приглашению", now).
		Scan(&systemID, &systemSender, &kind); err != nil || systemID <= newID || systemSender != joinedUserID || kind != "joined_by_link" {
		t.Fatalf("system message = (id=%d, sender=%d, kind=%q, %v), want id > %d, sender %d and kind joined_by_link",
			systemID, systemSender, kind, err, newID, joinedUserID)
	}

	for _, tt := range []struct {
		name       string
		senderID   any
		kind       any
		code       string
		constraint string
	}{
		{"unknown kind", ownerID, "unknown", "23514", "conversations_messages_kind_check"},
		{"null kind", ownerID, nil, "23502", ""},
		{"system message without sender", nil, "joined_by_link", "23502", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, insert, group.ID, tt.senderID, tt.kind, message, now)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code ||
				(tt.constraint != "" && pgErr.ConstraintName != tt.constraint) {
				t.Fatalf("insert error = %v, want PostgreSQL code %s, constraint %q", err, tt.code, tt.constraint)
			}
		})
	}
}
