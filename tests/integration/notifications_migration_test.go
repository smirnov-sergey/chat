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

func TestNotificationsMigration(t *testing.T) {
	const migrationName = "00013_create_notifications.sql"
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
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 12 {
		t.Fatalf("apply previous migrations = (%d, %v), want (12, nil)", count, err)
	}

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	insertUser := func(username string) int64 {
		t.Helper()
		var id int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, $2, $2) RETURNING id`, username, now).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ownerID, recipientID := insertUser("ivan"), insertUser("anna")
	var groupID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO conversations (type, created_at) VALUES ('group', $1) RETURNING id`, now).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_members (conversation_id, user_id) VALUES ($1, $2)`, groupID, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_group (conversation_id, owner_user_id, name) VALUES ($1, $2, 'Семья')`, groupID, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, created_at) VALUES ($1, $2, $3)`, groupID, recipientID, now); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply notifications migration = (%d, %v), want (1, nil)", count, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM notifications").Scan(&count); err != nil || count != 0 {
		t.Fatalf("notifications after migration = (%d, %v), want (0, nil)", count, err)
	}

	const groupInvitation = "group_invitation"
	const insertNotification = `
		INSERT INTO notifications (conversation_id, recipient_user_id, kind, created_at)
		VALUES ($1, $2, $3, $4)`
	var notificationID int64
	var readAt sql.NullTime
	if err := db.QueryRowContext(ctx, insertNotification+" RETURNING id, read_at",
		groupID, recipientID, groupInvitation, now).Scan(&notificationID, &readAt); err != nil || notificationID <= 0 || readAt.Valid {
		t.Fatalf("new notification = (id %d, read_at %v, error %v), want a generated ID and NULL read_at", notificationID, readAt, err)
	}

	for _, tt := range []struct {
		name           string
		conversationID int64
		recipientID    int64
		kind           string
		code           string
		constraint     string
	}{
		{"duplicate invitation notification", groupID, recipientID, groupInvitation, "23505", "notifications_group_invitation_unique"},
		{"nonexistent recipient", groupID, -1, groupInvitation, "23503", "notifications_recipient_user_fkey"},
		{"nonexistent conversation", -1, recipientID, groupInvitation, "23503", "notifications_conversation_fkey"},
		{"unknown kind", groupID, recipientID, "unknown", "23514", "notifications_kind_check"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, insertNotification, tt.conversationID, tt.recipientID, tt.kind, now)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code || pgErr.ConstraintName != tt.constraint {
				t.Fatalf("insert notification error = %v, want PostgreSQL code %s, constraint %s", err, tt.code, tt.constraint)
			}
		})
	}

	_, err = db.ExecContext(ctx, insertNotification, nil, recipientID, groupInvitation, now)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23502" || pgErr.ColumnName != "conversation_id" {
		t.Fatalf("insert without conversation error = %v, want NOT NULL violation on conversation_id", err)
	}

	if _, err := db.ExecContext(ctx, `
		UPDATE conversations_group_invitations SET status = 'declined'
		WHERE conversation_id = $1 AND user_id = $2`, groupID, recipientID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT read_at FROM notifications WHERE id = $1", notificationID).
		Scan(&readAt); err != nil || readAt.Valid {
		t.Fatalf("read_at after declining the invitation = (%v, %v), want (NULL, nil)", readAt, err)
	}

	wantReadAt := now.Add(time.Minute)
	if err := db.QueryRowContext(ctx, "UPDATE notifications SET read_at = $2 WHERE id = $1 RETURNING read_at",
		notificationID, wantReadAt).Scan(&readAt); err != nil || !readAt.Valid || !readAt.Time.Equal(wantReadAt) {
		t.Fatalf("updated read_at = (%v, %v), want %v", readAt, err, wantReadAt)
	}

	t.Run("ownership transfer kind", func(t *testing.T) {
		const migrationName = "00014_add_group_ownership_notification_kind.sql"
		data, err := fs.ReadFile(files, migrationName)
		if err != nil {
			t.Fatal(err)
		}
		migrations[migrationName] = &fstest.MapFile{Data: data}
		if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
			t.Fatalf("apply ownership notification migration = (%d, %v), want (1, nil)", count, err)
		}

		var kind string
		var readAt sql.NullTime
		err = db.QueryRowContext(ctx, "SELECT kind, read_at FROM notifications WHERE id = $1", notificationID).
			Scan(&kind, &readAt)
		if err != nil || kind != groupInvitation || !readAt.Valid || !readAt.Time.Equal(wantReadAt) {
			t.Fatalf("existing notification after migration = (%q, %v, %v), want invitation read at %v", kind, readAt, err, wantReadAt)
		}

		const transferOwnership = "group_transfer_ownership"
		for _, createdAt := range []time.Time{now.Add(time.Hour), now.Add(2 * time.Hour)} {
			if _, err := db.ExecContext(ctx, insertNotification, groupID, recipientID, transferOwnership, createdAt); err != nil {
				t.Fatalf("insert ownership notification at %v: %v", createdAt, err)
			}
		}
		for _, tt := range []struct {
			kind, code, constraint string
		}{
			{groupInvitation, "23505", "notifications_group_invitation_unique"},
			{"unknown", "23514", "notifications_kind_check"},
		} {
			_, err := db.ExecContext(ctx, insertNotification, groupID, recipientID, tt.kind, now)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code || pgErr.ConstraintName != tt.constraint {
				t.Fatalf("insert %q error = %v, want PostgreSQL code %s, constraint %s", tt.kind, err, tt.code, tt.constraint)
			}
		}
	})
}
