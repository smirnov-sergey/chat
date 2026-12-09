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
	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationsGroupInvitationsMigration(t *testing.T) {
	const invitationMigration = "00010_create_conversations_group_invitations.sql"
	db := integrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve migration directory")
	}
	files := os.DirFS(filepath.Join(filepath.Dir(source), "..", "..", "migrations"))
	names, err := fs.Glob(files, "0000[1-9]_*.sql")
	if err != nil {
		t.Fatal(err)
	}
	previous := fstest.MapFS{}
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	if _, err := migrate.Up(ctx, db, previous); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	var userIDs [2]int64
	for i, username := range []string{"ivan", "anna"} {
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, $2, $2) RETURNING id`, username, now).Scan(&userIDs[i]); err != nil {
			t.Fatal(err)
		}
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, userIDs[0], userIDs[1], now)
	if err != nil {
		t.Fatal(err)
	}
	var groupID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO conversations (type, created_at) VALUES ('group', $1) RETURNING id`, now).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_members (conversation_id, user_id) VALUES ($1, $2)`, groupID, userIDs[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_group (conversation_id, owner_user_id, name) VALUES ($1, $2, 'Семья')`, groupID, userIDs[0]); err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(files, invitationMigration)
	if err != nil {
		t.Fatal(err)
	}
	previous[invitationMigration] = &fstest.MapFile{Data: data}
	if count, err := migrate.Up(ctx, db, previous); err != nil || count != 1 {
		t.Fatalf("apply invitation migration = (%d, %v), want (1, nil)", count, err)
	}
	group, err := repository.NewConversationRepository(db).GetGroupByIDForUser(ctx, groupID, userIDs[0])
	if err != nil || group == nil || group.OwnerUserID != userIDs[0] || group.Name != "Семья" {
		t.Fatalf("existing group after migration = (%+v, %v)", group, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_group_invitations").Scan(&count); err != nil || count != 0 {
		t.Fatalf("invitations after migration = (%d, %v), want (0, nil)", count, err)
	}

	var status conversation.InvitationStatus
	if err := db.QueryRowContext(ctx, `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, created_at)
		VALUES ($1, $2, $3) RETURNING status`, groupID, userIDs[1], now).Scan(&status); err != nil || status != conversation.InvitationStatusPending {
		t.Fatalf("new invitation status = (%q, %v), want pending", status, err)
	}

	for _, want := range []conversation.InvitationStatus{conversation.InvitationStatusAccepted, conversation.InvitationStatusDeclined} {
		if err := db.QueryRowContext(ctx, `
			UPDATE conversations_group_invitations SET status = $3
			WHERE conversation_id = $1 AND user_id = $2 RETURNING status`, groupID, userIDs[1], want).Scan(&status); err != nil || status != want {
			t.Fatalf("updated invitation status = (%q, %v), want %q", status, err, want)
		}
	}

	const insert = `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, status, created_at)
		VALUES ($1, $2, $3, $4)`
	for _, tt := range []struct {
		name                   string
		conversationID, userID int64
		status                 any
		code                   string
	}{
		{"duplicate invitation", groupID, userIDs[1], conversation.InvitationStatusPending, "23505"},
		{"direct conversation", direct.ID, userIDs[1], conversation.InvitationStatusPending, "23503"},
		{"missing user", groupID, -1, conversation.InvitationStatusPending, "23503"},
		{"invalid status", groupID, userIDs[0], "invalid", "23514"},
		{"missing status", groupID, userIDs[0], nil, "23502"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.ExecContext(ctx, insert, tt.conversationID, tt.userID, tt.status, now)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code {
				t.Fatalf("insert error = %v, want PostgreSQL code %s", err, tt.code)
			}
		})
	}
	assertConversationCounts(t, ctx, db, 2, 1, 3)
}
