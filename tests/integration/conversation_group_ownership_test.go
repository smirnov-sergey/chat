//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationGroupStoreTransferOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	ownerID, memberID, outsiderID := ids[0], ids[1], ids[2]
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, ids[1:2], now)
	if err := store.CreateInvitations(ctx, group.ID, ownerID, []int64{outsiderID}, now); err != nil {
		t.Fatal(err)
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ownerID, memberID, now)
	if err != nil {
		t.Fatal(err)
	}
	messageResult, err := repository.NewConversationMessageStore(db).Create(ctx, group.ID, ownerID, "До передачи владения", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	message := messageResult.Message

	for _, tt := range []struct {
		name                   string
		groupID, actor, target int64
		want                   error
	}{
		{"member", group.ID, memberID, memberID, conversation.ErrOwnerRequired},
		{"outsider actor", group.ID, outsiderID, memberID, conversation.ErrNotFound},
		{"pending invitee", group.ID, ownerID, outsiderID, conversation.ErrNotFound},
		{"direct conversation", direct.ID, ownerID, memberID, conversation.ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.TransferOwnership(ctx, tt.groupID, tt.actor, tt.target)
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("transfer = (%+v, %v), want (nil, %v)", got, err, tt.want)
			}
		})
	}

	unchanged, err := store.TransferOwnership(ctx, group.ID, ownerID, ownerID)
	if err != nil || unchanged == nil || unchanged.ID != group.ID || unchanged.OwnerUserID != ownerID {
		t.Fatalf("transfer to self = (%+v, %v), want original owner %d", unchanged, err, ownerID)
	}
	transferred, err := store.TransferOwnership(ctx, group.ID, ownerID, memberID)
	if err != nil || transferred == nil || transferred.ID != group.ID || transferred.Type != group.Type ||
		transferred.OwnerUserID != memberID || transferred.Name != group.Name || !transferred.CreatedAt.Equal(group.CreatedAt) {
		t.Fatalf("transfer = (%+v, %v), want original group with owner %d", transferred, err, memberID)
	}
	for _, userID := range []int64{ownerID, memberID} {
		got, err := repo.GetGroupByIDForUser(ctx, group.ID, userID)
		if err != nil || got == nil || got.OwnerUserID != memberID {
			t.Fatalf("group for user %d = (%+v, %v), want new owner %d", userID, got, err, memberID)
		}
	}
	if got, err := store.TransferOwnership(ctx, group.ID, ownerID, memberID); got != nil || !errors.Is(err, conversation.ErrOwnerRequired) {
		t.Fatalf("repeat by former owner = (%+v, %v), want owner required", got, err)
	}
	if _, err := store.RemoveMember(ctx, group.ID, memberID, memberID); !errors.Is(err, conversation.ErrOwnerCannotLeave) {
		t.Fatalf("new owner leave = %v, want owner cannot leave", err)
	}
	if _, err := store.RemoveMember(ctx, group.ID, ownerID, ownerID); err != nil {
		t.Fatalf("former owner leave = %v, want success", err)
	}
	assertConversationMessage(t, ctx, db, *message)
}

func TestConversationGroupStoreTransferOwnershipRechecksMembershipAfterWaiting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
	store := repository.NewConversationGroupStore(db)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.QueryRowContext(ctx, `
		SELECT pg_backend_pid() FROM conversations WHERE id = $1 FOR NO KEY UPDATE`, group.ID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`, group.ID, ids[1]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		got, err := store.TransferOwnership(ctx, group.ID, ids[0], ids[1])
		if got != nil {
			done <- errors.New("transfer returned a group for the former member")
			return
		}
		done <- err
	}()
	waitForConversationLock(t, ctx, db, pid)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("transfer after membership removal = %v, want not found", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	got, err := repository.NewConversationRepository(db).GetGroupByIDForUser(ctx, group.ID, ids[0])
	if err != nil || got == nil || got.OwnerUserID != ids[0] {
		t.Fatalf("group = (%+v, %v), want original owner %d", got, err, ids[0])
	}
}

func TestConversationGroupStoreTransferOwnershipNotifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	ownerID, memberID := ids[0], ids[1]
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, ids[1:2], time.Now().UTC())
	store := repository.NewConversationGroupStore(db)
	notifications := repository.NewNotificationRepository(db)

	for _, transfer := range [][2]int64{
		{ownerID, ownerID},
		{ownerID, memberID},
		{memberID, memberID},
		{memberID, ownerID},
		{ownerID, memberID},
	} {
		if _, err := store.TransferOwnership(ctx, group.ID, transfer[0], transfer[1]); err != nil {
			t.Fatalf("transfer from %d to %d: %v", transfer[0], transfer[1], err)
		}
	}

	for _, tt := range []struct {
		userID int64
		count  int
	}{
		{ownerID, 1},
		{memberID, 2},
		{ids[2], 0},
	} {
		items := listTestNotifications(t, ctx, notifications, tt.userID)
		if len(items) != tt.count {
			t.Fatalf("notifications for user %d = %+v, want %d", tt.userID, items, tt.count)
		}
		for _, item := range items {
			if item.ConversationID != group.ID || item.Kind != "group_transfer_ownership" ||
				item.ReadAt != nil || item.CreatedAt.IsZero() || item.ConversationMessageID != nil {
				t.Fatalf("notification for user %d = %+v, want an unread ownership transfer for group %d", tt.userID, item, group.ID)
			}
		}
	}
}

func TestConversationGroupStoreTransferOwnershipRollsBackWhenNotificationFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE notifications
		ADD CONSTRAINT reject_ownership_notification CHECK (kind <> 'group_transfer_ownership')`); err != nil {
		t.Fatal(err)
	}

	got, err := repository.NewConversationGroupStore(db).TransferOwnership(ctx, group.ID, ids[0], ids[1])
	var pgErr *pgconn.PgError
	if got != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_ownership_notification" {
		t.Fatalf("transfer = (%+v, %v), want the notification constraint violation", got, err)
	}
	stored, err := repository.NewConversationRepository(db).GetGroupByIDForUser(ctx, group.ID, ids[0])
	if err != nil || stored == nil || stored.OwnerUserID != ids[0] {
		t.Fatalf("group after rollback = (%+v, %v), want original owner %d", stored, err, ids[0])
	}
	items := listTestNotifications(t, ctx, repository.NewNotificationRepository(db), ids[1])
	if len(items) != 0 {
		t.Fatalf("notifications after rollback = %+v, want an empty list", items)
	}
}
