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

func listRepositoryConversations(ctx context.Context, repo *repository.ConversationRepository, userID int64) ([]conversation.ListItem, error) {
	page, err := repo.ListPageByUser(ctx, userID, nil)
	if err != nil {
		return nil, err
	}
	if page.NextCursor != nil {
		return nil, errors.New("test list unexpectedly spans multiple pages")
	}
	return page.Conversations, nil
}

func assertConversationList(t *testing.T, got []conversation.ListItem, want ...*conversation.Conversation) {
	t.Helper()
	if got == nil || len(got) != len(want) {
		t.Fatalf("list = %+v, want a non-nil slice of %d conversations", got, len(want))
	}
	for i, expected := range want {
		if got[i].ID != expected.ID || got[i].Type != expected.Type || !got[i].CreatedAt.Equal(expected.CreatedAt) {
			t.Fatalf("item %d = %+v, want %+v", i, got[i], expected)
		}
	}
}

func TestConversationRepositoryListByUser(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, initialIDs := conversationTestDB(t, ctx)
	ids := append([]int64(nil), initialIDs[:]...)
	now := time.Date(2026, 11, 21, 12, 0, 0, 123456000, time.UTC)
	for i := 3; i < 6; i++ {
		var id int64
		username := fmt.Sprintf("user_%d", i)
		if err := db.QueryRowContext(ctx, `
			INSERT INTO users (username, name, created_at, updated_at)
			VALUES ($1, $1, $2, $2) RETURNING id`, username, now).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	store := repository.NewConversationDirectStore(db)
	create := func(firstID, secondID int64, createdAt time.Time) *conversation.Conversation {
		t.Helper()
		c, err := store.Create(ctx, firstID, secondID, createdAt)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := create(ids[0], ids[1], now)
	second := create(ids[0], ids[2], now)
	newest := create(ids[0], ids[3], now.Add(time.Hour))
	oldest := create(ids[0], ids[4], now.Add(-time.Hour))
	foreign := create(ids[1], ids[2], now.Add(3*time.Hour))
	repo := repository.NewConversationRepository(db)

	all, err := listRepositoryConversations(ctx, repo, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, all, newest, second, first, oldest)

	otherUser, err := listRepositoryConversations(ctx, repo, ids[1])
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, otherUser, foreign, first)

	messages := repository.NewConversationMessageRepository(db)
	for _, message := range []conversation.Message{
		{ConversationID: oldest.ID, SenderUserID: ids[0], Text: "Новое сообщение", CreatedAt: now.Add(2 * time.Hour)},
		{ConversationID: first.ID, SenderUserID: ids[1], Text: "До перевода часов", CreatedAt: now.Add(4 * time.Hour)},
		{ConversationID: first.ID, SenderUserID: ids[1], Text: "После перевода часов", CreatedAt: newest.CreatedAt},
		{ConversationID: foreign.ID, SenderUserID: ids[1], Text: "Чужая переписка", CreatedAt: now.Add(5 * time.Hour)},
	} {
		clientMessageID := newTestClientMessageID(t)
		message.ClientMessageID = &clientMessageID
		if err := messages.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
	}

	all, err = listRepositoryConversations(ctx, repo, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	assertConversationList(t, all, oldest, newest, first, second)

	for _, userID := range []int64{ids[5], ids[5] + 1} {
		list, err := listRepositoryConversations(ctx, repo, userID)
		if err != nil {
			t.Fatal(err)
		}
		assertConversationList(t, list)
	}

	assertConversationCounts(t, ctx, db, 5, 5, 10)
}

func TestConversationRepositoryListByUserErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	repo := repository.NewConversationRepository(db)
	canceled, stop := context.WithCancel(ctx)
	stop()
	got, err := listRepositoryConversations(canceled, repo, ids[0])
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("result = (%+v, %v), want nil and context.Canceled", got, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	got, err = listRepositoryConversations(ctx, repo, ids[0])
	if got != nil || err == nil || errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("result = (%+v, %v), want a storage error rather than an empty list", got, err)
	}
}

func TestConversationRepositoryListByUserDeletedMessages(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	store := repository.NewConversationDirectStore(db)
	direct, err := store.Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create(ctx, ids[0], ids[2], now.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	messages := repository.NewConversationMessageRepository(db)
	create := func(senderID int64, createdAt time.Time) int64 {
		t.Helper()
		clientID := newTestClientMessageID(t)
		message := conversation.Message{
			ConversationID: direct.ID, SenderUserID: senderID, Text: "Привет", CreatedAt: createdAt, ClientMessageID: &clientID,
		}
		if err := messages.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		return message.ID
	}
	first := create(ids[0], now.Add(time.Hour))
	incoming := create(ids[1], now.Add(2*time.Hour))
	latest := create(ids[0], now.Add(4*time.Hour))
	repo := repository.NewConversationRepository(db)
	assertItem := func(userID, firstConversationID, lastMessageID, unreadID, peerMarkerID int64) {
		t.Helper()
		list, err := listRepositoryConversations(ctx, repo, userID)
		if err != nil || len(list) == 0 || list[0].ID != firstConversationID {
			t.Fatalf("list = (%+v, %v), want first conversation %d", list, err, firstConversationID)
		}
		for _, item := range list {
			if item.ID != direct.ID {
				continue
			}
			var actualLast, actualUnread, actualPeerMarker int64
			if item.LastMessage != nil {
				actualLast = item.LastMessage.ID
			}
			if item.FirstUnreadMessageID != nil {
				actualUnread = *item.FirstUnreadMessageID
			}
			if item.PeerLastReadMessageID != nil {
				actualPeerMarker = *item.PeerLastReadMessageID
			}
			if actualLast != lastMessageID || actualUnread != unreadID || item.HasUnread != (unreadID != 0) || actualPeerMarker != peerMarkerID {
				t.Fatalf("conversation = %+v, want last=%d unread=%d peer marker=%d", item, lastMessageID, unreadID, peerMarkerID)
			}
			return
		}
		t.Fatal("direct conversation is missing")
	}
	assertItem(ids[0], direct.ID, latest, incoming, 0)
	assertItem(ids[1], direct.ID, latest, first, 0)
	readStore := repository.NewConversationMessageStore(db)
	if deletion, err := readStore.Delete(ctx, direct.ID, ids[0], latest, conversation.MessageDeletionScopeSelf, now.Add(5*time.Hour)); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
		t.Fatalf("delete for self = (%v, %v)", deletion, err)
	}
	assertItem(ids[0], other.ID, incoming, incoming, 0)
	assertItem(ids[1], direct.ID, latest, first, 0)
	if _, err := readStore.AdvanceReadMarker(ctx, direct.ID, ids[1], latest); err != nil {
		t.Fatal(err)
	}
	if deletion, err := readStore.Delete(ctx, direct.ID, ids[0], latest, conversation.MessageDeletionScopeAll, now.Add(5*time.Hour)); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
		t.Fatalf("delete latest for all = (%v, %v)", deletion, err)
	}
	assertItem(ids[0], other.ID, incoming, incoming, latest)
	assertItem(ids[1], direct.ID, incoming, 0, 0)
	if deletion, err := readStore.Delete(ctx, direct.ID, ids[1], incoming, conversation.MessageDeletionScopeAll, now.Add(5*time.Hour)); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
		t.Fatalf("delete incoming for all = (%v, %v)", deletion, err)
	}
	assertItem(ids[0], other.ID, first, 0, latest)
	if _, err := readStore.AdvanceReadMarker(ctx, direct.ID, ids[0], incoming); err != nil {
		t.Fatalf("acknowledge a message deleted while reading: %v", err)
	}
	if deletion, err := readStore.Delete(ctx, direct.ID, ids[0], first, conversation.MessageDeletionScopeAll, now.Add(5*time.Hour)); err != nil || deletion == nil || deletion.StorageKey != nil || len(deletion.UserIDs) == 0 {
		t.Fatalf("delete remaining message = (%v, %v)", deletion, err)
	}
	assertItem(ids[0], other.ID, 0, 0, latest)
	assertItem(ids[1], direct.ID, 0, 0, incoming)
}

