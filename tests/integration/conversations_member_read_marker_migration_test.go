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

func TestConversationsMemberReadMarkerMigration(t *testing.T) {
	const migrationName = "00012_add_conversation_member_read_marker.sql"
	db := integrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve migration directory")
	}
	files := os.DirFS(filepath.Join(filepath.Dir(source), "..", "..", "migrations"))
	migrations := fstest.MapFS{}
	for _, pattern := range []string{"0000[1-9]_*.sql", "0001[01]_*.sql"} {
		names, err := fs.Glob(files, pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			data, err := fs.ReadFile(files, name)
			if err != nil {
				t.Fatal(err)
			}
			migrations[name] = &fstest.MapFile{Data: data}
		}
	}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 11 {
		t.Fatalf("apply previous migrations = (%d, %v), want (11, nil)", count, err)
	}

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var users [3]int64
	for i, username := range []string{"ivan", "anna", "oleg"} {
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, $2, $2) RETURNING id`, username, now).Scan(&users[i]); err != nil {
			t.Fatal(err)
		}
	}
	const insertMember = `INSERT INTO conversations_members (conversation_id, user_id) VALUES ($1, $2)`
	createGroup := func(ownerID int64) int64 {
		t.Helper()
		var groupID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO conversations (type, created_at) VALUES ('group', $1) RETURNING id`, now).Scan(&groupID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, insertMember, groupID, ownerID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO conversations_group (conversation_id, owner_user_id, name) VALUES ($1, $2, 'Семья')`, groupID, ownerID); err != nil {
			t.Fatal(err)
		}
		return groupID
	}
	groupID := createGroup(users[0])
	otherGroupID := createGroup(users[2])
	if _, err := db.ExecContext(ctx, insertMember, groupID, users[1]); err != nil {
		t.Fatal(err)
	}
	const insertMessage = `
		INSERT INTO conversations_messages (conversation_id, sender_user_id, text, created_at)
		VALUES ($1, $2, 'Привет!', $3) RETURNING id`
	var messageID, otherMessageID int64
	if err := db.QueryRowContext(ctx, insertMessage, groupID, users[0], now).Scan(&messageID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, insertMessage, otherGroupID, users[2], now).Scan(&otherMessageID); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply read marker migration = (%d, %v), want (1, nil)", count, err)
	}

	assertMarker := func(userID int64, want sql.NullInt64) {
		t.Helper()
		var got sql.NullInt64
		if err := db.QueryRowContext(ctx, `
			SELECT last_read_message_id FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`,
			groupID, userID).Scan(&got); err != nil || got != want {
			t.Fatalf("user %d read marker = (%+v, %v), want %+v", userID, got, err, want)
		}
	}
	assertMarker(users[0], sql.NullInt64{})
	assertMarker(users[1], sql.NullInt64{})
	if _, err := db.ExecContext(ctx, insertMember, groupID, users[2]); err != nil {
		t.Fatal(err)
	}
	assertMarker(users[2], sql.NullInt64{})

	const updateMarker = `UPDATE conversations_members SET last_read_message_id = $3 WHERE conversation_id = $1 AND user_id = $2`
	if _, err := db.ExecContext(ctx, updateMarker, groupID, users[1], messageID); err != nil {
		t.Fatal(err)
	}
	const markerCheck = "conversations_members_last_read_message_id_check"
	const markerFK = "conversations_members_last_read_message_fkey"
	for _, tt := range []struct {
		id         int64
		code       string
		constraint string
	}{
		{0, "23514", markerCheck},
		{-1, "23514", markerCheck},
		{otherMessageID, "23503", markerFK},
		{otherMessageID + 1, "23503", markerFK},
	} {
		_, err := db.ExecContext(ctx, updateMarker, groupID, users[1], tt.id)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != tt.code || pgErr.ConstraintName != tt.constraint {
			t.Fatalf("store read marker %d: error = %v, want PostgreSQL code %s, constraint %s", tt.id, err, tt.code, tt.constraint)
		}
	}
	assertMarker(users[0], sql.NullInt64{})
	assertMarker(users[1], sql.NullInt64{Int64: messageID, Valid: true})
	assertMarker(users[2], sql.NullInt64{})
}
