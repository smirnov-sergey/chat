//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/repository"
)

func testAppConversationMessageSearch(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string, ownerCookie, memberCookie *http.Cookie) {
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
		response, data := doAppRequest(t, client, req, status)
		if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" ||
			(status != http.StatusNoContent && response.Header.Get("Content-Type") != "application/json") {
			t.Fatalf("unexpected response headers: %v", response.Header)
		}
		return data
	}
	createConversation := func(kind, body string, status int) int64 {
		t.Helper()
		var result dto.ConversationResponse
		if err := json.Unmarshal(request(http.MethodPost, "/conversations/"+kind, body, ownerCookie, status), &result); err != nil || result.ID <= 0 {
			t.Fatalf("create %s = (%+v, %v)", kind, result, err)
		}
		return result.ID
	}
	directID := createConversation("direct", `{"recipient_username":"anna"}`, 200)
	personalID := createConversation("personal", "", 200)
	groupID := createConversation("group", `{"name":"Поиск","usernames":["anna"]}`, 201)
	conversationPath := func(id int64) string { return "/conversations/" + strconv.FormatInt(id, 10) }
	search := func(id int64, query string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		return request(http.MethodGet, conversationPath(id)+"/messages/search?"+query+"&user_id=999", "", cookie, status)
	}
	read := func(id int64, query string, beforeID *int64, cookie *http.Cookie) dto.ConversationMessagePageResponse {
		t.Helper()
		params := "q=" + url.QueryEscape(query)
		if beforeID != nil {
			params += "&before_id=" + strconv.FormatInt(*beforeID, 10)
		}
		var page dto.ConversationMessagePageResponse
		if err := json.Unmarshal(search(id, params, cookie, 200), &page); err != nil || page.Messages == nil {
			t.Fatalf("search page = (%+v, %v), want a message array", page, err)
		}
		return page
	}
	assertPage := func(page dto.ConversationMessagePageResponse, want []dto.ConversationMessageResponse, nextID *int64) {
		t.Helper()
		if !slices.Equal(page.Messages, want) || (page.NextCursor == nil) != (nextID == nil) ||
			(nextID != nil && *page.NextCursor != *nextID) {
			t.Fatalf("search page = %+v, want messages %+v, cursor %v", page, want, nextID)
		}
	}
	const term = "поискчат"
	validQuery := "q=" + url.QueryEscape(term)
	missing := search(9223372036854775807, validQuery, memberCookie, 404)
	if got := search(groupID, validQuery, memberCookie, 404); string(got) != string(missing) {
		t.Fatal("pending invitation must not grant access to search")
	}
	if got := search(personalID, validQuery, memberCookie, 404); string(got) != string(missing) {
		t.Fatal("another user's personal history and missing history must produce identical responses")
	}
	search(groupID, validQuery, nil, 401)
	request(http.MethodPatch, "/conversations/invitations/"+strconv.FormatInt(groupID, 10), `{"status":"accepted"}`, memberCookie, 204)
	assertPage(read(groupID, "вступил", nil, ownerCookie), nil, nil)

	direct := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(directID), ownerCookie, "ПоискЧат в диалоге")
	direct.SenderUsername = "ivan"
	personal := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(personalID), ownerCookie, "ПоискЧат в заметке")
	personal.SenderUsername = "ivan"
	assertPage(read(directID, term, nil, memberCookie), []dto.ConversationMessageResponse{direct}, nil)
	assertPage(read(personalID, term, nil, ownerCookie), []dto.ConversationMessageResponse{personal}, nil)
	literal := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(groupID), ownerCookie, `Цена 100%_\!`)
	literal.SenderUsername = "ivan"
	sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(groupID), ownerCookie, "Цена 1000x!")
	assertPage(read(groupID, `100%_\!`, nil, memberCookie), []dto.ConversationMessageResponse{literal}, nil)
	assertPage(read(groupID, term, nil, memberCookie), nil, nil)

	users := repository.NewUserRepository(db)
	owner, err := users.GetByUsername(ctx, "ivan")
	if err != nil {
		t.Fatal(err)
	}
	member, err := users.GetByUsername(ctx, "anna")
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageRepository(db)
	var matches []dto.ConversationMessageResponse
	for i := 0; i < 52; i++ {
		sender := owner
		if i%2 != 0 {
			sender = member
		}
		clientMessageID := newTestClientMessageID(t)
		message := conversation.Message{
			ConversationID: groupID, SenderUserID: sender.ID, ClientMessageID: &clientMessageID,
			Text: fmt.Sprintf("ПоискЧат %d", i), CreatedAt: time.Now().UTC(),
		}
		if err := repo.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		message.SenderUsername = sender.Username
		matches = append(matches, dto.ToConversationMessageResponse(&message))
	}
	slices.Reverse(matches)
	first := read(groupID, "\u00a0 ПоИсКчАт \t", nil, ownerCookie)
	assertPage(first, matches[:50], &matches[49].ID)
	assertPage(read(groupID, term, nil, memberCookie), matches[:50], &matches[49].ID)
	sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(groupID), ownerCookie, "ПоискЧат между страницами")
	assertPage(read(groupID, term, first.NextCursor, ownerCookie), matches[50:], nil)
	assertPage(read(groupID, term, &matches[51].ID, ownerCookie), nil, nil)

	for _, query := range []string{
		"", "q=", "q=ab", "q=%FF", "q=ab%00c", "q=%ZZ", "q=first&q=second",
		"q=" + strings.Repeat("a", 101), validQuery + "&before_id=0", validQuery + "&before_id=-1",
		validQuery + "&before_id=1&before_id=2",
	} {
		search(groupID, query, ownerCookie, 400)
	}

	// Searching must not change read markers or notify conversation subscribers.
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	streamCtx, stopStreams := context.WithCancel(ctx)
	defer stopStreams()
	streams := []io.ReadCloser{
		openConversationEventStream(t, streamCtx, eventClient, baseURL+"/conversations/events", ownerCookie),
		openConversationEventStream(t, streamCtx, eventClient, baseURL+"/conversations/events", memberCookie),
		openConversationEventStream(t, streamCtx, eventClient, baseURL+conversationPath(groupID)+"/events", memberCookie),
	}
	assertPage(read(groupID, term, first.NextCursor, memberCookie), matches[50:], nil)
	var markerCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_members
		WHERE conversation_id = $1 AND last_read_message_id IS NOT NULL`, groupID).Scan(&markerCount); err != nil || markerCount != 0 {
		t.Fatalf("read markers after search = (%d, %v), want zero", markerCount, err)
	}
	timer := time.AfterFunc(200*time.Millisecond, stopStreams)
	defer timer.Stop()
	for _, stream := range streams {
		if data, err := io.ReadAll(stream); len(data) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
			t.Fatalf("unexpected events after search: data=%q, error=%v", data, err)
		}
	}

	request(http.MethodDelete, conversationPath(groupID)+"/members/"+strconv.FormatInt(member.ID, 10), "", ownerCookie, 204)
	if denied := search(groupID, validQuery, memberCookie, 404); string(denied) != string(missing) {
		t.Fatal("removed member and missing conversation must produce identical responses")
	}
}
