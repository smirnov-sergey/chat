//go:build integration

package integration_test

import (
	"context"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func TestNotificationRepositoryListByRecipient(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	ownerID, recipientID, otherRecipientID := userIDs[0], userIDs[1], userIDs[2]
	groups := repository.NewConversationGroupStore(db)
	notifications := repository.NewNotificationRepository(db)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	first, err := groups.Create(ctx, "Семья", ownerID, []int64{recipientID}, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := groups.Create(ctx, "Друзья", ownerID, []int64{recipientID, otherRecipientID}, now)
	if err != nil {
		t.Fatal(err)
	}
	olderAt := now.Add(-time.Hour)
	older, err := groups.Create(ctx, "Работа", ownerID, []int64{recipientID}, olderAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := groups.RespondToInvitation(ctx, first.ID, recipientID, conversation.InvitationStatusDeclined); err != nil {
		t.Fatal(err)
	}
	readAt := now.Add(time.Minute)
	if _, err := db.ExecContext(ctx, `
		UPDATE notifications SET read_at = $3
		WHERE conversation_id = $1 AND recipient_user_id = $2`, first.ID, recipientID, readAt); err != nil {
		t.Fatal(err)
	}

	got, err := notifications.ListByRecipient(ctx, recipientID)
	if err != nil || len(got) != 3 {
		t.Fatalf("recipient notifications = (%+v, %v), want 3 rows", got, err)
	}
	for i, want := range []struct {
		conversationID int64
		createdAt      time.Time
	}{
		{second.ID, now},
		{first.ID, now},
		{older.ID, olderAt},
	} {
		item := got[i]
		if item.ID <= 0 || item.ConversationID != want.conversationID ||
			item.Kind != "group_invitation" || !item.CreatedAt.Equal(want.createdAt) {
			t.Fatalf("notification %d = %+v, want invitation to conversation %d at %v", i, item, want.conversationID, want.createdAt)
		}
	}
	if got[0].ID <= got[1].ID || got[0].ReadAt != nil || got[1].ReadAt == nil ||
		!got[1].ReadAt.Equal(readAt) || got[2].ReadAt != nil {
		t.Fatalf("unexpected notification order or read timestamps: %+v", got)
	}

	other, err := notifications.ListByRecipient(ctx, otherRecipientID)
	if err != nil || len(other) != 1 || other[0].ConversationID != second.ID || other[0].ID == got[0].ID {
		t.Fatalf("other recipient notifications = (%+v, %v), want their own invitation to conversation %d", other, err, second.ID)
	}
	empty, err := notifications.ListByRecipient(ctx, ownerID)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("owner notifications = (%+v, %v), want an empty list", empty, err)
	}
}
