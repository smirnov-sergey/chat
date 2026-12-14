//go:build integration

package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/model/notification"
	"chat/internal/repository"
)

func listTestNotifications(t *testing.T, ctx context.Context, repo *repository.NotificationRepository, userID int64) []notification.Notification {
	t.Helper()
	page, err := repo.ListPageByRecipient(ctx, userID, nil)
	if err != nil {
		t.Fatalf("list notifications for user %d: %v", userID, err)
	}
	if page.NextCursor != nil {
		t.Fatalf("expected all notifications for user %d to fit on one page", userID)
	}
	return page.Notifications
}

func TestNotificationRepositoryListPageContents(t *testing.T) {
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

	got := listTestNotifications(t, ctx, notifications, recipientID)
	if len(got) != 3 {
		t.Fatalf("recipient notifications = %+v, want 3 rows", got)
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
			item.Kind != "group_invitation" || !item.CreatedAt.Equal(want.createdAt) || item.ConversationMessageID != nil {
			t.Fatalf("notification %d = %+v, want invitation to conversation %d at %v", i, item, want.conversationID, want.createdAt)
		}
	}
	if got[0].ID <= got[1].ID || got[0].ReadAt != nil || got[1].ReadAt == nil ||
		!got[1].ReadAt.Equal(readAt) || got[2].ReadAt != nil {
		t.Fatalf("unexpected notification order or read timestamps: %+v", got)
	}

	other := listTestNotifications(t, ctx, notifications, otherRecipientID)
	if len(other) != 1 || other[0].ConversationID != second.ID || other[0].ID == got[0].ID {
		t.Fatalf("other recipient notifications = %+v, want their own invitation to conversation %d", other, second.ID)
	}
	empty := listTestNotifications(t, ctx, notifications, ownerID)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("owner notifications = %+v, want an empty list", empty)
	}
}

