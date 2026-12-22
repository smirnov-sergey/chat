//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	"chat/internal/model/notification"
)

const messagesDeletedFrame = "event: messages_deleted\ndata: {}\n\n"

func testAppConversationMessageDeletion(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string, ownerCookie, alternateCookie, memberCookie *http.Cookie) {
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
		if status == http.StatusNoContent && (len(data) != 0 || response.Header.Get("Cache-Control") != "no-store") {
			t.Fatal("deletion must return an empty response without caching")
		}
		return data
	}
	conversationPath := func(id int64) string { return "/conversations/" + strconv.FormatInt(id, 10) }
	messagePath := func(id, messageID int64) string {
		return conversationPath(id) + "/messages/" + strconv.FormatInt(messageID, 10)
	}
	deleteMessage := func(id, messageID int64, scope conversation.MessageDeletionScope, cookie *http.Cookie, status int) []byte {
		t.Helper()
		return request(http.MethodDelete, messagePath(id, messageID)+"?scope="+string(scope), "", cookie, status)
	}
	readPage := func(path string, cookie *http.Cookie) dto.ConversationMessagePageResponse {
		t.Helper()
		var page dto.ConversationMessagePageResponse
		if err := json.Unmarshal(request(http.MethodGet, path, "", cookie, 200), &page); err != nil || page.Messages == nil {
			t.Fatalf("read messages = (%+v, %v)", page, err)
		}
		return page
	}
	createConversation := func(kind, body string, status int) int64 {
		t.Helper()
		var result dto.ConversationResponse
		if err := json.Unmarshal(request(http.MethodPost, "/conversations/"+kind, body, ownerCookie, status), &result); err != nil || result.ID <= 0 {
			t.Fatalf("create %s = (%+v, %v)", kind, result, err)
		}
		return result.ID
	}
	groupID := createConversation("group", `{"name":"Удаление сообщений","usernames":["anna"]}`, 201)
	groupPath := conversationPath(groupID)
	request(http.MethodPatch, "/conversations/invitations/"+strconv.FormatInt(groupID, 10), `{"status":"accepted"}`, memberCookie, 204)
	initial := readPage(groupPath+"/messages", ownerCookie)
	if len(initial.Messages) != 1 || initial.Messages[0].Kind != conversation.MessageKindJoinedByInvitation {
		t.Fatalf("initial group history = %+v, want the join record", initial)
	}
	anchor := sendAppConversationMessage(t, ctx, client, baseURL+groupPath, ownerCookie, "Предыдущее сообщение")
	request(http.MethodPut, groupPath+"/messages/read-marker", `{"message_id":`+strconv.FormatInt(anchor.ID, 10)+`}`, memberCookie, 204)
	const term = "удаляемыйтекст"
	target := sendAppConversationMessage(t, ctx, client, baseURL+groupPath, ownerCookie, "@anna "+term)
	assertVisibility := func(cookie *http.Cookie, visible bool, unread bool) {
		t.Helper()
		for _, suffix := range []string{"/messages", "/messages?after_id=" + strconv.FormatInt(anchor.ID, 10), "/messages/search?q=" + url.QueryEscape(term)} {
			page := readPage(groupPath+suffix, cookie)
			found := slices.ContainsFunc(page.Messages, func(message dto.ConversationMessageResponse) bool { return message.ID == target.ID })
			if found != visible {
				t.Fatalf("visibility in %s = %t, want %t; messages=%+v", suffix, found, visible, page.Messages)
			}
		}
		items := readAppConversationList(t, ctx, client, baseURL, cookie)
		index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == groupID })
		wantLastID := anchor.ID
		if visible {
			wantLastID = target.ID
		}
		if index < 0 || items[index].LastMessage == nil || items[index].LastMessage.ID != wantLastID || items[index].HasUnread != unread {
			t.Fatalf("conversation preview = %+v, want message %d and unread=%t", items, wantLastID, unread)
		}
	}
	assertVisibility(ownerCookie, true, false)
	assertVisibility(memberCookie, true, true)
	request(http.MethodGet, messagePath(groupID, target.ID)+"/readers", "", ownerCookie, 200)

	// Дожидаемся реального уведомления фонового обработчика.
	waitCtx, stopWaiting := context.WithTimeout(ctx, 5*time.Second)
	defer stopWaiting()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var count int
		if err := db.QueryRowContext(waitCtx, `SELECT count(*) FROM notifications WHERE conversation_message_id = $1 AND kind = $2`, target.ID, notification.KindUserMention).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			break
		}
		select {
		case <-waitCtx.Done():
			t.Fatal("mention notification did not appear")
		case <-ticker.C:
		}
	}
	assertMentions := func(want int) {
		t.Helper()
		var notifications, tasks int
		if err := db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM notifications WHERE conversation_message_id = $1),
			(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1)`, target.ID).
			Scan(&notifications, &tasks); err != nil || notifications != want || tasks != 0 {
			t.Fatalf("mentions = (%d notifications, %d tasks, %v), want %d notifications and no tasks", notifications, tasks, err, want)
		}
	}
	retryBody, err := json.Marshal(dto.ConversationMessageRequest{Text: target.Text, ClientMessageID: target.ClientMessageID})
	if err != nil {
		t.Fatal(err)
	}
	assertRetryRejected := func() {
		t.Helper()
		request(http.MethodPost, groupPath+"/messages", string(retryBody), alternateCookie, http.StatusGone)
	}

	// Открываем потоки после создания сообщений, чтобы получать только события удаления.
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	openStreams := func(streamCtx context.Context) []io.ReadCloser {
		t.Helper()
		var streams []io.ReadCloser
		for _, cookie := range []*http.Cookie{ownerCookie, alternateCookie, memberCookie} {
			streams = append(streams,
				openConversationEventStream(t, streamCtx, eventClient, baseURL+groupPath+"/events", cookie),
				openConversationEventStream(t, streamCtx, eventClient, baseURL+"/conversations/events", cookie))
		}
		return streams
	}
	assertNoEvents := func(streams []io.ReadCloser, stop context.CancelFunc) {
		t.Helper()
		timer := time.AfterFunc(200*time.Millisecond, stop)
		defer timer.Stop()
		for _, stream := range streams {
			if rest, err := io.ReadAll(stream); len(rest) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
				t.Fatalf("unexpected events: data=%q, error=%v", rest, err)
			}
		}
	}
	streamCtx, stopStreams := context.WithCancel(ctx)
	defer stopStreams()
	streams := openStreams(streamCtx)
	deleteMessage(groupID, target.ID, conversation.MessageDeletionScopeAll, memberCookie, 404)
	deleteMessage(groupID, initial.Messages[0].ID, conversation.MessageDeletionScopeAll, memberCookie, 404)
	deleteMessage(groupID, target.ID, conversation.MessageDeletionScopeSelf, nil, 401)
	deleteMessage(groupID, target.ID, conversation.MessageDeletionScopeSelf, ownerCookie, 204)
	for i := 0; i < 4; i += 2 {
		assertEventFrame(t, streams[i], messagesDeletedFrame)
		assertEventFrame(t, streams[i+1], conversationsChangedFrame)
	}
	deleteMessage(groupID, target.ID, conversation.MessageDeletionScopeSelf, alternateCookie, 204)
	assertNoEvents(streams, stopStreams)
	assertVisibility(ownerCookie, false, false)
	assertVisibility(alternateCookie, false, false)
	assertVisibility(memberCookie, true, true)
	assertMentions(1)
	assertRetryRejected()
	request(http.MethodGet, messagePath(groupID, target.ID)+"/readers", "", ownerCookie, 404)

	streamCtx, stopGlobal := context.WithCancel(ctx)
	defer stopGlobal()
	streams = openStreams(streamCtx)
	deleteMessage(groupID, target.ID, conversation.MessageDeletionScopeAll, alternateCookie, 204)
	for i := 0; i < len(streams); i += 2 {
		assertEventFrame(t, streams[i], messagesDeletedFrame)
		assertEventFrame(t, streams[i+1], conversationsChangedFrame)
	}
	deleteMessage(groupID, target.ID, conversation.MessageDeletionScopeAll, ownerCookie, 204)
	assertNoEvents(streams, stopGlobal)
	assertVisibility(ownerCookie, false, false)
	assertVisibility(memberCookie, false, false)
	assertMentions(0)
	assertRetryRejected()
	var text sql.NullString
	var deletedAt sql.NullTime
	var storedClientID string
	if err := db.QueryRowContext(ctx, `SELECT text, deleted_at, client_message_id::text FROM conversations_messages WHERE id = $1`, target.ID).
		Scan(&text, &deletedAt, &storedClientID); err != nil || text.Valid || !deletedAt.Valid || storedClientID != target.ClientMessageID {
		t.Fatalf("deleted message = (%v, %v, %q, %v), want cleared content and preserved client ID", text, deletedAt, storedClientID, err)
	}

	// Проверяем те же операции в личной переписке и в сохранённых сообщениях.
	directID := createConversation("direct", `{"recipient_username":"anna"}`, 200)
	direct := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(directID), ownerCookie, "Удаление в диалоге")
	deleteMessage(directID, target.ID, conversation.MessageDeletionScopeAll, ownerCookie, 404)
	deleteMessage(directID, direct.ID, conversation.MessageDeletionScopeSelf, ownerCookie, 204)
	for _, tt := range []struct {
		cookie  *http.Cookie
		visible bool
	}{{ownerCookie, false}, {memberCookie, true}} {
		page := readPage(conversationPath(directID)+"/messages", tt.cookie)
		if found := slices.ContainsFunc(page.Messages, func(message dto.ConversationMessageResponse) bool { return message.ID == direct.ID }); found != tt.visible {
			t.Fatalf("direct message visibility after self deletion = %t, want %t", found, tt.visible)
		}
	}
	deleteMessage(directID, direct.ID, conversation.MessageDeletionScopeAll, ownerCookie, 204)
	if page := readPage(conversationPath(directID)+"/messages", memberCookie); slices.ContainsFunc(page.Messages, func(message dto.ConversationMessageResponse) bool { return message.ID == direct.ID }) {
		t.Fatal("globally deleted direct message is still visible")
	}
	personalID := createConversation("personal", "", 200)
	personal := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(personalID), ownerCookie, "Удаление сохранённого сообщения")
	deleteMessage(personalID, personal.ID, conversation.MessageDeletionScopeAll, memberCookie, 404)
	deleteMessage(personalID, personal.ID, conversation.MessageDeletionScopeSelf, ownerCookie, 400)
	deleteMessage(personalID, personal.ID, conversation.MessageDeletionScopeAll, ownerCookie, 204)
	if page := readPage(conversationPath(personalID)+"/messages", ownerCookie); slices.ContainsFunc(page.Messages, func(message dto.ConversationMessageResponse) bool { return message.ID == personal.ID }) {
		t.Fatal("deleted personal message is still visible")
	}
}
