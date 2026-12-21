//go:build integration

package integration_test

import (
	"context"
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
)

func testAppGroupReadReceipts(t *testing.T, ctx context.Context, client *http.Client, baseURL string, ownerCookie, alternateCookie, memberCookie *http.Cookie) {
	t.Helper()
	request := func(method, path, body string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, data := doAppRequest(t, client, req, status)
		if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Set-Cookie") != "" {
			t.Fatal("response must disable caching without replacing the session")
		}
		return data
	}
	registration, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/auth/register",
		strings.NewReader(`{"username":"petr","name":"Пётр","password":"another long password"}`))
	if err != nil {
		t.Fatal(err)
	}
	registration.Header.Set("Content-Type", "application/json")
	registered, data := doAppRequest(t, client, registration, http.StatusCreated)
	var third, member dto.UserResponse
	if err := json.Unmarshal(data, &third); err != nil {
		t.Fatal(err)
	}
	thirdCookies := registered.Cookies()
	if len(thirdCookies) != 1 {
		t.Fatal("registration must create a session")
	}
	thirdCookie := thirdCookies[0]
	if err := json.Unmarshal(request(http.MethodGet, "/users/me", "", memberCookie, 200), &member); err != nil {
		t.Fatal(err)
	}
	var group dto.ConversationGroupResponse
	if err := json.Unmarshal(request(http.MethodPost, "/conversations/group", `{"name":"Чтение","usernames":["anna","petr"]}`, ownerCookie, 201), &group); err != nil {
		t.Fatal(err)
	}
	groupID := strconv.FormatInt(group.ID, 10)
	path := "/conversations/" + groupID
	invitationPath := "/conversations/invitations/" + groupID
	request(http.MethodPatch, invitationPath, `{"status":"accepted"}`, memberCookie, 204)
	var history dto.ConversationMessagePageResponse
	if err := json.Unmarshal(request(http.MethodGet, path+"/messages", "", ownerCookie, 200), &history); err != nil || len(history.Messages) != 1 {
		t.Fatalf("initial history = (%+v, %v), want a join record", history, err)
	}
	older := sendAppConversationMessage(t, ctx, client, baseURL+path, ownerCookie, "Первое сообщение")
	newer := sendAppConversationMessage(t, ctx, client, baseURL+path, ownerCookie, "Второе сообщение")
	readersPath := func(messageID int64) string {
		return path + "/messages/" + strconv.FormatInt(messageID, 10) + "/readers"
	}
	setMarker := func(cookie *http.Cookie, messageID int64, status int) {
		t.Helper()
		request(http.MethodPut, path+"/messages/read-marker",
			`{"message_id":`+strconv.FormatInt(messageID, 10)+`}`, cookie, status)
	}
	assertReaders := func(messageID int64, want ...dto.ConversationGroupMemberResponse) {
		t.Helper()
		var got []dto.ConversationGroupMemberResponse
		data := request(http.MethodGet, readersPath(messageID), "", ownerCookie, 200)
		if err := json.Unmarshal(data, &got); err != nil || got == nil || !slices.Equal(got, want) {
			t.Fatalf("readers of %d = (%s, %v), want %+v", messageID, data, err, want)
		}
	}
	assertMarker := func(cookie *http.Cookie, wantID int64) {
		t.Helper()
		items := readAppConversationList(t, ctx, client, baseURL, cookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == group.ID })
		if index < 0 || items[index].PeerLastReadMessageID != nil {
			t.Fatalf("list = %+v, want group %d without a peer marker", items, group.ID)
		}
		marker := items[index].GroupMaxReadMessageID
		if (wantID == 0 && marker != nil) || (wantID != 0 && (marker == nil || *marker != wantID)) {
			t.Fatalf("group read marker = %v, want %d (0 means absent)", marker, wantID)
		}
		for _, item := range items {
			if item.Type != conversation.TypeGroup && item.GroupMaxReadMessageID != nil {
				t.Fatalf("non-group conversation %d exposes a group read marker", item.ID)
			}
		}
	}
	assertReaders(older.ID)
	assertMarker(ownerCookie, 0)
	request(http.MethodGet, readersPath(older.ID), "", nil, 401)
	missing := request(http.MethodGet, readersPath(9223372036854775807), "", ownerCookie, 404)
	for _, denied := range [][]byte{
		request(http.MethodGet, readersPath(older.ID), "", memberCookie, 404),
		request(http.MethodGet, readersPath(older.ID), "", thirdCookie, 404),
		request(http.MethodGet, readersPath(history.Messages[0].ID), "", memberCookie, 404),
	} {
		if string(denied) != string(missing) {
			t.Fatal("inaccessible and missing messages must produce identical responses")
		}
	}
	request(http.MethodPatch, invitationPath, `{"status":"accepted"}`, thirdCookie, 204)
	thirdMessage := sendAppConversationMessage(t, ctx, client, baseURL+path, thirdCookie, "Сообщение участника")
	if data := request(http.MethodGet, readersPath(thirdMessage.ID), "", thirdCookie, 200); strings.TrimSpace(string(data)) != "[]" {
		t.Fatalf("member's own message readers = %s, want []", data)
	}
	setMarker(ownerCookie, newer.ID, 204)
	assertMarker(ownerCookie, 0)
	assertMarker(memberCookie, newer.ID)
	assertMarker(thirdCookie, newer.ID)
	assertReaders(newer.ID)

	memberReader := dto.ConversationGroupMemberResponse{UserID: member.ID, Username: member.Username}
	thirdReader := dto.ConversationGroupMemberResponse{UserID: third.ID, Username: third.Username}
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	eventsURL := baseURL + "/conversations/events"
	openStreams := func(streamCtx context.Context) []io.ReadCloser {
		t.Helper()
		return []io.ReadCloser{
			openConversationEventStream(t, streamCtx, eventClient, eventsURL, ownerCookie),
			openConversationEventStream(t, streamCtx, eventClient, eventsURL, alternateCookie),
			openConversationEventStream(t, streamCtx, eventClient, eventsURL, memberCookie),
			openConversationEventStream(t, streamCtx, eventClient, eventsURL, thirdCookie),
		}
	}
	assertSignals := func(streams []io.ReadCloser) {
		t.Helper()
		for _, stream := range streams {
			assertEventFrame(t, stream, conversationsChangedFrame)
		}
	}
	assertNoSignals := func(stop context.CancelFunc, streams []io.ReadCloser) {
		t.Helper()
		timer := time.AfterFunc(200*time.Millisecond, stop)
		defer timer.Stop()
		for _, stream := range streams {
			if rest, err := io.ReadAll(stream); len(rest) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
				t.Fatalf("unexpected list events: data=%q, error=%v", rest, err)
			}
		}
	}
	streamCtx, stopStreams := context.WithCancel(ctx)
	defer stopStreams()
	streams := openStreams(streamCtx)
	setMarker(memberCookie, older.ID, 204)
	assertSignals(streams)
	assertMarker(ownerCookie, older.ID)
	assertMarker(alternateCookie, older.ID)
	assertReaders(older.ID, memberReader)
	assertReaders(newer.ID)
	setMarker(memberCookie, older.ID, 204)
	setMarker(memberCookie, history.Messages[0].ID, 204)
	setMarker(memberCookie, 9223372036854775807, 404)
	assertNoSignals(stopStreams, streams)

	// Recover a marker advanced while the subscribers were disconnected.
	setMarker(thirdCookie, newer.ID, 204)
	reconnectCtx, stopReconnect := context.WithCancel(ctx)
	defer stopReconnect()
	streams = openStreams(reconnectCtx)
	assertMarker(ownerCookie, newer.ID)
	assertMarker(alternateCookie, newer.ID)
	assertReaders(older.ID, memberReader, thirdReader)
	assertReaders(newer.ID, thirdReader)

	request(http.MethodDelete, path+"/members/"+strconv.FormatInt(third.ID, 10), "", ownerCookie, 204)
	assertSignals(streams)
	assertMarker(ownerCookie, older.ID)
	assertReaders(older.ID, memberReader)
	assertReaders(newer.ID)
	if denied := request(http.MethodGet, readersPath(thirdMessage.ID), "", thirdCookie, 404); string(denied) != string(missing) {
		t.Fatal("former author and missing message must produce identical responses")
	}
	if slices.ContainsFunc(readAppConversationList(t, ctx, client, baseURL, thirdCookie), func(item dto.ConversationListItemResponse) bool { return item.ID == group.ID }) {
		t.Fatal("group must disappear from the removed member's list")
	}
	setMarker(thirdCookie, newer.ID, 404)
	setMarker(memberCookie, newer.ID, 204)
	assertSignals(streams[:3])
	assertMarker(ownerCookie, newer.ID)
	assertReaders(newer.ID, memberReader)
	assertNoSignals(stopReconnect, streams[3:])

	request(http.MethodPost, path+"/invitations", `{"usernames":["petr"]}`, ownerCookie, 204)
	request(http.MethodPatch, invitationPath, `{"status":"accepted"}`, thirdCookie, 204)
	assertReaders(older.ID, memberReader)
	assertReaders(newer.ID, memberReader)
}