func TestConversationRepositoryListByUserHasUnread(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	readerID, otherID := ids[0], ids[1]
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, readerID, otherID, now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, readerID, now)
	if err != nil {
		t.Fatal(err)
	}
	group := createGroupWithMembers(t, ctx, db, "Семья", readerID, ids[1:], now)

	repo := repository.NewConversationRepository(db)
	messages := repository.NewConversationMessageRepository(db)
	addMessage := func(conversationID, senderID int64, kind conversation.MessageKind) int64 {
		t.Helper()
		message := conversation.Message{
			ConversationID: conversationID,
			SenderUserID:   senderID,
			Kind:           kind,
			Text:           "Запись в истории",
			CreatedAt:      now,
		}
		if kind == conversation.MessageKindSent {
			clientMessageID := newTestClientMessageID(t)
			message.ClientMessageID = &clientMessageID
		}
		if err := messages.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		return message.ID
	}
	assertUnread := func(userID, conversationID, wantID int64) {
		t.Helper()
		list, err := listRepositoryConversations(ctx, repo, userID)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list {
			if item.ID == conversationID {
				var gotID int64
				if item.FirstUnreadMessageID != nil {
					gotID = *item.FirstUnreadMessageID
				}
				if item.HasUnread != (wantID != 0) || gotID != wantID {
					t.Fatalf("user %d, chat %d: has_unread = %t, first unread ID = %d, want ID %d", userID, conversationID, item.HasUnread, gotID, wantID)
				}
				return
			}
		}
		t.Fatalf("chat %d missing from user %d's list", conversationID, userID)
	}

	assertUnread(readerID, direct.ID, 0)
	incomingID := addMessage(direct.ID, otherID, conversation.MessageKindSent)
	assertUnread(readerID, direct.ID, incomingID)
	assertUnread(otherID, direct.ID, 0)
	outgoingID := addMessage(direct.ID, readerID, conversation.MessageKindSent)
	assertUnread(readerID, direct.ID, incomingID)

	if _, err := db.ExecContext(ctx, `
		UPDATE conversations_members SET last_read_message_id = $3 WHERE conversation_id = $1 AND user_id = $2`,
		direct.ID, readerID, incomingID); err != nil {
		t.Fatal(err)
	}
	assertUnread(readerID, direct.ID, 0)
	assertUnread(otherID, direct.ID, outgoingID)
	nextIncomingID := addMessage(direct.ID, otherID, conversation.MessageKindSent)
	addMessage(direct.ID, otherID, conversation.MessageKindSent)
	assertUnread(readerID, direct.ID, nextIncomingID)

	addMessage(group.ID, otherID, conversation.MessageKindJoinedByLink)
	assertUnread(readerID, group.ID, 0)
	groupIncomingID := addMessage(group.ID, otherID, conversation.MessageKindSent)
	addMessage(group.ID, ids[2], conversation.MessageKindJoinedByLink)
	assertUnread(readerID, group.ID, groupIncomingID)
	addMessage(personal.ID, readerID, conversation.MessageKindSent)
	assertUnread(readerID, personal.ID, 0)
}

