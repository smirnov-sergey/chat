//go:build integration

package integration_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"testing/fstest"
	"time"

	"chat/internal/migrate"
	"chat/internal/model/conversation"
	"chat/internal/validation"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationsMessageClientIDMigration(t *testing.T) {
	const migrationName = "00020_add_client_message_id.sql"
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
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 19 {
		t.Fatalf("apply previous migrations = (%d, %v), want (19, nil)", count, err)
	}

	var userIDs [2]int64
	for i, username := range []string{"ivan", "anna"} {
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, now(), now()) RETURNING id`, username).Scan(&userIDs[i]); err != nil {
			t.Fatal(err)
		}
	}
	var conversationIDs [2]int64
	for i := range conversationIDs {
		if err := db.QueryRowContext(ctx, `
			INSERT INTO conversations (type, created_at) VALUES ('group', now()) RETURNING id`).
			Scan(&conversationIDs[i]); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	const insertLegacyMessage = `INSERT INTO conversations_messages
		(conversation_id, sender_user_id, kind, text, created_at) VALUES ($1, $2, $3, $4, $5)`
	var oldIDs [2]int64
	for i, kind := range []string{"sent", "joined_by_link"} {
		if err := db.QueryRowContext(ctx, insertLegacyMessage+" RETURNING id",
			conversationIDs[0], userIDs[0], kind, "legacy message", now).Scan(&oldIDs[i]); err != nil {
			t.Fatal(err)
		}
	}

	data, err := fs.ReadFile(files, migrationName)
	if err != nil {
		t.Fatal(err)
	}
	migrations[migrationName] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
		t.Fatalf("apply client message ID migration = (%d, %v), want (1, nil)", count, err)
	}

	for i, wantKind := range []string{"sent", "joined_by_link"} {
		var clientMessageID *string
		var kind, text string
		var conversationID, senderID int64
		var createdAt time.Time
		err := db.QueryRowContext(ctx, `
			SELECT conversation_id, sender_user_id, kind, text, created_at, client_message_id::text
			FROM conversations_messages WHERE id = $1`, oldIDs[i]).
			Scan(&conversationID, &senderID, &kind, &text, &createdAt, &clientMessageID)
		if err != nil || conversationID != conversationIDs[0] || senderID != userIDs[0] ||
			kind != wantKind || text != "legacy message" || !createdAt.Equal(now) || clientMessageID != nil {
			t.Fatalf("migration must preserve message %d with NULL client message ID: %v", oldIDs[i], err)
		}
	}

	firstClientID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	secondClientID := "49f9fa4b-7ca7-4448-86c1-3d481fab57a4"
	const insertMessage = `INSERT INTO conversations_messages
		(conversation_id, sender_user_id, kind, text, created_at, client_message_id)
		VALUES ($1, $2, $3, $4, $5, $6)`
	for _, tt := range []struct {
		name            string
		conversationID  int64
		senderID        int64
		kind            string
		clientMessageID *string
	}{
		{"first message", conversationIDs[0], userIDs[0], "sent", &firstClientID},
		{"same UUID different sender", conversationIDs[0], userIDs[1], "sent", &firstClientID},
		{"same UUID different conversation", conversationIDs[1], userIDs[0], "sent", &firstClientID},
		{"same text different UUID", conversationIDs[0], userIDs[0], "sent", &secondClientID},
		{"ordinary message without UUID during transition", conversationIDs[0], userIDs[0], "sent", nil},
		{"system message without UUID", conversationIDs[0], userIDs[0], "joined_by_link", nil},
		{"another system message without UUID", conversationIDs[0], userIDs[0], "left_group", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got *string
			err := db.QueryRowContext(ctx, insertMessage+" RETURNING client_message_id::text",
				tt.conversationID, tt.senderID, tt.kind, "same text", now, tt.clientMessageID).Scan(&got)
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (tt.clientMessageID == nil) || (got != nil && *got != *tt.clientMessageID) {
				t.Fatalf("returned client message ID = %v, want %v", got, tt.clientMessageID)
			}
		})
	}

	t.Run("duplicate UUID in the same scope", func(t *testing.T) {
		_, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], "sent", "different text", now, firstClientID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "conversations_messages_client_message_id_idx" {
			t.Fatalf("insert error = %v, want client message ID uniqueness violation", err)
		}
	})

	t.Run("invalid UUID", func(t *testing.T) {
		_, err := db.ExecContext(ctx, `INSERT INTO conversations_messages
			(conversation_id, sender_user_id, kind, text, created_at, client_message_id)
			VALUES ($1, $2, 'sent', 'text', $3, $4::text::uuid)`, conversationIDs[0], userIDs[0], now, "invalid")
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "22P02" {
			t.Fatalf("insert error = %v, want invalid UUID syntax", err)
		}
	})

	t.Run("restrict UUID to ordinary messages", func(t *testing.T) {
		const clientID = "621515b2-a2dc-4fa2-abbd-7d7a5442c68d"
		for _, kind := range []string{"joined_by_link", "joined_by_invitation", "left_group", "removed_from_group"} {
			t.Run(kind, func(t *testing.T) {
				_, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], kind, "system message", now, clientID)
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_client_message_id_check" {
					t.Fatalf("insert error = %v, want client message ID check violation", err)
				}
				if _, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], kind, "system message", now, nil); err != nil {
					t.Fatalf("insert system message without UUID: %v", err)
				}
			})
		}
		if _, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], "sent", "ordinary message", now, clientID); err != nil {
			t.Fatalf("insert ordinary message with UUID: %v", err)
		}
		if _, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], "sent", "ordinary message", now, nil); err != nil {
			t.Fatalf("insert ordinary message without UUID during transition: %v", err)
		}
	})

	t.Run("require client message IDs for ordinary messages", func(t *testing.T) {
		const requireMigrationName = "00021_require_client_message_id.sql"
		readMessages := func() []conversation.Message {
			t.Helper()
			rows, err := db.QueryContext(ctx, `SELECT id, conversation_id, sender_user_id, kind, text, created_at, client_message_id::text
				FROM conversations_messages ORDER BY id`)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var messages []conversation.Message
			for rows.Next() {
				var message conversation.Message
				if err := rows.Scan(&message.ID, &message.ConversationID, &message.SenderUserID, &message.Kind,
					&message.Text, &message.CreatedAt, &message.ClientMessageID); err != nil {
					t.Fatal(err)
				}
				messages = append(messages, message)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			return messages
		}
		before := readMessages()
		data, err := fs.ReadFile(files, requireMigrationName)
		if err != nil {
			t.Fatal(err)
		}
		migrations[requireMigrationName] = &fstest.MapFile{Data: data}
		if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 1 {
			t.Fatalf("apply required client ID migration = (%d, %v), want (1, nil)", count, err)
		}
		after := readMessages()
		if len(after) != len(before) {
			t.Fatalf("migration changed message count: got %d, want %d", len(after), len(before))
		}
		generated := make(map[string]bool)
		for i, old := range before {
			got := after[i]
			if old.Kind == conversation.MessageKindSent && old.ClientMessageID == nil {
				if got.ClientMessageID == nil || validation.ValidateClientMessageID(*got.ClientMessageID) != nil || generated[*got.ClientMessageID] {
					t.Fatalf("message %d must receive a distinct UUID v4: %+v", old.ID, got.ClientMessageID)
				}
				generated[*got.ClientMessageID] = true
				old.ClientMessageID = got.ClientMessageID
			}
			if !reflect.DeepEqual(got, old) {
				t.Fatalf("migrated message = %+v, want %+v", got, old)
			}
		}
		if len(generated) < 2 {
			t.Fatalf("expected multiple backfilled UUIDs, got %d", len(generated))
		}
		if count, err := migrate.Up(ctx, db, migrations); err != nil || count != 0 {
			t.Fatalf("repeat required client ID migration = (%d, %v), want (0, nil)", count, err)
		}
		if got := readMessages(); !reflect.DeepEqual(got, after) {
			t.Fatal("repeating migrations changed message identifiers or data")
		}

		for _, tt := range []struct {
			name, kind string
			clientID   any
		}{
			{"ordinary message without UUID", "sent", nil},
			{"system message with UUID", "joined_by_link", newTestClientMessageID(t)},
		} {
			t.Run(tt.name, func(t *testing.T) {
				_, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], tt.kind, "text", now, tt.clientID)
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "conversations_messages_client_message_id_check" {
					t.Fatalf("insert error = %v, want client message ID check violation", err)
				}
			})
		}
		if _, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], "sent", "ordinary message", now, newTestClientMessageID(t)); err != nil {
			t.Fatalf("insert ordinary message with UUID: %v", err)
		}
		if _, err := db.ExecContext(ctx, insertMessage, conversationIDs[0], userIDs[0], "left_group", "system message", now, nil); err != nil {
			t.Fatalf("insert system message without UUID: %v", err)
		}
	})
}