func TestNotificationRepositoryListPageByRecipient(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	ownerID, recipientID, otherRecipientID := userIDs[0], userIDs[1], userIDs[2]
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	group, err := repository.NewConversationGroupStore(db).Create(ctx, "Семья", ownerID, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewNotificationRepository(db)
	addNotification := func(userID int64, createdAt time.Time) int64 {
		t.Helper()
		var id int64
		err := db.QueryRowContext(ctx, `
			INSERT INTO notifications (conversation_id, recipient_user_id, kind, created_at)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			group.ID, userID, notification.KindGroupTransferOwnership, createdAt).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	var firstIDs [50]int64
	for i := range firstIDs {
		firstIDs[i] = addNotification(recipientID, now)
	}
	page, err := repo.ListPageByRecipient(ctx, recipientID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Notifications) != len(firstIDs) || page.NextCursor != nil {
		t.Fatalf("page with exactly 50 notifications = %+v, want no continuation", page)
	}

	newestAtSameTime := addNotification(recipientID, now)
	olderAt := now.Add(-time.Hour)
	olderID := addNotification(recipientID, olderAt)
	addNotification(otherRecipientID, now)
	page, err = repo.ListPageByRecipient(ctx, recipientID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Notifications) != len(firstIDs) || page.NextCursor == nil ||
		page.NextCursor.ID != firstIDs[1] || !page.NextCursor.CreatedAt.Equal(now) {
		t.Fatalf("first page = %+v, want cursor at notification %d", page, firstIDs[1])
	}
	if page.Notifications[0].ID != newestAtSameTime {
		t.Fatalf("first notification = %d, want %d", page.Notifications[0].ID, newestAtSameTime)
	}
	for i, item := range page.Notifications[1:] {
		want := firstIDs[len(firstIDs)-1-i]
		if item.ID != want {
			t.Fatalf("notification %d = %d, want %d", i+1, item.ID, want)
		}
	}

	addNotification(recipientID, now.Add(time.Hour))
	next, err := repo.ListPageByRecipient(ctx, recipientID, page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Notifications) != 2 || next.Notifications[0].ID != firstIDs[0] ||
		next.Notifications[1].ID != olderID || next.NextCursor != nil {
		t.Fatalf("second page = %+v, want notifications %d and %d without continuation", next, firstIDs[0], olderID)
	}

	empty, err := repo.ListPageByRecipient(ctx, ownerID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Notifications == nil || len(empty.Notifications) != 0 || empty.NextCursor != nil {
		t.Fatalf("owner's page = %+v, want an empty notification list", empty)
	}
}

func TestNotificationRepositoryMarkRead(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	ownerID, recipientID, otherRecipientID := userIDs[0], userIDs[1], userIDs[2]
	groups := repository.NewConversationGroupStore(db)
	notifications := repository.NewNotificationRepository(db)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	group, err := groups.Create(ctx, "Семья", ownerID, []int64{recipientID, otherRecipientID}, now)
	if err != nil {
		t.Fatal(err)
	}
	items := listTestNotifications(t, ctx, notifications, recipientID)
	if len(items) != 1 || items[0].ReadAt != nil {
		t.Fatalf("recipient notifications = %+v, want one unread notification", items)
	}
	notificationID := items[0].ID
	firstReadAt := now.Add(time.Minute)

	if err := notifications.MarkRead(ctx, otherRecipientID, notificationID, now); !errors.Is(err, notification.ErrNotFound) {
		t.Fatalf("mark another recipient's notification error = %v, want ErrNotFound", err)
	}
	if err := notifications.MarkRead(ctx, recipientID, -1, now); !errors.Is(err, notification.ErrNotFound) {
		t.Fatalf("mark missing notification error = %v, want ErrNotFound", err)
	}
	if err := notifications.MarkRead(ctx, recipientID, notificationID, firstReadAt); err != nil {
		t.Fatal(err)
	}
	if err := notifications.MarkRead(ctx, recipientID, notificationID, firstReadAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	items = listTestNotifications(t, ctx, notifications, recipientID)
	if len(items) != 1 || items[0].ReadAt == nil || !items[0].ReadAt.Equal(firstReadAt) {
		t.Fatalf("recipient notifications = %+v, want first read time %v", items, firstReadAt)
	}
	otherItems := listTestNotifications(t, ctx, notifications, otherRecipientID)
	if len(otherItems) != 1 || otherItems[0].ReadAt != nil {
		t.Fatalf("other recipient notifications = %+v, want one unread notification", otherItems)
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, recipientID, conversation.InvitationStatusPending)
}

func TestNotificationRepositoryCreateMentionNotifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, userIDs := conversationTestDB(t, ctx)
	ownerID, recipientID, outsiderID := userIDs[0], userIDs[1], userIDs[2]
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, userIDs[1:2], now)
	groups := repository.NewConversationGroupStore(db)
	if err := groups.CreateInvitations(ctx, group.ID, ownerID, []int64{outsiderID}, now); err != nil {
		t.Fatal(err)
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ownerID, recipientID, now)
	if err != nil {
		t.Fatal(err)
	}

	messages := repository.NewConversationMessageStore(db)
	createMessage := func(conversationID int64) *conversation.Message {
		t.Helper()
		message, _, err := messages.Create(ctx, conversationID, ownerID, "@ivan @anna @anna @oleg @unknown")
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	first := createMessage(group.ID)
	second := createMessage(group.ID)
	directMessage := createMessage(direct.ID)

	notifications := repository.NewNotificationRepository(db)
	usernames := []string{"ivan", "anna", "anna", "oleg", "unknown"}
	for _, message := range []*conversation.Message{first, first, second, directMessage} {
		if err := notifications.CreateMentionNotifications(ctx, message.ConversationID, message.ID, usernames); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := db.QueryContext(ctx, `
		SELECT conversation_id, conversation_message_id, recipient_user_id, created_at
		FROM notifications WHERE kind = $1
		ORDER BY conversation_message_id`, notification.KindUserMention)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for _, message := range []*conversation.Message{first, second} {
		if !rows.Next() {
			t.Fatalf("no notification for message %d: %v", message.ID, rows.Err())
		}
		var conversationID, messageID, userID int64
		var createdAt time.Time
		if err := rows.Scan(&conversationID, &messageID, &userID, &createdAt); err != nil {
			t.Fatal(err)
		}
		if conversationID != group.ID || messageID != message.ID || userID != recipientID || !createdAt.Equal(message.CreatedAt) {
			t.Fatalf("notification = (conversation %d, message %d, user %d, time %v), want (%d, %d, %d, %v)",
				conversationID, messageID, userID, createdAt, group.ID, message.ID, recipientID, message.CreatedAt)
		}
	}
	if rows.Next() {
		t.Fatal("unexpected extra mention notification")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
