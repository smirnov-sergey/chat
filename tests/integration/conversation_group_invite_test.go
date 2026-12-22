//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationGroupStoreSetInviteTokenHash(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], now)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	assertHash := func(t *testing.T, want []byte) {
		t.Helper()
		var got []byte
		err := db.QueryRowContext(ctx, "SELECT invite_token_hash FROM conversations_group WHERE conversation_id = $1", group.ID).Scan(&got)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("unexpected stored invite hash, error = %v", err)
		}
	}

	initialHash := sha256.Sum256([]byte("initial invite"))
	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], initialHash[:]); err != nil {
		t.Fatal(err)
	}
	assertHash(t, initialHash[:])

	nextHash := sha256.Sum256([]byte("replacement invite"))
	for _, tt := range []struct {
		name             string
		groupID, actorID int64
		want             error
	}{
		{"member", group.ID, ids[1], conversation.ErrOwnerRequired},
		{"outsider", group.ID, ids[2], conversation.ErrNotFound},
		{"direct conversation", direct.ID, ids[0], conversation.ErrNotFound},
		{"missing group", -1, ids[0], conversation.ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, hash := range [][]byte{nextHash[:], nil} {
				if err := store.SetInviteTokenHash(ctx, tt.groupID, tt.actorID, hash); !errors.Is(err, tt.want) {
					t.Fatalf("set invite hash error = %v, want %v", err, tt.want)
				}
				assertHash(t, initialHash[:])
			}
		})
	}

	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], nextHash[:]); err != nil {
		t.Fatal(err)
	}
	assertHash(t, nextHash[:])
	for range 2 {
		if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], nil); err != nil {
			t.Fatal(err)
		}
		assertHash(t, nil)
	}
}

func TestConversationGroupStoreJoinByInvite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Now().UTC()
	group, err := store.Create(ctx, "Семья", ids[0], nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInvitations(ctx, group.ID, ids[0], ids[1:], now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RespondToInvitation(ctx, group.ID, ids[2], conversation.InvitationStatusDeclined); err != nil {
		t.Fatal(err)
	}

	firstHash := sha256.Sum256([]byte("previous invite"))
	activeHash := sha256.Sum256([]byte("active invite"))
	for _, hash := range [][]byte{firstHash[:], activeHash[:]} {
		if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], hash); err != nil {
			t.Fatal(err)
		}
	}
	if got, members, err := store.JoinByInvite(ctx, ids[1], firstHash[:]); got != nil || len(members) != 0 || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("join by replaced invite = (%+v, %v, %v), want not found", got, members, err)
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[1], conversation.InvitationStatusPending)

	for i, userID := range ids[1:] {
		got, members, err := store.JoinByInvite(ctx, userID, activeHash[:])
		if err != nil || !slices.Equal(members, ids[:i+2]) || got == nil || got.ID != group.ID {
			t.Fatalf("first join = (%+v, %v, %v), want the group and members %v", got, members, err, ids[:i+2])
		}
		got, members, err = store.JoinByInvite(ctx, userID, activeHash[:])
		if err != nil || len(members) != 0 || got == nil || got.ID != group.ID {
			t.Fatalf("repeated join = (%+v, %v, %v), want the existing membership", got, members, err)
		}
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[1], conversation.InvitationStatusAccepted)
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[2], conversation.InvitationStatusDeclined)
	if _, err := store.RemoveMember(ctx, group.ID, ids[1], ids[1]); err != nil {
		t.Fatal(err)
	}
	if got, members, err := store.JoinByInvite(ctx, ids[1], activeHash[:]); err != nil || got == nil || got.ID != group.ID || !slices.Equal(members, ids[:]) {
		t.Fatalf("rejoin = (%+v, %v, %v), want group and members %v", got, members, err, ids)
	}
	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], nil); err != nil {
		t.Fatal(err)
	}
	if got, members, err := store.JoinByInvite(ctx, ids[1], activeHash[:]); got != nil || len(members) != 0 || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("join by revoked invite = (%+v, %v, %v), want not found", got, members, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 3)
	page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 4 {
		t.Fatalf("history = %+v, want three join records and one leave record", page.Messages)
	}
	for i, want := range []struct {
		kind   conversation.MessageKind
		sender int64
		text   string
	}{
		{conversation.MessageKindJoinedByLink, ids[1], "anna вступил(а) в группу по ссылке-приглашению"},
		{conversation.MessageKindLeftGroup, ids[1], "anna вышел(а) из группы"},
		{conversation.MessageKindJoinedByLink, ids[2], "oleg вступил(а) в группу по ссылке-приглашению"},
		{conversation.MessageKindJoinedByLink, ids[1], "anna вступил(а) в группу по ссылке-приглашению"},
	} {
		message := page.Messages[i]
		if message.Kind != want.kind || message.SenderUserID != want.sender || message.Text != want.text {
			t.Fatalf("unexpected group system record: %+v, want %+v", message, want)
		}
	}
}

