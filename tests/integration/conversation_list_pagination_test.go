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
)

func TestConversationRepositoryListPageByUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 123456000, time.UTC)
	groups := repository.NewConversationGroupStore(db)
	messages := repository.NewConversationMessageRepository(db)
	repo := repository.NewConversationRepository(db)
	createGroup := func(ownerID int64, name string, createdAt time.Time) *conversation.Group {
		t.Helper()
		group, err := groups.Create(ctx, name, ownerID, nil, createdAt)
		if err != nil {
			t.Fatal(err)
		}
		return group
	}

	var first [50]*conversation.Conversation
	for i := range first {
		createdAt := now
		if i == 1 {
			createdAt = now.Add(-time.Hour)
		}
		group := createGroup(ids[0], fmt.Sprintf("Группа %d", i), createdAt)
		first[i] = &group.Conversation
	}
	clientMessageID := newTestClientMessageID(t)
	lastMessage := conversation.Message{
		ConversationID: first[1].ID, SenderUserID: ids[0], Text: "Последнее сообщение", CreatedAt: now, ClientMessageID: &clientMessageID,
	}
	if err := messages.Create(ctx, &lastMessage); err != nil {
		t.Fatal(err)
	}
	createGroup(ids[1], "Чужая группа", now.Add(3*time.Hour))

	page, err := repo.ListPageByUser(ctx, ids[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Conversations) != 50 || page.NextCursor != nil {
		t.Fatalf("page with exactly 50 conversations = %+v, want no continuation", page)
	}
	for i, item := range page.Conversations {
		if item.ID != first[len(first)-1-i].ID {
			t.Fatalf("conversation %d = %d, want %d", i, item.ID, first[len(first)-1-i].ID)
		}
	}

	newest := createGroup(ids[0], "Новая группа", now.Add(time.Hour))
	older := createGroup(ids[0], "Старая группа", now.Add(-2*time.Hour))
	page, err = repo.ListPageByUser(ctx, ids[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Conversations) != 50 || page.NextCursor == nil || page.NextCursor.ID != first[1].ID || !page.NextCursor.ActivityAt.Equal(now) {
		t.Fatalf("first page = %+v, want cursor at conversation %d and activity %s", page, first[1].ID, now)
	}
	want := []*conversation.Conversation{&newest.Conversation}
	for i := len(first) - 1; i >= 1; i-- {
		want = append(want, first[i])
	}
	assertConversationList(t, page.Conversations, want...)
	boundary := page.Conversations[len(page.Conversations)-1]
	if boundary.LastMessage == nil || boundary.LastMessage.ID != lastMessage.ID || boundary.CreatedAt.Equal(page.NextCursor.ActivityAt) {
		t.Fatalf("boundary = %+v, want last visible message as the activity time", boundary)
	}

	createGroup(ids[0], "Группа после первой страницы", now.Add(2*time.Hour))
	next, err := repo.ListPageByUser(ctx, ids[0], page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, next.Conversations, first[0], &older.Conversation)
	if next.NextCursor != nil {
		t.Fatalf("last page cursor = %+v, want nil", next.NextCursor)
	}

	empty, err := repo.ListPageByUser(ctx, ids[2], nil)
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, empty.Conversations)
	if empty.NextCursor != nil {
		t.Fatalf("empty page cursor = %+v, want nil", empty.NextCursor)
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if got, err := repo.ListPageByUser(canceled, ids[0], nil); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled list = (%+v, %v), want nil and context.Canceled", got, err)
	}
}
