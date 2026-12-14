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

	applyNextMigration := func(t *testing.T, migrationName string) {
		t.Helper()
		data, err := fs.ReadFile(files, migrationName)
		if err != nil {
			t.Fatal(err)
		}
		migrations[migrationName] = &fstest.MapFile{Data: data}
		if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
			t.Fatalf("apply %s = (%d, %v), want (1, nil)", migrationName, count, err)
		}
	}
	applyNextMigration(t, "00014_add_group_ownership_notification_kind.sql")

	const transferOwnership = "group_transfer_ownership"
	t.Run("ownership transfer kind", func(t *testing.T) {
		var kind string
		var readAt sql.NullTime
		err = db.QueryRowContext(ctx, "SELECT kind, read_at FROM notifications WHERE id = $1", notificationID).
			Scan(&kind, &readAt)
		if err != nil || kind != groupInvitation || !readAt.Valid || !readAt.Time.Equal(wantReadAt) {
			t.Fatalf("existing notification after migration = (%q, %v, %v), want invitation read at %v", kind, readAt, err, wantReadAt)
		}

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

	t.Run("mention message reference", func(t *testing.T) {
		const insertMessage = `
			INSERT INTO conversations_messages (conversation_id, sender_user_id, text, created_at)
			VALUES ($1, $2, '@anna привет!', $3) RETURNING id`
		addMessage := func(conversationID int64) int64 {
			t.Helper()
			var id int64
			if err := db.QueryRowContext(ctx, insertMessage, conversationID, ownerID, now).Scan(&id); err != nil {
				t.Fatal(err)
			}
			return id
		}
		messageID := addMessage(groupID)
		nextMessageID := addMessage(groupID)
		var otherConversationID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO conversations (type, created_at) VALUES ('direct', $1) RETURNING id`, now).Scan(&otherConversationID); err != nil {
			t.Fatal(err)
		}
		otherMessageID := addMessage(otherConversationID)

		applyNextMigration(t, "00015_add_group_mention_notifications.sql")
		var messageRef sql.NullInt64
		var readAt sql.NullTime
		err := db.QueryRowContext(ctx, "SELECT conversation_message_id, read_at FROM notifications WHERE id = $1", notificationID).
			Scan(&messageRef, &readAt)
		if err != nil || messageRef.Valid || !readAt.Valid || !readAt.Time.Equal(wantReadAt) {
			t.Fatalf("existing notification after migration = (%v, %v, %v), want NULL message ID and read time %v", messageRef, readAt, err, wantReadAt)
		}

		const userMention = "user_mention"
		const insertMention = `
			INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
			VALUES ($1, $2, $3, $4, $5)`
		for _, id := range []int64{messageID, nextMessageID} {
			if _, err := db.ExecContext(ctx, insertMention, groupID, recipientID, userMention, id, now); err != nil {
				t.Fatalf("insert mention for message %d: %v", id, err)
			}
		}

		for _, tt := range []struct {
			name             string
			messageID        any
			code, constraint string
		}{
			{"duplicate mention", messageID, "23505", "notifications_user_mention_unique"},
			{"mention without message", nil, "23514", "notifications_mention_message_check"},
			{"message in another conversation", otherMessageID, "23503", "notifications_conversation_message_fkey"},
			{"missing message", int64(-1), "23503", "notifications_conversation_message_fkey"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				_, err := db.ExecContext(ctx, insertMention, groupID, recipientID, userMention, tt.messageID, now)
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != tt.code || pgErr.ConstraintName != tt.constraint {
					t.Fatalf("insert notification error = %v, want PostgreSQL code %s, constraint %s", err, tt.code, tt.constraint)
				}
			})
		}
	})
}
