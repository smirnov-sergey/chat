//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, ids[1:2], createdAt)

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

	err := store.CreateInvitations(ctx, group.ID, ownerID, []int64{recipientID, -1}, createdAt.Add(-time.Hour))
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
	assertGroupInvitationNotification(t, ctx, db, group.ID, recipientID, createdAt)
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
			assertGroupInvitationNotification(t, ctx, db, group.ID, recipientID, createdAt)
		})
	}
}

func TestConversationGroupStoreCreateInvitationsNotifiesOnlyNewInvitees(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	group, err := store.Create(ctx, "Семья", ids[0], nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, created_at)
		VALUES ($1, $2, $3)`, group.ID, ids[1], now); err != nil {
		t.Fatal(err)
	}

	invitedAt := now.Add(time.Hour)
	if err := store.CreateInvitations(ctx, group.ID, ids[0], ids[1:], invitedAt); err != nil {
		t.Fatal(err)
	}
	assertGroupInvitationNotification(t, ctx, db, group.ID, ids[2], invitedAt)
}

func TestConversationGroupStoreCreateRollsBackWhenNotificationFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	group, err := store.Create(ctx, "Семья", ids[0], nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE notifications
		ADD CONSTRAINT reject_invitation_notification CHECK (kind <> 'group_invitation')`); err != nil {
		t.Fatal(err)
	}

	err = store.CreateInvitations(ctx, group.ID, ids[0], ids[1:], now)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_invitation_notification" {
		t.Fatalf("create invitations error = %v, want the notification constraint violation", err)
	}
	failedGroup, err := store.Create(ctx, "Друзья", ids[0], ids[1:], now)
	if failedGroup != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_invitation_notification" {
		t.Fatalf("create group = (%+v, %v), want the notification constraint violation", failedGroup, err)
	}

	assertConversationCounts(t, ctx, db, 1, 0, 1)
	var groups, invitations, notifications int
	err = db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM conversations_group),
		       (SELECT count(*) FROM conversations_group_invitations),
		       (SELECT count(*) FROM notifications)`).Scan(&groups, &invitations, &notifications)
	if err != nil || groups != 1 || invitations != 0 || notifications != 0 {
		t.Fatalf("after rollback = (%d groups, %d invitations, %d notifications, %v), want (1, 0, 0, nil)",
			groups, invitations, notifications, err)
	}
}

func assertGroupInvitationNotification(t *testing.T, ctx context.Context, db *sql.DB, conversationID, recipientID int64, createdAt time.Time) {
	t.Helper()
	var total, matching int
	err := db.QueryRowContext(ctx, `
		SELECT count(*), count(*) FILTER (
			WHERE recipient_user_id = $2 AND kind = 'group_invitation' AND created_at = $3 AND read_at IS NULL
		)
		FROM notifications WHERE conversation_id = $1`, conversationID, recipientID, createdAt).Scan(&total, &matching)
	if err != nil || total != 1 || matching != 1 {
		t.Fatalf("notifications for conversation %d = (%d total, %d matching, %v), want one unread invitation for user %d at %v",
			conversationID, total, matching, err, recipientID, createdAt)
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
		group, err := store.Create(ctx, invitation.name, ownerID, nil, now.Add(-2*time.Hour))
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

func TestConversationGroupStoreRespondToInvitation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	ownerID, firstID, secondID := ids[0], ids[1], ids[2]
	now := time.Now().UTC()
	group, err := store.Create(ctx, "Семья", ownerID, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInvitations(ctx, group.ID, ownerID, ids[1:], now); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name             string
		groupID, actorID int64
		response         conversation.InvitationStatus
		wantMemberIDs    []int64
		wantErr          error
	}{
		{"missing group", group.ID + 1, firstID, conversation.InvitationStatusAccepted, nil, conversation.ErrInvitationNotFound},
		{"owner without invitation", group.ID, ownerID, conversation.InvitationStatusAccepted, nil, conversation.ErrInvitationNotFound},
		{"invalid response", group.ID, firstID, conversation.InvitationStatusPending, nil, conversation.ErrInvalidInvitationResponse},
		{"accept", group.ID, firstID, conversation.InvitationStatusAccepted, []int64{ownerID, firstID}, nil},
		{"accept again", group.ID, firstID, conversation.InvitationStatusAccepted, nil, nil},
		{"decline after accepting", group.ID, firstID, conversation.InvitationStatusDeclined, nil, conversation.ErrInvitationAlreadyAnswered},
		{"decline", group.ID, secondID, conversation.InvitationStatusDeclined, nil, nil},
		{"decline again", group.ID, secondID, conversation.InvitationStatusDeclined, nil, nil},
		{"accept after declining", group.ID, secondID, conversation.InvitationStatusAccepted, nil, conversation.ErrInvitationAlreadyAnswered},
	} {
		memberIDs, err := store.RespondToInvitation(ctx, tt.groupID, tt.actorID, tt.response)
		if !slices.Equal(memberIDs, tt.wantMemberIDs) || !errors.Is(err, tt.wantErr) {
			t.Fatalf("%s: response = (%v, %v), want (%v, %v)", tt.name, memberIDs, err, tt.wantMemberIDs, tt.wantErr)
		}
	}

	assertGroupInvitationStatus(t, ctx, db, group.ID, firstID, conversation.InvitationStatusAccepted)
	assertGroupInvitationStatus(t, ctx, db, group.ID, secondID, conversation.InvitationStatusDeclined)
	if _, err := repo.GetGroupByIDForUser(ctx, group.ID, firstID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetGroupByIDForUser(ctx, group.ID, secondID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("declining user's group access error = %v, want ErrNotFound", err)
	}
	if _, err := store.RemoveMember(ctx, group.ID, firstID, firstID); err != nil {
		t.Fatal(err)
	}
	if memberIDs, err := store.RespondToInvitation(ctx, group.ID, firstID, conversation.InvitationStatusAccepted); err != nil || len(memberIDs) != 0 {
		t.Fatalf("accept after leaving = (%v, %v), want no member IDs and no error", memberIDs, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 1)

	history, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) != 2 || history.Messages[0].Kind != conversation.MessageKindLeftGroup {
		t.Fatalf("group history = %+v, want a leave record followed by one join record", history.Messages)
	}
	message := history.Messages[1]
	if message.Kind != "joined_by_invitation" || message.SenderUserID != firstID ||
		message.ConversationID != group.ID || message.Text != "anna вступил(а) в группу по персональному приглашению" {
		t.Fatalf("unexpected group join record: %+v", message)
	}
}

func TestConversationGroupStoreRespondToInvitationDoesNotRecordExistingMember(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], now)
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_group_invitations (conversation_id, user_id, created_at)
		VALUES ($1, $2, $3)`, group.ID, ids[1], now); err != nil {
		t.Fatal(err)
	}

	store := repository.NewConversationGroupStore(db)
	if memberIDs, err := store.RespondToInvitation(ctx, group.ID, ids[1], conversation.InvitationStatusAccepted); err != nil || len(memberIDs) != 0 {
		t.Fatalf("accept as an existing member = (%v, %v), want no member IDs and no error", memberIDs, err)
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[1], conversation.InvitationStatusAccepted)
	history, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil || len(history.Messages) != 0 {
		t.Fatalf("existing member's group history = (%+v, %v), want empty", history, err)
	}
}

