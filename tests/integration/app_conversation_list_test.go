//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
)

func readAppConversationList(t *testing.T, ctx context.Context, client *http.Client, baseURL string, cookie *http.Cookie) []dto.ConversationListItemResponse {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/conversations?user_id=999", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-User-ID", "999")
	req.AddCookie(cookie)
	response, data := doAppRequest(t, client, req, http.StatusOK)
	if response.Header.Get("Content-Type") != "application/json" || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" {
		t.Fatal("list must return JSON without caching or a new cookie")
	}
	return decodeAppConversationList(t, data)
}

func decodeAppConversationList(t *testing.T, data []byte) []dto.ConversationListItemResponse {
	t.Helper()
	var page dto.ConversationListPageResponse
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}
	if page.Conversations == nil || page.NextCursor != nil {
		t.Fatalf("list = %s, want a complete test page", data)
	}
	return page.Conversations
}

func testAppConversationList(t *testing.T, ctx context.Context, client *http.Client, baseURL string, first dto.ConversationResponse, firstCookie, secondCookie, thirdCookie *http.Cookie) {
	t.Helper()

	list := func(cookie *http.Cookie, want ...dto.ConversationResponse) []dto.ConversationListItemResponse {
		t.Helper()
		got := readAppConversationList(t, ctx, client, baseURL, cookie)
		if len(got) != len(want) {
			t.Fatalf("list = %+v, want an array of %d conversations", got, len(want))
		}
		for i := range want {
			if got[i].ID != want[i].ID || got[i].Type != want[i].Type || !got[i].CreatedAt.Equal(want[i].CreatedAt) {
				t.Fatalf("item %d = %+v, want %+v", i, got[i], want[i])
			}
		}
		return got
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/conversations", nil)
	if err != nil {
		t.Fatal(err)
	}
	doAppRequest(t, client, req, http.StatusUnauthorized)
	list(firstCookie, first)
	list(secondCookie, first)
	list(thirdCookie)

	create, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/conversations/direct",
		strings.NewReader(`{"recipient_username":"oleg"}`))
	if err != nil {
		t.Fatal(err)
	}
	create.Header.Set("Content-Type", "application/json")
	create.AddCookie(secondCookie)
	_, data := doAppRequest(t, client, create, http.StatusOK)
	var second dto.ConversationResponse
	if err := json.Unmarshal(data, &second); err != nil {
		t.Fatal(err)
	}
	if second.ID <= 0 || second.ID == first.ID {
		t.Fatal("another pair must create a distinct conversation")
	}

	list(firstCookie, first)
	list(secondCookie, second, first)
	list(thirdCookie, second)

	conversationURL := baseURL + "/conversations/" + strconv.FormatInt(second.ID, 10)
	sendAppConversationMessage(t, ctx, client, conversationURL, thirdCookie, "Первое сообщение")
	lastMessage := sendAppConversationMessage(t, ctx, client, conversationURL, thirdCookie, "Последнее сообщение")
	items := list(secondCookie, second, first)
	if items[0].LastMessage == nil || *items[0].LastMessage != lastMessage || items[1].LastMessage != nil {
		t.Fatalf("want the last sent message for conversation %d and null for conversation %d", second.ID, first.ID)
	}
	list(firstCookie, first)
}

func testAppConversationListReconnect(t *testing.T, ctx context.Context, sender *http.Client, baseURL string, directID, personalID int64, senderCookie, receiverCookie *http.Cookie) {
	t.Helper()

	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	receiver := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	personalURL := baseURL + "/conversations/" + strconv.FormatInt(personalID, 10)
	directURL := baseURL + "/conversations/" + strconv.FormatInt(directID, 10)
	listEventsURL := baseURL + "/conversations/events"

	assertList := func(firstID, secondID int64, lastMessage dto.ConversationMessageResponse) {
		t.Helper()
		items := readAppConversationList(t, ctx, receiver, baseURL, receiverCookie)
		if len(items) != 2 || items[0].ID != firstID || items[1].ID != secondID {
			t.Fatalf("list = %+v, want conversations %d and %d in that order", items, firstID, secondID)
		}
		if items[0].LastMessage == nil || *items[0].LastMessage != lastMessage {
			t.Fatalf("conversation %d last message = %+v, want %+v", firstID, items[0].LastMessage, lastMessage)
		}
	}

	personalMessage := sendAppConversationMessage(t, ctx, receiver, personalURL, receiverCookie, "Заметка в Избранном")
	openConversationEventStream(t, ctx, receiver, personalURL+"/events", receiverCookie)
	listStream := openConversationEventStream(t, ctx, receiver, listEventsURL, receiverCookie)
	assertList(personalID, directID, personalMessage)

	liveMessage := sendAppConversationMessage(t, ctx, sender, directURL, senderCookie, "Сообщение в другом чате")
	assertEventFrame(t, listStream, conversationsChangedFrame)
	assertList(directID, personalID, liveMessage)
	if err := listStream.Close(); err != nil {
		t.Fatal(err)
	}

	missedMessage := sendAppConversationMessage(t, ctx, sender, directURL, senderCookie, "Сообщение после обрыва")
	openConversationEventStream(t, ctx, receiver, listEventsURL, receiverCookie)
	assertList(directID, personalID, missedMessage)
}