func TestConversationGroupStoreJoinByInviteRollsBackWhenMessageFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Now().UTC()
	group, err := store.Create(ctx, "Семья", ids[0], ids[1:2], now)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("group invite"))
	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], hash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE conversations_messages
		ADD CONSTRAINT reject_join_record CHECK (kind <> 'joined_by_link')`); err != nil {
		t.Fatal(err)
	}
	got, members, err := store.JoinByInvite(ctx, ids[1], hash[:])
	var pgErr *pgconn.PgError
	if got != nil || len(members) != 0 || !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_join_record" {
		t.Fatalf("join = (%+v, %v, %v), want the message constraint violation", got, members, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 1)
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[1], conversation.InvitationStatusPending)
	page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("history = (%+v, %v), want an empty history", page, err)
	}
}

func TestConversationGroupStoreJoinByInviteRechecksAfterWaiting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	group, err := store.Create(ctx, "Семья", ids[0], nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("group invite"))
	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], hash[:]); err != nil {
		t.Fatal(err)
	}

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
	if _, err := tx.ExecContext(ctx, "UPDATE conversations_group SET invite_token_hash = NULL WHERE conversation_id = $1", group.ID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		got, members, err := store.JoinByInvite(ctx, ids[1], hash[:])
		if got != nil || len(members) != 0 {
			done <- errors.New("join by a revoked invite returned a group or a new membership")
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
			t.Fatalf("join error = %v, want not found after revocation", err)
		}
	case <-ctx.Done():
		t.Fatal("join did not finish after lock release")
	}
	assertConversationCounts(t, ctx, db, 1, 0, 1)
}

func TestConversationGroupStoreJoinByInviteAtLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, initialIDs := conversationTestDB(t, ctx)
	userIDs := append([]int64(nil), initialIDs[:]...)
	now := time.Now().UTC()
	for i := len(userIDs); i < 51; i++ {
		var userID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, $2, $2) RETURNING id`, fmt.Sprintf("invite_member_%d", i), now).Scan(&userID); err != nil {
			t.Fatal(err)
		}
		userIDs = append(userIDs, userID)
	}
	store := repository.NewConversationGroupStore(db)
	group := createGroupWithMembers(t, ctx, db, "Семья", userIDs[0], userIDs[1:49], now)
	if err := store.CreateInvitations(ctx, group.ID, userIDs[0], userIDs[49:], now); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("group invite at limit"))
	if err := store.SetInviteTokenHash(ctx, group.ID, userIDs[0], hash[:]); err != nil {
		t.Fatal(err)
	}

	type result struct {
		userID  int64
		group   *conversation.Group
		members []int64
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, userID := range userIDs[49:] {
		go func() {
			<-start
			got, members, err := store.JoinByInvite(ctx, userID, hash[:])
			results <- result{userID: userID, group: got, members: members, err: err}
		}()
	}
	close(start)
	succeeded, limited := 0, 0
	for range 2 {
		select {
		case got := <-results:
			switch {
			case got.err == nil && len(got.members) == 50 && slices.Contains(got.members, got.userID) && got.group != nil && got.group.ID == group.ID:
				succeeded++
				assertGroupInvitationStatus(t, ctx, db, group.ID, got.userID, conversation.InvitationStatusAccepted)
			case errors.Is(got.err, conversation.ErrMemberLimit) && len(got.members) == 0 && got.group == nil:
				limited++
				assertGroupInvitationStatus(t, ctx, db, group.ID, got.userID, conversation.InvitationStatusPending)
			default:
				t.Fatalf("unexpected join result: %+v", got)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if succeeded != 1 || limited != 1 {
		t.Fatalf("success/limit = %d/%d, want 1/1", succeeded, limited)
	}
	got, members, err := store.JoinByInvite(ctx, userIDs[0], hash[:])
	if err != nil || len(members) != 0 || got == nil || got.ID != group.ID {
		t.Fatalf("repeat join at capacity = (%+v, %v, %v), want the existing membership", got, members, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 50)
	page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, group.OwnerUserID, nil)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Kind != conversation.MessageKindJoinedByLink {
		t.Fatalf("history = (%+v, %v), want one join record", page, err)
	}
}
