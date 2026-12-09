//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationGroupStoreAddMembers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	store := repository.NewConversationGroupStore(db)
	group, err := store.Create(ctx, "Team", ids[0], ids[:2], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	message, _, err := repository.NewConversationMessageStore(db).Create(ctx, group.ID, ids[0], "Before joining")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name      string
		id, actor int64
		want      error
	}{
		{"member", group.ID, ids[1], conversation.ErrOwnerRequired},
		{"outsider", group.ID, ids[2], conversation.ErrNotFound},
		{"missing", -1, ids[0], conversation.ErrNotFound},
		{"invalid actor", group.ID, 0, conversation.ErrNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if added, err := store.AddMembers(ctx, tt.id, tt.actor, []int64{ids[2]}); len(added) != 0 || !errors.Is(err, tt.want) {
				t.Fatalf("added = %v, error = %v, want no additions and %v", added, err, tt.want)
			}
		})
	}
	assertConversationCounts(t, ctx, db, 1, 0, 2)
	added, err := store.AddMembers(ctx, group.ID, ids[0], []int64{ids[2], -1})
	var pgErr *pgconn.PgError
	if len(added) != 0 || !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("added = %v, error = %v, want no additions and a foreign key violation", added, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 2)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := store.AddMembers(canceled, group.ID, ids[0], []int64{ids[2]}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 2)
	for _, want := range [][]int64{{ids[2]}, nil} {
		added, err := store.AddMembers(ctx, group.ID, ids[0], []int64{ids[0], ids[1], ids[2], ids[2]})
		if err != nil || !slices.Equal(added, want) {
			t.Fatalf("added = %v, error = %v, want %v", added, err, want)
		}
	}
	assertConversationCounts(t, ctx, db, 1, 0, 3)
	if _, err := repository.NewConversationRepository(db).GetByIDForUser(ctx, group.ID, ids[2]); err != nil {
		t.Fatal(err)
	}
	page, err := repository.NewConversationMessageRepository(db).List(ctx, group.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != message.ID {
		t.Fatal("existing history must remain available")
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{personal.ID, direct.ID} {
		if _, err := store.AddMembers(ctx, id, ids[0], []int64{ids[2]}); !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("non-group error = %v", err)
		}
	}
}

func TestConversationGroupStoreRemoveMember(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	db, ids := conversationTestDB(t, ctx)
	ownerID, memberID, outsiderID := ids[0], ids[1], ids[2]
	store := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)
	messageStore := repository.NewConversationMessageStore(db)
	history := service.NewConversationMessageService(repo, repository.NewConversationMessageRepository(db), messageStore, nil)

	group, err := store.Create(ctx, "Team", ownerID, ids[:2], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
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

	if _, err := store.AddMembers(ctx, group.ID, ownerID, []int64{memberID}); err != nil {
		t.Fatal(err)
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

func TestConversationGroupStoreConcurrentMemberLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, initialIDs := conversationTestDB(t, ctx)
	ids := append([]int64(nil), initialIDs[:]...)
	now := time.Now().UTC()
	for i := 3; i < 51; i++ {
		var id int64
		if err := db.QueryRowContext(ctx, `INSERT INTO users (username, name, created_at, updated_at) VALUES ($1, $1, $2, $2) RETURNING id`, fmt.Sprintf("member_%d", i), now).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	store := repository.NewConversationGroupStore(db)
	group, err := store.Create(ctx, "Team", ids[0], ids[:49], now)
	if err != nil {
		t.Fatal(err)
	}
	// An oversized batch must roll back every new membership.
	if added, err := store.AddMembers(ctx, group.ID, ids[0], ids[49:]); len(added) != 0 || !errors.Is(err, conversation.ErrMemberLimit) {
		t.Fatalf("added = %v, error = %v, want no additions and a member limit error", added, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 49)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range ids[49:] {
		go func(userID int64) {
			<-start
			_, err := store.AddMembers(ctx, group.ID, ids[0], []int64{userID})
			results <- err
		}(id)
	}
	close(start)
	succeeded, limited := 0, 0
	for range 2 {
		select {
		case err := <-results:
			if err == nil {
				succeeded++
			} else if errors.Is(err, conversation.ErrMemberLimit) {
				limited++
			} else {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if succeeded != 1 || limited != 1 {
		t.Fatalf("success/limit = %d/%d, want 1/1", succeeded, limited)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 50)
	if added, err := store.AddMembers(ctx, group.ID, ids[0], ids[:49]); err != nil || len(added) != 0 {
		t.Fatalf("existing members at capacity: added = %v, error = %v", added, err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 50)
}
