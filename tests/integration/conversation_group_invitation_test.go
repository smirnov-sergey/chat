//go:build integration

package integration_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationGroupStoreCreateInvitations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	ownerID, memberID, recipientID := ids[0], ids[1], ids[2]
	createdAt := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	group, err := store.Create(ctx, "Семья", ownerID, ids[:2], createdAt)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name    string
		actorID int64
		want    error
	}{
		{"member", memberID, conversation.ErrOwnerRequired},
		{"outsider", recipientID, conversation.ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := store.CreateInvitations(ctx, group.ID, tt.actorID, []int64{recipientID}, createdAt.Add(-time.Hour))
			if !errors.Is(err, tt.want) {
				t.Fatalf("create invitations error = %v, want %v", err, tt.want)
			}
		})
	}

	err = store.CreateInvitations(ctx, group.ID, ownerID, []int64{recipientID, -1}, createdAt.Add(-time.Hour))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("invalid recipient error = %v, want foreign key violation", err)
	}

	if err := store.CreateInvitations(ctx, group.ID, ownerID, []int64{ownerID, memberID, recipientID, recipientID}, createdAt); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_group_invitations WHERE conversation_id = $1`, group.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("invitation count = (%d, %v), want (1, nil)", count, err)
	}
	if _, err := repo.GetGroupByIDForUser(ctx, group.ID, recipientID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("invited user's access to group = %v, want ErrNotFound", err)
	}

	for _, status := range []conversation.InvitationStatus{
		conversation.InvitationStatusPending,
		conversation.InvitationStatusAccepted,
		conversation.InvitationStatusDeclined,
	} {
		t.Run(string(status), func(t *testing.T) {
			if status != conversation.InvitationStatusPending {
				if _, err := db.ExecContext(ctx, `
					UPDATE conversations_group_invitations SET status = $3
					WHERE conversation_id = $1 AND user_id = $2`, group.ID, recipientID, status); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.CreateInvitations(ctx, group.ID, ownerID, []int64{recipientID}, createdAt.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			var gotStatus conversation.InvitationStatus
			var gotCreatedAt time.Time
			err := db.QueryRowContext(ctx, `
				SELECT status, created_at FROM conversations_group_invitations
				WHERE conversation_id = $1 AND user_id = $2`, group.ID, recipientID).Scan(&gotStatus, &gotCreatedAt)
			if err != nil || gotStatus != status || !gotCreatedAt.Equal(createdAt) {
				t.Fatalf("invitation = (%q, %v, %v), want (%q, %v, nil)", gotStatus, gotCreatedAt, err, status, createdAt)
			}
		})
	}
}

func TestConversationRepositoryListPendingGroupInvitations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	ownerID, recipientID, otherUserID := ids[0], ids[1], ids[2]
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	var created []conversation.GroupInvitation
	for _, invitation := range []struct {
		name      string
		userID    int64
		status    conversation.InvitationStatus
		createdAt time.Time
	}{
		{"Друзья", recipientID, conversation.InvitationStatusPending, now},
		{"Работа", recipientID, conversation.InvitationStatusPending, now},
		{"Семья", recipientID, conversation.InvitationStatusPending, now.Add(-time.Hour)},
		{"Туризм", recipientID, conversation.InvitationStatusAccepted, now},
		{"Спорт", recipientID, conversation.InvitationStatusDeclined, now},
		{"Соседи", otherUserID, conversation.InvitationStatusPending, now},
	} {
		group, err := store.Create(ctx, invitation.name, ownerID, ids[:1], now.Add(-2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO conversations_group_invitations (conversation_id, user_id, status, created_at)
			VALUES ($1, $2, $3, $4)`, group.ID, invitation.userID, invitation.status, invitation.createdAt); err != nil {
			t.Fatal(err)
		}
		created = append(created, conversation.GroupInvitation{ConversationID: group.ID, GroupName: group.Name, CreatedAt: invitation.createdAt})
	}
	want := []conversation.GroupInvitation{created[1], created[0], created[2]}

	got, err := repo.ListPendingGroupInvitations(ctx, recipientID)
	if err != nil || !slices.EqualFunc(got, want, func(a, b conversation.GroupInvitation) bool {
		return a.ConversationID == b.ConversationID && a.GroupName == b.GroupName && a.CreatedAt.Equal(b.CreatedAt)
	}) {
		t.Fatalf("pending invitations = (%+v, %v), want %+v", got, err, want)
	}
	if got, err := repo.ListPendingGroupInvitations(ctx, ownerID); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("owner's incoming invitations = (%+v, %v), want an empty list", got, err)
	}
}