func TestConversationGroupStoreRespondToInvitationRollsBackWhenJoinMessageFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	ownerID, recipientID := ids[0], ids[1]
	group, err := store.Create(ctx, "Семья", ownerID, ids[1:2], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		ALTER TABLE conversations_messages
		ADD CONSTRAINT reject_invitation_join_message CHECK (kind <> 'joined_by_invitation')`); err != nil {
		t.Fatal(err)
	}

	memberIDs, err := store.RespondToInvitation(ctx, group.ID, recipientID, conversation.InvitationStatusAccepted)
	var pgErr *pgconn.PgError
	if len(memberIDs) != 0 || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_invitation_join_message" {
		t.Fatalf("accept invitation = (%v, %v), want no member IDs and a join message constraint violation", memberIDs, err)
	}

	assertGroupInvitationStatus(t, ctx, db, group.ID, recipientID, conversation.InvitationStatusPending)
	assertConversationCounts(t, ctx, db, 1, 0, 1)
	history, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil || len(history.Messages) != 0 {
		t.Fatalf("group history after rollback = (%+v, %v), want empty", history, err)
	}
}

func TestConversationGroupStoreRespondToInvitationAtLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Now().UTC()
	memberIDs := make([]int64, 0, 48)
	for i := 1; i < 49; i++ {
		var userID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, $2, $2) RETURNING id`, fmt.Sprintf("member_%d", i), now).Scan(&userID); err != nil {
			t.Fatal(err)
		}
		memberIDs = append(memberIDs, userID)
	}
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], memberIDs, now)
	if err := store.CreateInvitations(ctx, group.ID, ids[0], ids[1:], now); err != nil {
		t.Fatal(err)
	}

	type result struct {
		userID    int64
		memberIDs []int64
		err       error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, userID := range ids[1:] {
		go func() {
			<-start
			memberIDs, err := store.RespondToInvitation(ctx, group.ID, userID, conversation.InvitationStatusAccepted)
			results <- result{userID: userID, memberIDs: memberIDs, err: err}
		}()
	}
	close(start)

	var acceptedID, pendingID int64
	for range 2 {
		select {
		case got := <-results:
			switch {
			case got.err == nil && len(got.memberIDs) == 50 && slices.Contains(got.memberIDs, got.userID):
				acceptedID = got.userID
			case errors.Is(got.err, conversation.ErrMemberLimit) && len(got.memberIDs) == 0:
				pendingID = got.userID
			default:
				t.Fatalf("unexpected result: %+v", got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if acceptedID == 0 || pendingID == 0 {
		t.Fatalf("accepted user = %d, pending user = %d, want one of each", acceptedID, pendingID)
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, acceptedID, conversation.InvitationStatusAccepted)
	assertGroupInvitationStatus(t, ctx, db, group.ID, pendingID, conversation.InvitationStatusPending)
	assertConversationCounts(t, ctx, db, 1, 0, 50)
	repo := repository.NewConversationRepository(db)
	if _, err := repo.GetGroupByIDForUser(ctx, group.ID, pendingID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("pending user's group access error = %v, want ErrNotFound", err)
	}
	history, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil || len(history.Messages) != 1 || history.Messages[0].SenderUserID != acceptedID ||
		history.Messages[0].Kind != "joined_by_invitation" {
		t.Fatalf("group history = (%+v, %v), want one join record for user %d", history, err, acceptedID)
	}
}

func assertGroupInvitationStatus(t *testing.T, ctx context.Context, db *sql.DB, conversationID, userID int64, want conversation.InvitationStatus) {
	t.Helper()
	var status conversation.InvitationStatus
	err := db.QueryRowContext(ctx, `
		SELECT status FROM conversations_group_invitations
		WHERE conversation_id = $1 AND user_id = $2`, conversationID, userID).Scan(&status)
	if err != nil || status != want {
		t.Fatalf("invitation status for user %d = (%q, %v), want (%q, nil)", userID, status, err, want)
	}
}
