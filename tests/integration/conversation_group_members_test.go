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

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationGroupStoreRemoveMember(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	db, ids := conversationTestDB(t, ctx)
	ownerID, memberID, outsiderID := ids[0], ids[1], ids[2]
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	messageStore := repository.NewConversationMessageStore(db)
	history := service.NewConversationMessageService(repo, repository.NewConversationMessageRepository(db), nil, messageStore, nil, nil, 0, nil)

	group := createGroupWithMembers(t, ctx, db, "Team", ownerID, ids[1:2], time.Now().UTC())
	created, err := messageStore.Create(ctx, group.ID, memberID, "Before leaving", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if created == nil || !slices.Equal(created.UserIDs, ids[:2]) {
		t.Fatalf("members before leaving = %v, want %v", created, ids[:2])
	}
	message := created.Message

	if _, err := store.RemoveMember(ctx, group.ID, ownerID, ownerID); !errors.Is(err, conversation.ErrOwnerCannotLeave) {
		t.Fatalf("owner leave: got %v, want ErrOwnerCannotLeave", err)
	}
	if _, err := store.RemoveMember(ctx, group.ID, outsiderID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("outsider removal: got %v, want ErrNotFound", err)
	}
	if _, err := store.RemoveMember(ctx, group.ID, memberID, ownerID); !errors.Is(err, conversation.ErrOwnerRequired) {
		t.Fatalf("non-owner removal: got %v, want ErrOwnerRequired", err)
	}

	if remaining, err := store.RemoveMember(ctx, group.ID, memberID, memberID); err != nil || !slices.Equal(remaining, []int64{ownerID}) {
		t.Fatalf("leave = (%v, %v), want remaining member %d", remaining, err, ownerID)
	}
	if _, err := store.RemoveMember(ctx, group.ID, memberID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("repeated leave: got %v, want ErrNotFound", err)
	}

	if _, err := repo.GetByIDForUser(ctx, group.ID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("read group after leaving: got %v, want ErrNotFound", err)
	}
	items, err := listRepositoryConversations(ctx, repo, memberID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("conversations after leaving: got %d, want 0", len(items))
	}
	if _, err := history.List(ctx, group.ID, memberID, nil); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("read history after leaving: got %v, want ErrNotFound", err)
	}
	if _, err := messageStore.Create(ctx, group.ID, memberID, "After leaving", newTestClientMessageID(t), nil); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("send after leaving: got %v, want ErrNotFound", err)
	}

	page, err := history.List(ctx, group.ID, ownerID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 2 || page.Messages[1].ID != message.ID {
		t.Fatalf("owner history after member left: got %+v, want a leave record followed by message %d", page.Messages, message.ID)
	}
	leaveRecord := page.Messages[0]
	if leaveRecord.Kind != conversation.MessageKindLeftGroup || leaveRecord.SenderUserID != memberID ||
		leaveRecord.ConversationID != group.ID || leaveRecord.Text != "anna вышел(а) из группы" {
		t.Fatalf("unexpected group leave record: %+v", leaveRecord)
	}

	if err := store.CreateInvitations(ctx, group.ID, ownerID, []int64{memberID}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if memberIDs, err := store.RespondToInvitation(ctx, group.ID, memberID, conversation.InvitationStatusAccepted); err != nil || !slices.Equal(memberIDs, ids[:2]) {
		t.Fatalf("accept invitation = (%v, %v), want members %v", memberIDs, err, ids[:2])
	}
	if remaining, err := store.RemoveMember(ctx, group.ID, ownerID, memberID); err != nil || !slices.Equal(remaining, []int64{ownerID}) {
		t.Fatalf("owner removal = (%v, %v), want remaining member %d", remaining, err, ownerID)
	}
	if _, err := store.RemoveMember(ctx, group.ID, ownerID, memberID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("repeated removal: got %v, want ErrNotFound", err)
	}
	if _, err := history.List(ctx, group.ID, memberID, nil); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("read history after removal: got %v, want ErrNotFound", err)
	}
	page, err = history.List(ctx, group.ID, ownerID, nil)
	if err != nil || len(page.Messages) != 4 || page.Messages[1].Kind != conversation.MessageKindJoinedByInvitation ||
		page.Messages[2].ID != leaveRecord.ID || page.Messages[3].ID != message.ID {
		t.Fatalf("owner history after removal = (%+v, %v), want one removal record before existing messages", page, err)
	}
	removalRecord := page.Messages[0]
	if removalRecord.Kind != conversation.MessageKindRemovedFromGroup || removalRecord.SenderUserID != ownerID ||
		removalRecord.ConversationID != group.ID || removalRecord.Text != "ivan исключил(а) anna из группы" {
		t.Fatalf("unexpected group removal record: %+v", removalRecord)
	}
	created, err = messageStore.Create(ctx, group.ID, ownerID, "After removal", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if created == nil || !slices.Equal(created.UserIDs, ids[:1]) {
		t.Fatalf("members after removal = %v, want %v", created, ids[:1])
	}
}

func TestConversationGroupStoreRemoveMemberRollsBackWhenSystemMessageFails(t *testing.T) {
	for _, tt := range []struct {
		name       string
		actorIndex int
	}{
		{name: "voluntary leave", actorIndex: 1},
		{name: "owner removes a member", actorIndex: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db, ids := conversationTestDB(t, ctx)
			group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], time.Now().UTC())
			if _, err := db.ExecContext(ctx, `
				ALTER TABLE conversations_messages
				ADD CONSTRAINT reject_member_removal_message CHECK (kind NOT IN ('left_group', 'removed_from_group'))`); err != nil {
				t.Fatal(err)
			}

			remaining, err := repository.NewConversationGroupStore(db).RemoveMember(ctx, group.ID, ids[tt.actorIndex], ids[1])
			var pgErr *pgconn.PgError
			if len(remaining) != 0 || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_member_removal_message" {
				t.Fatalf("remove member = (%v, %v), want no recipients and a system message constraint violation", remaining, err)
			}
			if _, err := repository.NewConversationRepository(db).GetGroupByIDForUser(ctx, group.ID, ids[1]); err != nil {
				t.Fatalf("member's access after rollback = %v, want access", err)
			}
			page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
			if err != nil || len(page.Messages) != 0 {
				t.Fatalf("group history after rollback = (%+v, %v), want empty", page, err)
			}
		})
	}
}
