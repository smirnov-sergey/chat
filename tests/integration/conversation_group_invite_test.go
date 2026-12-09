//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func TestConversationGroupStoreSetInviteTokenHash(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	now := time.Now().UTC()
	group, err := store.Create(ctx, "Семья", ids[0], ids[:2], now)
	if err != nil {
		t.Fatal(err)
	}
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
	group, err := store.Create(ctx, "Семья", ids[0], ids[:1], now)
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
	if got, joined, err := store.JoinByInvite(ctx, ids[1], firstHash[:]); got != nil || joined || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("join by replaced invite = (%+v, %t, %v), want not found", got, joined, err)
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[1], conversation.InvitationStatusPending)

	for _, userID := range ids[1:] {
		got, joined, err := store.JoinByInvite(ctx, userID, activeHash[:])
		if err != nil || !joined || got == nil || got.ID != group.ID {
			t.Fatalf("first join = (%+v, %t, %v), want the group and a new membership", got, joined, err)
		}
		got, joined, err = store.JoinByInvite(ctx, userID, activeHash[:])
		if err != nil || joined || got == nil || got.ID != group.ID {
			t.Fatalf("repeated join = (%+v, %t, %v), want the existing membership", got, joined, err)
		}
	}
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[1], conversation.InvitationStatusAccepted)
	assertGroupInvitationStatus(t, ctx, db, group.ID, ids[2], conversation.InvitationStatusDeclined)
	if err := store.SetInviteTokenHash(ctx, group.ID, ids[0], nil); err != nil {
		t.Fatal(err)
	}
	if got, joined, err := store.JoinByInvite(ctx, ids[1], activeHash[:]); got != nil || joined || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("join by revoked invite = (%+v, %t, %v), want not found", got, joined, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 3)
}

func TestConversationGroupStoreJoinByInviteRechecksAfterWaiting(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	group, err := store.Create(ctx, "Семья", ids[0], ids[:1], time.Now().UTC())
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
		got, joined, err := store.JoinByInvite(ctx, ids[1], hash[:])
		if got != nil || joined {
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
	group, err := store.Create(ctx, "Семья", userIDs[0], userIDs[:49], now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateInvitations(ctx, group.ID, userIDs[0], userIDs[49:], now); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte("group invite at limit"))
	if err := store.SetInviteTokenHash(ctx, group.ID, userIDs[0], hash[:]); err != nil {
		t.Fatal(err)
	}

	type result struct {
		userID int64
		group  *conversation.Group
		joined bool
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, userID := range userIDs[49:] {
		go func() {
			<-start
			got, joined, err := store.JoinByInvite(ctx, userID, hash[:])
			results <- result{userID: userID, group: got, joined: joined, err: err}
		}()
	}
	close(start)
	succeeded, limited := 0, 0
	for range 2 {
		select {
		case got := <-results:
			switch {
			case got.err == nil && got.joined && got.group != nil && got.group.ID == group.ID:
				succeeded++
				assertGroupInvitationStatus(t, ctx, db, group.ID, got.userID, conversation.InvitationStatusAccepted)
			case errors.Is(got.err, conversation.ErrMemberLimit) && !got.joined && got.group == nil:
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
	got, joined, err := store.JoinByInvite(ctx, userIDs[0], hash[:])
	if err != nil || joined || got == nil || got.ID != group.ID {
		t.Fatalf("repeat join at capacity = (%+v, %t, %v), want the existing membership", got, joined, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 50)
}