func TestConversationRepositoryListByUserPeerReadMarker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	directStore := repository.NewConversationDirectStore(db)
	direct, err := directStore.Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	otherDirect, err := directStore.Create(ctx, ids[0], ids[2], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:], now)
	store := repository.NewConversationMessageStore(db)
	repo := repository.NewConversationRepository(db)

	send := func(conversationID, senderID int64) int64 {
		t.Helper()
		messageResult, err := store.Create(ctx, conversationID, senderID, "message", newTestClientMessageID(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		message := messageResult.Message
		return message.ID
	}
	advance := func(conversationID, readerID, messageID int64) {
		t.Helper()
		userIDs, err := store.AdvanceReadMarker(ctx, conversationID, readerID, messageID)
		if err != nil || len(userIDs) == 0 {
			t.Fatalf("advance read marker = (%v, %v), want notification recipients", userIDs, err)
		}
	}
	assertMarkers := func(userID int64, want map[int64]int64) {
		t.Helper()
		items, err := listRepositoryConversations(ctx, repo, userID)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != len(want) {
			t.Fatalf("user %d: list contains %d conversations, want %d", userID, len(items), len(want))
		}
		for _, item := range items {
			expected, ok := want[item.ID]
			var got int64
			if item.PeerLastReadMessageID != nil {
				got = *item.PeerLastReadMessageID
			}
			if !ok || got != expected || (expected == 0 && item.PeerLastReadMessageID != nil) {
				t.Fatalf("user %d, conversation %d: peer read marker = %d, want %d (0 means absent)",
					userID, item.ID, got, expected)
			}
		}
	}

	// An empty dialog and a dialog containing unread messages both have no peer marker yet.
	assertMarkers(ids[0], map[int64]int64{direct.ID: 0, otherDirect.ID: 0, personal.ID: 0, group.ID: 0})
	assertMarkers(ids[1], map[int64]int64{direct.ID: 0, group.ID: 0})
	firstID := send(direct.ID, ids[0])
	secondID := send(direct.ID, ids[1])
	assertMarkers(ids[0], map[int64]int64{direct.ID: 0, otherDirect.ID: 0, personal.ID: 0, group.ID: 0})
	assertMarkers(ids[1], map[int64]int64{direct.ID: 0, group.ID: 0})

	advance(direct.ID, ids[1], firstID)
	assertMarkers(ids[0], map[int64]int64{direct.ID: firstID, otherDirect.ID: 0, personal.ID: 0, group.ID: 0})
	assertMarkers(ids[1], map[int64]int64{direct.ID: 0, group.ID: 0})
	advance(direct.ID, ids[0], secondID)

	otherID := send(otherDirect.ID, ids[2])
	advance(otherDirect.ID, ids[0], otherID)
	advance(personal.ID, ids[0], send(personal.ID, ids[0]))
	groupMessageID := send(group.ID, ids[0])
	advance(group.ID, ids[1], groupMessageID)
	advance(group.ID, ids[2], groupMessageID)

	assertMarkers(ids[0], map[int64]int64{direct.ID: firstID, otherDirect.ID: 0, personal.ID: 0, group.ID: 0})
	assertMarkers(ids[1], map[int64]int64{direct.ID: secondID, group.ID: 0})
	assertMarkers(ids[2], map[int64]int64{otherDirect.ID: otherID, group.ID: 0})
}

func TestConversationRepositoryListByUserGroupReadMarker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ownerID, firstMemberID, secondMemberID := ids[0], ids[1], ids[2]
	group := createGroupWithMembers(t, ctx, db, "Семья", ownerID, ids[1:], now)
	otherGroup := createGroupWithMembers(t, ctx, db, "Друзья", ownerID, ids[1:2], now)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ownerID, firstMemberID, now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ownerID, now)
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)
	groupStore := repository.NewConversationGroupStore(db)
	repo := repository.NewConversationRepository(db)

	send := func(conversationID int64) int64 {
		t.Helper()
		messageResult, err := store.Create(ctx, conversationID, ownerID, "message", newTestClientMessageID(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		message := messageResult.Message
		return message.ID
	}
	advance := func(conversationID, readerID, messageID int64) {
		t.Helper()
		if _, err := store.AdvanceReadMarker(ctx, conversationID, readerID, messageID); err != nil {
			t.Fatal(err)
		}
	}
	assertMarkers := func(userID int64, want map[int64]int64) {
		t.Helper()
		items, err := listRepositoryConversations(ctx, repo, userID)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != len(want) {
			t.Fatalf("user %d: list contains %d conversations, want %d", userID, len(items), len(want))
		}
		for _, item := range items {
			expected, ok := want[item.ID]
			var got int64
			if item.GroupMaxReadMessageID != nil {
				got = *item.GroupMaxReadMessageID
			}
			if !ok || got != expected || (expected == 0 && item.GroupMaxReadMessageID != nil) {
				t.Fatalf("user %d, conversation %d: group read marker = %d, want %d (0 means absent)",
					userID, item.ID, got, expected)
			}
		}
	}

	assertMarkers(ownerID, map[int64]int64{group.ID: 0, otherGroup.ID: 0, direct.ID: 0, personal.ID: 0})
	firstID := send(group.ID)
	secondID := send(group.ID)
	thirdID := send(group.ID)
	advance(group.ID, ownerID, thirdID)
	assertMarkers(ownerID, map[int64]int64{group.ID: 0, otherGroup.ID: 0, direct.ID: 0, personal.ID: 0})

	advance(group.ID, firstMemberID, firstID)
	assertMarkers(ownerID, map[int64]int64{group.ID: firstID, otherGroup.ID: 0, direct.ID: 0, personal.ID: 0})
	advance(group.ID, secondMemberID, secondID)
	otherID := send(otherGroup.ID)
	advance(otherGroup.ID, firstMemberID, otherID)
	advance(direct.ID, firstMemberID, send(direct.ID))
	advance(personal.ID, ownerID, send(personal.ID))

	assertMarkers(ownerID, map[int64]int64{group.ID: secondID, otherGroup.ID: otherID, direct.ID: 0, personal.ID: 0})
	assertMarkers(firstMemberID, map[int64]int64{group.ID: thirdID, otherGroup.ID: 0, direct.ID: 0})
	assertMarkers(secondMemberID, map[int64]int64{group.ID: thirdID})

	if _, err := groupStore.RemoveMember(ctx, group.ID, ownerID, secondMemberID); err != nil {
		t.Fatal(err)
	}
	assertMarkers(ownerID, map[int64]int64{group.ID: firstID, otherGroup.ID: otherID, direct.ID: 0, personal.ID: 0})
	assertMarkers(secondMemberID, map[int64]int64{})
	if _, err := groupStore.RemoveMember(ctx, group.ID, firstMemberID, firstMemberID); err != nil {
		t.Fatal(err)
	}
	assertMarkers(ownerID, map[int64]int64{group.ID: 0, otherGroup.ID: otherID, direct.ID: 0, personal.ID: 0})
	assertMarkers(firstMemberID, map[int64]int64{otherGroup.ID: 0, direct.ID: 0})
}

func TestConversationRepositoryListTitles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	for i, name := range []string{"Иван", "Анна", "Олег"} {
		if _, err := db.ExecContext(ctx, "UPDATE users SET name = $2 WHERE id = $1", ids[i], name); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	group := createGroupWithMembers(t, ctx, db, "Семья", ids[0], ids[1:2], now)
	repo := repository.NewConversationRepository(db)
	assertTitles := func(userID int64, want []conversation.ListItem) {
		t.Helper()
		got, err := listRepositoryConversations(ctx, repo, userID)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || len(got) != len(want) {
			t.Fatalf("list = %+v, want %+v", got, want)
		}
		for i := range want {
			if got[i].ID != want[i].ID || got[i].Type != want[i].Type || got[i].Title != want[i].Title || !got[i].CreatedAt.Equal(now) {
				t.Fatalf("item = %+v, want %+v", got[i], want[i])
			}
		}
	}
	assertTitles(ids[0], []conversation.ListItem{
		{ID: group.ID, Type: conversation.TypeGroup, Title: "Семья"},
		{ID: personal.ID, Type: conversation.TypePersonal, Title: "Избранное"},
		{ID: direct.ID, Type: conversation.TypeDirect, Title: "Анна"},
	})
	assertTitles(ids[1], []conversation.ListItem{
		{ID: group.ID, Type: conversation.TypeGroup, Title: "Семья"},
		{ID: direct.ID, Type: conversation.TypeDirect, Title: "Иван"},
	})
	assertTitles(ids[2], []conversation.ListItem{})
	if _, err := db.ExecContext(ctx, "UPDATE users SET name = 'Анна Новая' WHERE id = $1", ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE conversations_group SET name = 'Друзья' WHERE conversation_id = $1", group.ID); err != nil {
		t.Fatal(err)
	}
	assertTitles(ids[0], []conversation.ListItem{
		{ID: group.ID, Type: conversation.TypeGroup, Title: "Друзья"},
		{ID: personal.ID, Type: conversation.TypePersonal, Title: "Избранное"},
		{ID: direct.ID, Type: conversation.TypeDirect, Title: "Анна Новая"},
	})
}
