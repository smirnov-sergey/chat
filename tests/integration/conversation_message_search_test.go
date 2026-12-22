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

func TestConversationMessageRepositorySearch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	group := createGroupWithMembers(t, ctx, db, "Команда", ids[0], ids[1:], now)
	repo := repository.NewConversationMessageRepository(db)
	create := func(conversationID, senderID int64, kind conversation.MessageKind, text string) conversation.Message {
		t.Helper()
		message := conversation.Message{
			ConversationID: conversationID, SenderUserID: senderID, Kind: kind, Text: text, CreatedAt: now,
		}
		if kind == conversation.MessageKindSent {
			clientMessageID := newTestClientMessageID(t)
			message.ClientMessageID = &clientMessageID
		}
		if err := repo.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		return message
	}
	first := create(group.ID, ids[0], conversation.MessageKindSent, "Привет, мир!")
	create(group.ID, ids[0], conversation.MessageKindSent, "Обычное сообщение")
	create(group.ID, ids[1], conversation.MessageKindJoinedByLink, "Привет, группа!")
	second := create(group.ID, ids[1], conversation.MessageKindSent, "Снова ПРИВЕТ")
	directMessage := create(direct.ID, ids[0], conversation.MessageKindSent, "Привет в диалоге")
	personalMessage := create(personal.ID, ids[0], conversation.MessageKindSent, "Привет в заметке")
	literal := create(group.ID, ids[0], conversation.MessageKindSent, `Цена 100% и имя a_b, знак !ab и путь a\b`)
	create(group.ID, ids[0], conversation.MessageKindSent, "Цена 1000 и имя axb, знак xab и путь ab")

	for _, tt := range []struct {
		name           string
		conversationID int64
		query          string
		want           []conversation.Message
	}{
		{"case insensitive substring", group.ID, "рИвЕ", []conversation.Message{second, first}},
		{"direct conversation", direct.ID, "привет", []conversation.Message{directMessage}},
		{"personal conversation", personal.ID, "привет", []conversation.Message{personalMessage}},
		{"literal percent", group.ID, "100%", []conversation.Message{literal}},
		{"literal underscore", group.ID, "a_b", []conversation.Message{literal}},
		{"literal exclamation mark", group.ID, "!ab", []conversation.Message{literal}},
		{"literal backslash", group.ID, `a\b`, []conversation.Message{literal}},
		{"no matches", group.ID, "missing", nil},
		{"unknown conversation", -1, "привет", nil},
		{"SQL expression as text", group.ID, `%' OR true --`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page, err := repo.Search(ctx, tt.conversationID, ids[0], tt.query, nil)
			if err != nil || page == nil || page.Messages == nil || len(page.Messages) != len(tt.want) || page.NextCursor != nil {
				t.Fatalf("search = (%+v, %v), want %d messages without cursor", page, err, len(tt.want))
			}
			for i, got := range page.Messages {
				want := tt.want[i]
				if got.ID != want.ID || got.ConversationID != want.ConversationID || got.SenderUserID != want.SenderUserID ||
					got.Kind != want.Kind || got.Text != want.Text || !got.CreatedAt.Equal(want.CreatedAt) ||
					got.ClientMessageID == nil || *got.ClientMessageID != *want.ClientMessageID || got.SenderUsername == "" {
					t.Fatalf("message = %+v, want %+v", got, want)
				}
			}
		})
	}

	canceled, stop := context.WithCancel(ctx)
	stop()
	if page, err := repo.Search(canceled, group.ID, ids[0], "привет", nil); page != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("search = (%+v, %v), want canceled", page, err)
	}
}

func TestConversationMessageRepositorySearchPagination(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)
	create := func(text string) int64 {
		t.Helper()
		clientMessageID := newTestClientMessageID(t)
		message := conversation.Message{
			ConversationID: personal.ID, SenderUserID: ids[0], Text: text, CreatedAt: now, ClientMessageID: &clientMessageID,
		}
		if err := repo.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		return message.ID
	}
	var matches []int64
	for i := 0; i < 53; i++ {
		if i%5 == 0 {
			create("Другая запись")
		}
		matches = append(matches, create(fmt.Sprintf("Сообщение %d", i)))
	}
	assertPage := func(page *conversation.MessagePage, want []int64, hasNext bool) {
		t.Helper()
		if page == nil || page.Messages == nil || len(page.Messages) != len(want) || (page.NextCursor != nil) != hasNext {
			t.Fatalf("page = %+v, want %d messages, has next = %t", page, len(want), hasNext)
		}
		for i, message := range page.Messages {
			if message.ID != want[len(want)-1-i] {
				t.Fatalf("message %d = %d, want %d", i, message.ID, want[len(want)-1-i])
			}
		}
		if hasNext && *page.NextCursor != want[0] {
			t.Fatalf("next cursor = %d, want %d", *page.NextCursor, want[0])
		}
	}
	first, err := repo.Search(ctx, personal.ID, ids[0], "сообщ", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertPage(first, matches[3:], true)
	second, err := repo.Search(ctx, personal.ID, ids[0], "сообщ", first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	assertPage(second, matches[:3], false)
	page, err := repo.Search(ctx, personal.ID, ids[0], "сообщ", &matches[50])
	if err != nil {
		t.Fatal(err)
	}
	assertPage(page, matches[:50], false)
	page, err = repo.Search(ctx, personal.ID, ids[0], "сообщ", &matches[0])
	if err != nil {
		t.Fatal(err)
	}
	assertPage(page, nil, false)
}
