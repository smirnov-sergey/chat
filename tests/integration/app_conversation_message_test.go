//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func testAppConversationMessages(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string, firstCookie, secondCookie, alternateCookie *http.Cookie) {
	t.Helper()
	users := repository.NewUserRepository(db)
	first, err := users.GetByUsername(ctx, "ivan")
	if err != nil {
		t.Fatal(err)
	}
	second, err := users.GetByUsername(ctx, "anna")
	if err != nil {
		t.Fatal(err)
	}
	conversations := repository.NewConversationRepository(db)
	direct, err := conversations.GetDirectByUsers(ctx, first.ID, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := conversations.GetPersonalByUser(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := func(id int64, body string, cookie *http.Cookie, crossOrigin bool, status int) []byte {
		t.Helper()
		path := "/conversations/" + strconv.FormatInt(id, 10) + "/messages?user_id=999"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-User-ID", "999")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if crossOrigin {
			req.Header.Set("Origin", "https://other.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		response, data := doAppRequest(t, client, req, status)
		if response.Header.Get("Content-Type") != "application/json" || response.Header.Get("Set-Cookie") != "" {
			t.Fatal("message response must be JSON without a new cookie")
		}
		if !crossOrigin && response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("message response must disable caching")
		}
		return data
	}
	var initialCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages").Scan(&initialCount); err != nil {
		t.Fatal(err)
	}
	messageIDs := make(map[int64][]int64)
	for _, tt := range []struct {
		conversationID, senderID int64
		cookie                   *http.Cookie
		text                     string
	}{
		{direct.ID, first.ID, firstCookie, "  Привет 👋\nВторая строка  "},
		{direct.ID, second.ID, secondCookie, "Ответ"},
		{personal.ID, first.ID, firstCookie, strings.Repeat("я", 4000)},
	} {
		body := appMessageBody(t, tt.text)
		var submitted dto.ConversationMessageRequest
		if err := json.Unmarshal([]byte(body), &submitted); err != nil {
			t.Fatal(err)
		}
		before := time.Now().UTC().Truncate(time.Microsecond)
		data := request(tt.conversationID, body, tt.cookie, false, http.StatusCreated)
		var got dto.ConversationMessageResponse
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got.ID <= 0 || got.ConversationID != tt.conversationID || got.SenderUserID != tt.senderID ||
			got.Kind != conversation.MessageKindSent || got.Text != tt.text || got.ClientMessageID != submitted.ClientMessageID || got.CreatedAt.Before(before) || got.CreatedAt.After(time.Now().UTC()) {
			t.Fatalf("unexpected message: %+v", got)
		}
		assertConversationMessage(t, ctx, db, conversation.Message{ID: got.ID, ConversationID: got.ConversationID, SenderUserID: got.SenderUserID, Text: got.Text, CreatedAt: got.CreatedAt, ClientMessageID: &got.ClientMessageID})
		var repeated dto.ConversationMessageResponse
		if err := json.Unmarshal(request(tt.conversationID, body, tt.cookie, false, http.StatusCreated), &repeated); err != nil {
			t.Fatal(err)
		}
		if repeated.ID != got.ID || repeated.ClientMessageID != got.ClientMessageID || repeated.Text != got.Text || !repeated.CreatedAt.Equal(got.CreatedAt) {
			t.Fatalf("repeated message = %+v, want the stored message %+v", repeated, got)
		}
		submitted.Text = "different text"
		conflictingBody, err := json.Marshal(submitted)
		if err != nil {
			t.Fatal(err)
		}
		request(tt.conversationID, string(conflictingBody), tt.cookie, false, http.StatusConflict)
		messageIDs[got.ConversationID] = append(messageIDs[got.ConversationID], got.ID)
	}
	foreign := request(personal.ID, appMessageBody(t, "forbidden"), secondCookie, false, 404)
	missing := request(9223372036854775807, appMessageBody(t, "missing"), secondCookie, false, 404)
	if string(foreign) != string(missing) {
		t.Fatal("foreign and missing conversations must produce identical responses")
	}
	request(direct.ID, `{"text":"anonymous"}`, nil, false, 401)
	request(direct.ID, `{"text":"cross origin"}`, firstCookie, true, 403)
	request(direct.ID, `{"text":"forged","sender_user_id":999}`, firstCookie, false, 400)
	for _, body := range []string{`{}`, `{"text":null}`, appMessageBody(t, " \n\t"), appMessageBody(t, "a\x00b"), appMessageBody(t, strings.Repeat("я", 4001)), "{\"text\":\"\xff\"}", `{"text":"hi"}`, `{"text":"hi","client_message_id":"invalid"}`} {
		request(direct.ID, body, firstCookie, false, 400)
	}
	var finalCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM conversations_messages").Scan(&finalCount); err != nil {
		t.Fatal(err)
	}
	if finalCount != initialCount+3 {
		t.Fatalf("message count = %d, want %d; rejected requests must not insert messages", finalCount, initialCount+3)
	}
	t.Run("mark read", func(t *testing.T) {
		setMarker := func(conversationID, messageID int64, cookie *http.Cookie, status int) []byte {
			t.Helper()
			path := baseURL + "/conversations/" + strconv.FormatInt(conversationID, 10) + "/messages/read-marker"
			body := `{"message_id":` + strconv.FormatInt(messageID, 10) + `}`
			req, err := http.NewRequestWithContext(ctx, http.MethodPut, path, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			if cookie != nil {
				req.AddCookie(cookie)
			}
			_, data := doAppRequest(t, client, req, status)
			return data
		}
		older, newer := messageIDs[direct.ID][0], messageIDs[direct.ID][1]
		setMarker(direct.ID, older, nil, http.StatusUnauthorized)
		foreign := setMarker(direct.ID, messageIDs[personal.ID][0], firstCookie, http.StatusNotFound)
		missing := setMarker(direct.ID, 9223372036854775807, firstCookie, http.StatusNotFound)
		nonmember := setMarker(personal.ID, messageIDs[personal.ID][0], secondCookie, http.StatusNotFound)
		if string(foreign) != string(missing) || string(missing) != string(nonmember) {
			t.Fatal("foreign message, missing message and nonmember must produce the same response")
		}

		assertReadState := func(cookie *http.Cookie, wantUnread bool, wantPeerMarker int64) {
			t.Helper()
			list := readAppConversationList(t, ctx, client, baseURL, cookie)
			index := slices.IndexFunc(list, func(item dto.ConversationListItemResponse) bool { return item.ID == direct.ID })
			if index < 0 || list[index].HasUnread != wantUnread {
				t.Fatalf("list = %+v, want conversation %d with has_unread = %t", list, direct.ID, wantUnread)
			}
			var marker int64
			if list[index].PeerLastReadMessageID != nil {
				marker = *list[index].PeerLastReadMessageID
			}
			if marker != wantPeerMarker || (wantPeerMarker == 0 && list[index].PeerLastReadMessageID != nil) {
				t.Fatalf("peer read marker = %d, want %d (0 means absent)", marker, wantPeerMarker)
			}
			for _, item := range list {
				if item.Type != conversation.TypeDirect && item.PeerLastReadMessageID != nil {
					t.Fatalf("conversation %d of type %s exposes a peer read marker", item.ID, item.Type)
				}
				if cookie == secondCookie && item.ID == personal.ID {
					t.Fatal("another user's personal conversation must be absent from the list")
				}
			}
		}
		assertReadState(firstCookie, true, 0)
		assertReadState(alternateCookie, true, 0)
		assertReadState(secondCookie, true, 0)

		eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
		eventsURL := baseURL + "/conversations/events"
		streamCtx, stopStreams := context.WithCancel(ctx)
		defer stopStreams()
		firstStream := openConversationEventStream(t, streamCtx, eventClient, eventsURL, firstCookie)
		alternateStream := openConversationEventStream(t, streamCtx, eventClient, eventsURL, alternateCookie)
		secondStream := openConversationEventStream(t, streamCtx, eventClient, eventsURL, secondCookie)
		setMarker(direct.ID, newer, firstCookie, http.StatusNoContent)
		assertEventFrame(t, firstStream, conversationsChangedFrame)
		assertEventFrame(t, alternateStream, conversationsChangedFrame)
		assertEventFrame(t, secondStream, conversationsChangedFrame)
		assertReadState(firstCookie, false, 0)
		assertReadState(alternateCookie, false, 0)
		assertReadState(secondCookie, true, newer)

		setMarker(direct.ID, newer, alternateCookie, http.StatusNoContent)
		setMarker(direct.ID, older, alternateCookie, http.StatusNoContent)
		setMarker(direct.ID, messageIDs[personal.ID][0], secondCookie, http.StatusNotFound)
		// All streams have consumed the successful advance. No further events should arrive.
		stopTimer := time.AfterFunc(200*time.Millisecond, stopStreams)
		defer stopTimer.Stop()
		for i, stream := range []io.ReadCloser{firstStream, alternateStream, secondStream} {
			rest, err := io.ReadAll(stream)
			if len(rest) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
				t.Fatalf("stream %d after rejected or unchanged read markers: data=%q, error=%v", i, rest, err)
			}
		}
		const readMarker = `SELECT last_read_message_id FROM conversations_members WHERE conversation_id = $1 AND user_id = $2`
		var firstMarker, secondMarker sql.NullInt64
		if err := db.QueryRowContext(ctx, readMarker, direct.ID, first.ID).Scan(&firstMarker); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, readMarker, direct.ID, second.ID).Scan(&secondMarker); err != nil {
			t.Fatal(err)
		}
		if !firstMarker.Valid || firstMarker.Int64 != newer || secondMarker.Valid {
			t.Fatalf("markers = (%+v, %+v), want (%d, NULL)", firstMarker, secondMarker, newer)
		}

		// The sender can recover the peer's new marker by reading the list after reconnecting.
		setMarker(direct.ID, older, secondCookie, http.StatusNoContent)
		reconnectCtx, stopReconnect := context.WithCancel(ctx)
		defer stopReconnect()
		firstStream = openConversationEventStream(t, reconnectCtx, eventClient, eventsURL, firstCookie)
		alternateStream = openConversationEventStream(t, reconnectCtx, eventClient, eventsURL, alternateCookie)
		secondStream = openConversationEventStream(t, reconnectCtx, eventClient, eventsURL, secondCookie)
		assertReadState(firstCookie, false, older)
		assertReadState(alternateCookie, false, older)
		assertReadState(secondCookie, false, newer)

		setMarker(direct.ID, newer, secondCookie, http.StatusNoContent)
		assertEventFrame(t, firstStream, conversationsChangedFrame)
		assertEventFrame(t, alternateStream, conversationsChangedFrame)
		assertEventFrame(t, secondStream, conversationsChangedFrame)
		assertReadState(firstCookie, false, newer)
		assertReadState(alternateCookie, false, newer)
		assertReadState(secondCookie, false, newer)

		setMarker(personal.ID, messageIDs[personal.ID][0], firstCookie, http.StatusNoContent)
		assertEventFrame(t, firstStream, conversationsChangedFrame)
		assertEventFrame(t, alternateStream, conversationsChangedFrame)
		assertReadState(firstCookie, false, newer)
		assertReadState(secondCookie, false, newer)
		// Advancing a personal read marker must not notify a direct conversation peer.
		stopPersonalTimer := time.AfterFunc(200*time.Millisecond, stopReconnect)
		defer stopPersonalTimer.Stop()
		if rest, err := io.ReadAll(secondStream); len(rest) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
			t.Fatalf("peer stream after personal read marker: data=%q, error=%v", rest, err)
		}
	})
	t.Run("history", func(t *testing.T) {
		testAppConversationMessageHistory(t, ctx, db, client, baseURL, direct.ID, personal.ID, firstCookie, secondCookie)
	})
	t.Run("realtime reconnect", func(t *testing.T) {
		testAppConversationReconnect(t, ctx, client, baseURL, direct.ID, firstCookie, secondCookie)
	})
	t.Run("conversation list reconnect", func(t *testing.T) {
		testAppConversationListReconnect(t, ctx, client, baseURL, direct.ID, personal.ID, secondCookie, firstCookie)
	})
}
