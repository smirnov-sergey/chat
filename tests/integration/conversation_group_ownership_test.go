//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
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
	message, _, err := repository.NewConversationMessageStore(db).Create(ctx, group.ID, ownerID, "До передачи владения")
	if err != nil {
		t.Fatal(err)
	}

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
	if err := store.RemoveMember(ctx, group.ID, memberID, memberID); !errors.Is(err, conversation.ErrOwnerCannotLeave) {
		t.Fatalf("new owner leave = %v, want owner cannot leave", err)
	}
	if err := store.RemoveMember(ctx, group.ID, ownerID, ownerID); err != nil {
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
