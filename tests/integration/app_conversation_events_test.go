//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"chat/internal/dto"
)

const messagesChangedFrame = "event: messages_changed\ndata: {}\n\n"
const conversationsChangedFrame = "event: conversations_changed\ndata: {}\n\n"

func newTestClientMessageID(t *testing.T) string {
	t.Helper()
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func appMessageBody(t *testing.T, text string) string {
	t.Helper()
	body, err := json.Marshal(dto.ConversationMessageRequest{Text: text, ClientMessageID: newTestClientMessageID(t)})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func sendAppConversationMessage(t *testing.T, ctx context.Context, client *http.Client, conversationURL string, cookie *http.Cookie, text string) dto.ConversationMessageResponse {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, conversationURL+"/messages", bytes.NewReader([]byte(appMessageBody(t, text))))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	_, data := doAppRequest(t, client, req, http.StatusCreated)
	var message dto.ConversationMessageResponse
	if err := json.Unmarshal(data, &message); err != nil {
		t.Fatal(err)
	}
	return message
}

func testAppConversationReconnect(t *testing.T, ctx context.Context, sender *http.Client, baseURL string, conversationID int64, senderCookie, receiverCookie *http.Cookie) {
	t.Helper()
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	receiver := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	conversationURL := baseURL + "/conversations/" + strconv.FormatInt(conversationID, 10)

	send := func(text string) dto.ConversationMessageResponse {
		t.Helper()
		message := sendAppConversationMessage(t, ctx, sender, conversationURL, senderCookie, text)
		message.SenderUsername = "ivan"
		return message
	}
	read := func(query string) dto.ConversationMessagePageResponse {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, conversationURL+"/messages"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(receiverCookie)
		_, data := doAppRequest(t, receiver, req, http.StatusOK)
		var page dto.ConversationMessagePageResponse
		if err := json.Unmarshal(data, &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	assertAfter := func(afterID int64, want ...dto.ConversationMessageResponse) int64 {
		t.Helper()
		page := read("?after_id=" + strconv.FormatInt(afterID, 10))
		if page.Messages == nil || !slices.Equal(page.Messages, want) || page.NextCursor != nil {
			t.Fatalf("messages after %d = %+v, want %+v without a continuation", afterID, page, want)
		}
		if len(page.Messages) > 0 {
			return page.Messages[len(page.Messages)-1].ID
		}
		return afterID
	}

	history := read("")
	if len(history.Messages) == 0 {
		t.Fatal("expected existing message history")
	}
	lastID := history.Messages[0].ID
	stream := openConversationEventStream(t, ctx, receiver, conversationURL+"/events", receiverCookie)
	live := send("Сообщение при открытом потоке")
	assertEventFrame(t, stream, messagesChangedFrame)
	lastID = assertAfter(lastID, live)
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}

	firstMissed := send("Первое сообщение после обрыва")
	secondMissed := send("Второе сообщение после обрыва")
	stream = openConversationEventStream(t, ctx, receiver, conversationURL+"/events", receiverCookie)
	duringCatchUp := send("Сообщение между переподключением и дочитыванием")
	lastID = assertAfter(lastID, firstMissed, secondMissed, duringCatchUp)

	// Сигнал мог прийти до дочитывания. Повторный запрос использует новый ID.
	assertEventFrame(t, stream, messagesChangedFrame)
	assertAfter(lastID)
}

func testAppConversationStreamsAfterLogout(t *testing.T, ctx context.Context, client *http.Client, baseURL string, conversationID int64, logoutCookie, activeCookie *http.Cookie) {
	t.Helper()
	conversationURL := baseURL + "/conversations/" + strconv.FormatInt(conversationID, 10)
	eventsURL := conversationURL + "/events"
	listEventsURL := baseURL + "/conversations/events"
	request := func(method, url, body string, cookie *http.Cookie, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(cookie)
		doAppRequest(t, client, req, status)
	}

	revoked := openConversationEventStream(t, ctx, client, eventsURL, logoutCookie)
	revokedList := openConversationEventStream(t, ctx, client, listEventsURL, logoutCookie)
	active := openConversationEventStream(t, ctx, client, eventsURL, activeCookie)
	activeList := openConversationEventStream(t, ctx, client, listEventsURL, activeCookie)
	request(http.MethodPost, baseURL+"/auth/logout", "", logoutCookie, http.StatusNoContent)
	for _, stream := range []io.Reader{revoked, revokedList} {
		if rest, err := io.ReadAll(stream); err != nil || len(rest) != 0 {
			t.Fatalf("stream did not end on logout: data = %q, error = %v", rest, err)
		}
	}
	request(http.MethodGet, eventsURL, "", logoutCookie, http.StatusUnauthorized)
	request(http.MethodGet, listEventsURL, "", logoutCookie, http.StatusUnauthorized)
	request(http.MethodPost, conversationURL+"/messages", appMessageBody(t, "Сообщение из второй сессии"), activeCookie, http.StatusCreated)
	assertEventFrame(t, active, messagesChangedFrame)
	assertEventFrame(t, activeList, conversationsChangedFrame)
}

func openConversationEventStream(t *testing.T, ctx context.Context, client *http.Client, url string, cookie *http.Cookie) io.ReadCloser {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" || response.Header.Get("X-Request-ID") == "" {
		t.Fatalf("unexpected event stream response: %d %v", response.StatusCode, response.Header)
	}
	assertEventFrame(t, response.Body, ": connected\n\n")
	return response.Body
}

func assertEventFrame(t *testing.T, stream io.Reader, want string) {
	t.Helper()
	frame := make([]byte, len(want))
	if _, err := io.ReadFull(stream, frame); err != nil || string(frame) != want {
		t.Fatalf("event frame = %q, error = %v, want %q", frame, err, want)
	}
}
