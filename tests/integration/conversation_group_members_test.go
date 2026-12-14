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
	"chat/internal/service"
)

func TestConversationGroupStoreRemoveMember(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	db, ids := conversationTestDB(t, ctx)
	ownerID, memberID, outsiderID := ids[0], ids[1], ids[2]
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	messageStore := repository.NewConversationMessageStore(db)
	history := service.NewConversationMessageService(repo, repository.NewConversationMessageRepository(db), messageStore, nil)

	group := createGroupWithMembers(t, ctx, db, "Team", ownerID, ids[1:2], time.Now().UTC())
	message, userIDs, err := messageStore.Create(ctx, group.ID, memberID, "Before leaving")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(userIDs, ids[:2]) {
		t.Fatalf("members before leaving = %v, want %v", userIDs, ids[:2])
	}

	if err := store.RemoveMember(ctx, group.ID, ownerID, ownerID); !errors.Is(err, conversation.ErrOwnerCannotLeave) {
		t.Fatalf("owner leave: got %v, want ErrOwnerCannotLeave", err)
	}
	if err := store.RemoveMember(ctx, group.ID, outsiderID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("outsider removal: got %v, want ErrNotFound", err)
	}
	if err := store.RemoveMember(ctx, group.ID, memberID, ownerID); !errors.Is(err, conversation.ErrOwnerRequired) {
		t.Fatalf("non-owner removal: got %v, want ErrOwnerRequired", err)
	}

	if err := store.RemoveMember(ctx, group.ID, memberID, memberID); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveMember(ctx, group.ID, memberID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("repeated leave: got %v, want ErrNotFound", err)
	}

	if _, err := repo.GetByIDForUser(ctx, group.ID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("read group after leaving: got %v, want ErrNotFound", err)
	}
	items, err := repo.ListByUser(ctx, memberID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("conversations after leaving: got %d, want 0", len(items))
	}
	if _, err := history.List(ctx, group.ID, memberID, nil); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("read history after leaving: got %v, want ErrNotFound", err)
	}
	if _, _, err := messageStore.Create(ctx, group.ID, memberID, "After leaving"); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("send after leaving: got %v, want ErrNotFound", err)
	}

	page, err := history.List(ctx, group.ID, ownerID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != message.ID {
		t.Fatalf("owner history after member left: got %+v, want message %d", page.Messages, message.ID)
	}

	if err := store.CreateInvitations(ctx, group.ID, ownerID, []int64{memberID}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if memberIDs, err := store.RespondToInvitation(ctx, group.ID, memberID, conversation.InvitationStatusAccepted); err != nil || !slices.Equal(memberIDs, ids[:2]) {
		t.Fatalf("accept invitation = (%v, %v), want members %v", memberIDs, err, ids[:2])
	}
	if err := store.RemoveMember(ctx, group.ID, ownerID, memberID); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveMember(ctx, group.ID, ownerID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("repeated removal: got %v, want ErrNotFound", err)
	}
	if _, err := history.List(ctx, group.ID, memberID, nil); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("read history after removal: got %v, want ErrNotFound", err)
	}
	_, userIDs, err = messageStore.Create(ctx, group.ID, ownerID, "After removal")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(userIDs, ids[:1]) {
		t.Fatalf("members after removal = %v, want %v", userIDs, ids[:1])
	}
}
