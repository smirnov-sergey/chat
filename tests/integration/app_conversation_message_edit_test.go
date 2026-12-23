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

const messagesEditedFrame = "event: messages_edited\ndata: {}\n\n"

func testAppConversationMessageEditing(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string, ownerCookie, alternateCookie, memberCookie *http.Cookie) {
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
		if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" {
			t.Fatal("response must disable caching without replacing the session")
		}
		return data
	}
	conversationPath := func(id int64) string { return "/conversations/" + strconv.FormatInt(id, 10) }
	messagePath := func(id, messageID int64) string {
		return conversationPath(id) + "/messages/" + strconv.FormatInt(messageID, 10)
	}
	createConversation := func(kind, body string, status int) int64 {
		t.Helper()
		var result dto.ConversationResponse
		if err := json.Unmarshal(request(http.MethodPost, "/conversations/"+kind, body, ownerCookie, status), &result); err != nil || result.ID <= 0 {
			t.Fatalf("create %s = (%+v, %v)", kind, result, err)
		}
		return result.ID
	}
	readPage := func(path string, cookie *http.Cookie) dto.ConversationMessagePageResponse {
		t.Helper()
		var page dto.ConversationMessagePageResponse
		if err := json.Unmarshal(request(http.MethodGet, path, "", cookie, 200), &page); err != nil || page.Messages == nil {
			t.Fatalf("read messages = (%+v, %v)", page, err)
		}
		return page
	}
	editMessage := func(id, messageID int64, text string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		body, err := json.Marshal(dto.ConversationMessageEditRequest{Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return request(http.MethodPatch, messagePath(id, messageID), string(body), cookie, status)
	}
	assertMessage := func(got, want dto.ConversationMessageResponse) {
		t.Helper()
		if got.ID != want.ID || got.ConversationID != want.ConversationID || got.SenderUserID != want.SenderUserID ||
			got.ClientMessageID != want.ClientMessageID || got.Kind != want.Kind || got.Text != want.Text || !got.CreatedAt.Equal(want.CreatedAt) ||
			(got.EditedAt == nil) != (want.EditedAt == nil) || (got.EditedAt != nil && !got.EditedAt.Equal(*want.EditedAt)) {
			t.Fatalf("message = %+v, want %+v", got, want)
		}
	}
	edit := func(original dto.ConversationMessageResponse, text string, cookie *http.Cookie) dto.ConversationMessageResponse {
		t.Helper()
		var got dto.ConversationMessageResponse
		before := time.Now().UTC().Truncate(time.Microsecond)
		data := editMessage(original.ConversationID, original.ID, text, cookie, 200)
		if err := json.Unmarshal(data, &got); err != nil || got.EditedAt == nil || got.EditedAt.Before(before) || got.EditedAt.After(time.Now()) || got.SenderUsername != "ivan" {
			t.Fatalf("edited response = (%s, %v), want a message with an edit timestamp", data, err)
		}
		want := original
		want.Text = text
		want.EditedAt = got.EditedAt
		assertMessage(got, want)
		return got
	}

	groupID := createConversation("group", `{"name":"Редактирование сообщений","usernames":["anna"]}`, 201)
	groupPath := conversationPath(groupID)
	request(http.MethodPatch, "/conversations/invitations/"+strconv.FormatInt(groupID, 10), `{"status":"accepted"}`, memberCookie, 204)
	initial := readPage(groupPath+"/messages", ownerCookie)
	if len(initial.Messages) != 1 || initial.Messages[0].Kind != conversation.MessageKindJoinedByInvitation {
		t.Fatalf("initial group history = %+v, want the join record", initial)
	}
	anchor := sendAppConversationMessage(t, ctx, client, baseURL+groupPath, ownerCookie, "Предыдущее сообщение")
	const originalTerm = "исходныйтекст"
	const editedTerm = "исправленныйтекст"
	target := sendAppConversationMessage(t, ctx, client, baseURL+groupPath, ownerCookie, "@anna "+originalTerm)
	if target.EditedAt != nil {
		t.Fatal("new message already has an edit timestamp")
	}
	request(http.MethodPut, groupPath+"/messages/read-marker", `{"message_id":`+strconv.FormatInt(target.ID, 10)+`}`, memberCookie, 204)
	directID := createConversation("direct", `{"recipient_username":"anna"}`, 200)
	direct := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(directID), ownerCookie, "Редактирование в диалоге")
	personalID := createConversation("personal", "", 200)
	personal := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(personalID), ownerCookie, "Редактирование в Избранном")
	listOrder := func(cookie *http.Cookie) []int64 {
		t.Helper()
		var ids []int64
		for _, item := range readAppConversationList(t, ctx, client, baseURL, cookie) {
			ids = append(ids, item.ID)
		}
		return ids
	}
	ownerOrder, memberOrder := listOrder(ownerCookie), listOrder(memberCookie)

	readMention := func() *dto.NotificationResponse {
		t.Helper()
		var page dto.NotificationPageResponse
		if err := json.Unmarshal(request(http.MethodGet, "/notifications", "", memberCookie, 200), &page); err != nil {
			t.Fatal(err)
		}
		var mention *dto.NotificationResponse
		for _, item := range page.Notifications {
			if item.Kind == notification.KindUserMention && item.ConversationMessageID != nil && *item.ConversationMessageID == target.ID {
				if mention != nil {
					t.Fatal("duplicate mention notification")
				}
				mention = &item
			}
		}
		return mention
	}
	waitForMention := func() *dto.NotificationResponse {
		t.Helper()
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			if mention := readMention(); mention != nil {
				return mention
			}
			select {
			case <-waitCtx.Done():
				t.Fatal("mention notification did not appear")
				return nil
			case <-ticker.C:
			}
		}
	}
	mention := waitForMention()
	request(http.MethodPut, "/notifications/"+strconv.FormatInt(mention.ID, 10)+"/read", "", memberCookie, 204)
	read := readMention()
	if read == nil || read.ID != mention.ID || read.ReadAt == nil {
		t.Fatalf("read mention = %+v, want original notification marked read", read)
	}

	// Открываем потоки после отправки сообщений и продвижения отметки чтения.
	eventClient := &http.Client{Transport: client.Transport, Timeout: 5 * time.Second}
	streamCtx, stopStreams := context.WithCancel(ctx)
	defer stopStreams()
	var streams []io.ReadCloser
	for _, cookie := range []*http.Cookie{ownerCookie, alternateCookie, memberCookie} {
		streams = append(streams,
			openConversationEventStream(t, streamCtx, eventClient, baseURL+groupPath+"/events", cookie),
			openConversationEventStream(t, streamCtx, eventClient, baseURL+"/conversations/events", cookie))
	}
	missing := editMessage(groupID, 9223372036854775807, "Недоступно", ownerCookie, 404)
	for _, denied := range [][]byte{
		editMessage(groupID, target.ID, "Чужое сообщение", memberCookie, 404),
		editMessage(groupID, initial.Messages[0].ID, "Системная запись", memberCookie, 404),
		editMessage(directID, target.ID, "Другая переписка", ownerCookie, 404),
		editMessage(personalID, personal.ID, "Чужое Избранное", memberCookie, 404),
	} {
		if string(denied) != string(missing) {
			t.Fatal("inaccessible and missing messages must produce identical responses")
		}
	}
	editMessage(groupID, target.ID, "Без сессии", nil, 401)
	editMessage(groupID, target.ID, " \n\t", ownerCookie, 400)
	first := edit(target, "  @Anna "+editedTerm+"\n", alternateCookie)
	for i := 0; i < len(streams); i += 2 {
		assertEventFrame(t, streams[i], messagesEditedFrame)
		assertEventFrame(t, streams[i+1], conversationsChangedFrame)
	}
	var unchanged dto.ConversationMessageResponse
	if err := json.Unmarshal(editMessage(groupID, target.ID, first.Text, ownerCookie, 200), &unchanged); err != nil {
		t.Fatal(err)
	}
	assertMessage(unchanged, first)
	timer := time.AfterFunc(200*time.Millisecond, stopStreams)
	defer timer.Stop()
	for _, stream := range streams {
		if rest, err := io.ReadAll(stream); len(rest) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
			t.Fatalf("unexpected events: data=%q, error=%v", rest, err)
		}
	}
	if retained := readMention(); retained == nil || retained.ID != read.ID || retained.ReadAt == nil || !retained.ReadAt.Equal(*read.ReadAt) {
		t.Fatalf("retained mention = %+v, want its original read state", retained)
	}

	assertGroupHistory := func(want dto.ConversationMessageResponse, term string) {
		t.Helper()
		for _, cookie := range []*http.Cookie{ownerCookie, alternateCookie, memberCookie} {
			page := readPage(groupPath+"/messages", cookie)
			if len(page.Messages) != 3 || page.NextCursor != nil || page.Messages[1].ID != anchor.ID || page.Messages[2].ID != initial.Messages[0].ID {
				t.Fatalf("history = %+v, want original message order", page)
			}
			assertMessage(page.Messages[0], want)
			for _, suffix := range []string{"/messages?after_id=" + strconv.FormatInt(anchor.ID, 10), "/messages/search?q=" + url.QueryEscape(term)} {
				page := readPage(groupPath+suffix, cookie)
				if len(page.Messages) != 1 || page.NextCursor != nil {
					t.Fatalf("history in %s = %+v, want one edited message", suffix, page)
				}
				assertMessage(page.Messages[0], want)
			}
			if page := readPage(groupPath+"/messages/search?q="+url.QueryEscape(originalTerm), cookie); len(page.Messages) != 0 {
				t.Fatal("search still returns the previous text")
			}
			items := readAppConversationList(t, ctx, client, baseURL, cookie)
			index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == groupID })
			if index < 0 || items[index].LastMessage == nil || items[index].HasUnread || items[index].FirstUnreadMessageID != nil {
				t.Fatalf("conversation preview or unread state changed: %+v", items)
			}
			assertMessage(*items[index].LastMessage, want)
			if cookie != memberCookie && (items[index].GroupMaxReadMessageID == nil || *items[index].GroupMaxReadMessageID != target.ID) {
				t.Fatalf("read receipt changed after edit: %+v", items[index])
			}
		}
		if !slices.Equal(listOrder(ownerCookie), ownerOrder) || !slices.Equal(listOrder(memberCookie), memberOrder) {
			t.Fatal("editing must preserve conversation list order")
		}
		var readers []dto.ConversationGroupMemberResponse
		if err := json.Unmarshal(request(http.MethodGet, messagePath(groupID, target.ID)+"/readers", "", ownerCookie, 200), &readers); err != nil ||
			len(readers) != 1 || readers[0].UserID != initial.Messages[0].SenderUserID || readers[0].Username != "anna" {
			t.Fatalf("readers after edit = (%+v, %v), want Anna", readers, err)
		}
	}
	assertGroupHistory(first, editedTerm)

	// При обрыве потока изменение старой записи восстанавливается чтением её диапазона.
	second := edit(first, "текстпослеобрыва", ownerCookie)
	if removed := readMention(); removed != nil {
		t.Fatalf("removed mention is still visible: %+v", removed)
	}
	reconnectCtx, stopReconnect := context.WithCancel(ctx)
	defer stopReconnect()
	stream := openConversationEventStream(t, reconnectCtx, eventClient, baseURL+groupPath+"/events", memberCookie)
	assertGroupHistory(second, second.Text)
	third := edit(second, "@anna восстановленноеупоминание", alternateCookie)
	assertEventFrame(t, stream, messagesEditedFrame)
	stopReconnect()
	newMention := waitForMention()
	if newMention.ID == mention.ID || newMention.ReadAt != nil {
		t.Fatalf("reintroduced mention = %+v, want a new unread notification", newMention)
	}
	assertGroupHistory(third, "восстановленноеупоминание")

	retry := func(text string, status int) []byte {
		t.Helper()
		body, err := json.Marshal(dto.ConversationMessageRequest{Text: text, ClientMessageID: target.ClientMessageID})
		if err != nil {
			t.Fatal(err)
		}
		return request(http.MethodPost, groupPath+"/messages", string(body), alternateCookie, status)
	}
	var repeated dto.ConversationMessageResponse
	if err := json.Unmarshal(retry(target.Text, 201), &repeated); err != nil {
		t.Fatal(err)
	}
	assertMessage(repeated, third)
	retry(third.Text, 409)
	assertGroupHistory(third, "восстановленноеупоминание")
	var tasks, notifications int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1),
		(SELECT count(*) FROM notifications WHERE conversation_message_id = $1)`, target.ID).
		Scan(&tasks, &notifications); err != nil || tasks != 0 || notifications != 1 {
		t.Fatalf("mentions after retry = (%d tasks, %d notifications, %v), want one notification", tasks, notifications, err)
	}

	request(http.MethodDelete, messagePath(groupID, target.ID)+"?scope=self", "", ownerCookie, 204)
	editMessage(groupID, target.ID, "После удаления у себя", alternateCookie, 404)
	request(http.MethodDelete, messagePath(groupID, target.ID)+"?scope=all", "", alternateCookie, 204)
	editMessage(groupID, target.ID, "После удаления у всех", ownerCookie, 404)
	retry(target.Text, 410)

	formerMessage := sendAppConversationMessage(t, ctx, client, baseURL+groupPath, memberCookie, "Сообщение участника")
	request(http.MethodDelete, groupPath+"/members/"+strconv.FormatInt(formerMessage.SenderUserID, 10), "", ownerCookie, 204)
	editMessage(groupID, formerMessage.ID, "После исключения", memberCookie, 404)

	for _, tt := range []struct {
		message dto.ConversationMessageResponse
		cookie  *http.Cookie
	}{
		{direct, memberCookie},
		{personal, ownerCookie},
	} {
		edited := edit(tt.message, "Исправление", ownerCookie)
		page := readPage(conversationPath(tt.message.ConversationID)+"/messages?after_id="+strconv.FormatInt(tt.message.ID-1, 10), tt.cookie)
		if len(page.Messages) != 1 {
			t.Fatalf("history = %+v, want one edited message", page)
		}
		assertMessage(page.Messages[0], edited)
	}

	// При конкурентном редактировании и удалении результатом остаётся удалённое сообщение.
	racing := sendAppConversationMessage(t, ctx, client, baseURL+conversationPath(directID), ownerCookie, "Конкурентное изменение")
	racingPath := messagePath(directID, tracing.ID)
	editReq, err := http.NewRequestWithContext(ctx, http.MethodPatch, baseURL+tracingPath, strings.NewReader(`{"text":"Исправление"}`))
	if err != nil {
		t.Fatal(err)
	}
	editReq.Header.Set("Content-Type", "application/json")
	editReq.AddCookie(alternateCookie)
	type editResult struct {
		status int
		body   []byte
		err    error
	}
	done := make(chan editResult, 1)
	go func() {
		response, err := client.Do(editReq)
		if err != nil {
			done <- editResult{err: err}
			return
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		done <- editResult{status: response.StatusCode, body: body, err: err}
	}()
	request(http.MethodDelete, tracingPath+"?scope=all", "", ownerCookie, 204)
	select {
	case got := <-done:
		if got.err != nil || (got.status != http.StatusOK && got.status != http.StatusNotFound) {
			t.Fatalf("concurrent edit = (%d, %s, %v), want 200 or 404", got.status, got.body, got.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, cookie := range []*http.Cookie{ownerCookie, memberCookie} {
		page := readPage(conversationPath(directID)+"/messages?after_id="+strconv.FormatInt(tracing.ID-1, 10), cookie)
		if len(page.Messages) != 0 {
			t.Fatalf("concurrently deleted message must be absent: %+v", page)
		}
	}
}
