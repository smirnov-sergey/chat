//go:build integration

package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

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
	message, err := repository.NewConversationMessageStore(db).Create(ctx, group.ID, ids[0], "Before joining")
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
			if err := store.AddMembers(ctx, tt.id, tt.actor, []int64{ids[2]}); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}
	assertConversationCounts(t, ctx, db, 1, 0, 2)
	err = store.AddMembers(ctx, group.ID, ids[0], []int64{ids[2], -1})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("error = %v, want foreign key violation", err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 2)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := store.AddMembers(canceled, group.ID, ids[0], []int64{ids[2]}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 2)
	for range 2 {
		if err := store.AddMembers(ctx, group.ID, ids[0], []int64{ids[0], ids[1], ids[2], ids[2]}); err != nil {
			t.Fatal(err)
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
		if err := store.AddMembers(ctx, id, ids[0], []int64{ids[2]}); !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("non-group error = %v", err)
		}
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
	if err := store.AddMembers(ctx, group.ID, ids[0], ids[49:]); !errors.Is(err, conversation.ErrMemberLimit) {
		t.Fatalf("error = %v, want member limit", err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 49)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range ids[49:] {
		go func(userID int64) {
			<-start
			results <- store.AddMembers(ctx, group.ID, ids[0], []int64{userID})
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
	if err := store.AddMembers(ctx, group.ID, ids[0], ids[:49]); err != nil {
		t.Fatalf("existing members at capacity: %v", err)
	}
	assertConversationCounts(t, ctx, db, 1, 0, 50)
}
