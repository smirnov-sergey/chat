//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func createGroupWithMembers(t *testing.T, ctx context.Context, db *sql.DB, name string, ownerID int64, memberIDs []int64, createdAt time.Time) *conversation.Group {
	t.Helper()
	group, err := repository.NewConversationGroupStore(db).Create(ctx, name, ownerID, nil, createdAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO conversations_members (conversation_id, user_id)
		SELECT $1::bigint, members.user_id FROM unnest($2::bigint[]) AS members(user_id)`, group.ID, memberIDs); err != nil {
		t.Fatal(err)
	}
	return group
}

func TestConversationGroupStoreCreate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	now := time.Date(2026, 11, 24, 12, 0, 0, 123456000, time.UTC)
	inviteeIDs := []int64{ids[1]}
	before := append([]int64(nil), inviteeIDs...)
	first, err := store.Create(ctx, "Семья", ids[0], inviteeIDs, now)
	if err != nil {
		t.Fatal(err)
	}
	if first == nil || first.ID <= 0 || first.Type != conversation.TypeGroup ||
		first.Name != "Семья" || first.OwnerUserID != ids[0] || !first.CreatedAt.Equal(now) {
		t.Fatalf("unexpected group: %+v", first)
	}
	if !reflect.DeepEqual(inviteeIDs, before) {
		t.Fatal("creation must not modify the supplied invitees")
	}
	got, err := repo.GetGroupByIDForUser(ctx, first.ID, ids[0])
	if err != nil || got == nil || got.ID != first.ID || got.Type != first.Type || got.Name != first.Name ||
		got.OwnerUserID != first.OwnerUserID || !got.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("group = (%+v, %v), want %+v", got, err, first)
	}
	common, err := repo.GetByIDForUser(ctx, first.ID, ids[0])
	if err != nil || common == nil || common.ID != first.ID || common.Type != conversation.TypeGroup {
		t.Fatalf("common lookup = (%+v, %v)", common, err)
	}
	ownerList, err := listRepositoryConversations(ctx, repo, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, ownerList, &first.Conversation)
	for _, pair := range [][2]int64{{first.ID, ids[1]}, {first.ID, ids[2]}, {-1, ids[0]}} {
		got, err := repo.GetGroupByIDForUser(ctx, pair[0], pair[1])
		if got != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("lookup = (%+v, %v), want nil and not found", got, err)
		}
	}
	list, err := listRepositoryConversations(ctx, repo, ids[2])
	if err != nil || len(list) != 0 {
		t.Fatalf("outsider list = (%+v, %v), want empty list", list, err)
	}
	invitations, err := repo.ListPendingGroupInvitations(ctx, ids[1])
	if err != nil || len(invitations) != 1 || invitations[0].ConversationID != first.ID || invitations[0].GroupName != first.Name ||
		!invitations[0].CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("pending invitations = (%+v, %v), want invitation to the first group", invitations, err)
	}
	assertGroupInvitationNotification(t, ctx, db, first.ID, ids[1], now)
	second, err := store.Create(ctx, "Семья", ids[0], inviteeIDs, now)
	if err != nil || second == nil || second.ID == first.ID {
		t.Fatalf("repeat creation = (%+v, %v), want a new group", second, err)
	}
	assertConversationCounts(t, ctx, db, 2, 0, 2)
	var groups int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_group").Scan(&groups); err != nil {
		t.Fatal(err)
	}
	if groups != 2 {
		t.Fatalf("group count = %d, want 2", groups)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetGroupByIDForUser(ctx, personal.ID, ids[0]); got != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("personal lookup = (%+v, %v), want nil and not found", got, err)
	}
}

func TestConversationGroupStoreRename(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], now)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[2], now)
	if err != nil {
		t.Fatal(err)
	}
	const newName = "Друзья"
	for _, tt := range []struct {
		name             string
		groupID, actorID int64
		want             error
	}{
		{"member", group.ID, ids[1], conversation.ErrOwnerRequired},
		{"outsider", group.ID, ids[2], conversation.ErrNotFound},
		{"direct conversation", direct.ID, ids[0], conversation.ErrNotFound},
		{"missing group", direct.ID + 1, ids[0], conversation.ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.Rename(ctx, tt.groupID, tt.actorID, newName)
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("rename = (%+v, %v), want (nil, %v)", got, err, tt.want)
			}
		})
	}
	unchanged, err := repo.GetGroupByIDForUser(ctx, group.ID, ids[0])
	if err != nil || unchanged == nil || unchanged.Name != group.Name {
		t.Fatalf("group after rejected renames = (%+v, %v), want original name %q", unchanged, err, group.Name)
	}

	renamed, err := store.Rename(ctx, group.ID, ids[0], newName)
	if err != nil || renamed == nil || renamed.Group == nil || renamed.Group.ID != group.ID || renamed.Group.Type != group.Type ||
		renamed.Group.OwnerUserID != group.OwnerUserID || renamed.Group.Name != newName || !renamed.Group.CreatedAt.Equal(group.CreatedAt) ||
		!slices.Equal(renamed.UserIDs, ids[:2]) {
		t.Fatalf("rename = (%+v, %v), want updated name and member IDs %v", renamed, err, ids[:2])
	}
	list, err := listRepositoryConversations(ctx, repo, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, list, &group.Conversation)
	if list[0].Title != newName {
		t.Fatalf("member's list title = %q, want %q", list[0].Title, newName)
	}

	repeated, err := store.Rename(ctx, group.ID, ids[0], newName)
	if err != nil || repeated == nil || repeated.Group == nil || *repeated.Group != *renamed.Group || len(repeated.UserIDs) != 0 {
		t.Fatalf("repeated rename = (%+v, %v), want unchanged group without member IDs", repeated, err)
	}
}

func TestConversationGroupStoreRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	for _, tt := range []struct {
		name       string
		ownerID    int64
		inviteeIDs []int64
	}{
		{"unknown invitee", ids[0], []int64{ids[1], -1}},
		{"unknown owner", -1, []int64{ids[1]}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.Create(ctx, "Семья", tt.ownerID, tt.inviteeIDs, time.Now().UTC())
			var pgErr *pgconn.PgError
			if got != nil || !errors.As(err, &pgErr) || pgErr.Code != "23503" {
				t.Fatalf("creation = (%+v, %v), want foreign key violation", got, err)
			}
			assertConversationCounts(t, ctx, db, 0, 0, 0)
			var groups, invitations int
			if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM conversations_group),
				(SELECT count(*) FROM conversations_group_invitations)`).Scan(&groups, &invitations); err != nil {
				t.Fatal(err)
			}
			if groups != 0 || invitations != 0 {
				t.Fatalf("failed creation left %d groups and %d invitations", groups, invitations)
			}
		})
	}
}

func TestConversationGroupErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	canceled, stop := context.WithCancel(ctx)
	stop()
	got, err := store.Create(canceled, "Семья", ids[0], ids[1:2], time.Now().UTC())
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("creation = (%+v, %v), want nil and context.Canceled", got, err)
	}
	got, err = repo.GetGroupByIDForUser(canceled, 1, ids[0])
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("lookup = (%+v, %v), want nil and context.Canceled", got, err)
	}
	assertConversationCounts(t, ctx, db, 0, 0, 0)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetGroupByIDForUser(ctx, 1, ids[0])
	if got != nil || err == nil || errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("lookup = (%+v, %v), want storage error", got, err)
	}
	got, err = store.Create(ctx, "Семья", ids[0], ids[1:2], time.Now().UTC())
	if got != nil || err == nil {
		t.Fatalf("creation = (%+v, %v), want storage error", got, err)
	}
}
