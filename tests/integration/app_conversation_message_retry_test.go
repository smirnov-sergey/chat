//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
)

func testAppConcurrentMessageRetries(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string,
	ownerCookie, alternateCookie, recipientCookie *http.Cookie) {
	t.Helper()
	request := func(method, path, body string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		_, data := doAppRequest(t, client, req, status)
		return data
	}

	var group dto.ConversationGroupResponse
	data := request(http.MethodPost, "/conversations/group", `{"name":"Повтор отправки","usernames":["anna"]}`, ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &group); err != nil || group.ID <= 0 {
		t.Fatalf("created group = (%s, %v)", data, err)
	}
	groupID := strconv.FormatInt(group.ID, 10)
	request(http.MethodPatch, "/conversations/invitations/"+groupID, `{"status":"accepted"}`, recipientCookie, http.StatusNoContent)
	messagesPath := "/conversations/" + groupID + "/messages"
	text := "@anna, сообщение с повторной отправкой"
	clientMessageID := newTestClientMessageID(t)
	body, err := json.Marshal(dto.ConversationMessageRequest{Text: text, ClientMessageID: clientMessageID})
	if err != nil {
		t.Fatal(err)
	}

	// Keep the worker from consuming the mention until both HTTP requests have finished.
	notificationLock, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer notificationLock.Rollback()
	if _, err := notificationLock.ExecContext(ctx, "LOCK TABLE notifications IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}

	requests := make([]*http.Request, 0, 2)
	for _, cookie := range []*http.Cookie{ownerCookie, alternateCookie} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+messagesPath, strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		requests = append(requests, req)
	}
	type result struct {
		message dto.ConversationMessageResponse
		err     error
	}
	start := make(chan struct{})
	done := make(chan result, len(requests))
	for _, req := range requests {
		go func() {
			<-start
			response, err := client.Do(req)
			if err != nil {
				done <- result{err: err}
				return
			}
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			if err != nil {
				done <- result{err: err}
				return
			}
			if response.StatusCode != http.StatusCreated {
				done <- result{err: fmt.Errorf("send returned HTTP %d: %s", response.StatusCode, data)}
				return
			}
			var message dto.ConversationMessageResponse
			err = json.Unmarshal(data, &message)
			done <- result{message, err}
		}()
	}
	close(start)
	var stored dto.ConversationMessageResponse
	for range requests {
		select {
		case got := <-done:
			if got.err != nil {
				t.Fatal(got.err)
			}
			if got.message.ID <= 0 || got.message.ClientMessageID != clientMessageID || got.message.ConversationID != group.ID ||
				got.message.SenderUserID != group.OwnerUserID || got.message.Kind != conversation.MessageKindSent || got.message.Text != text {
				t.Fatalf("unexpected send response: %+v", got.message)
			}
			if stored.ID == 0 {
				stored = got.message
			}
			if got.message.ID != stored.ID || !got.message.CreatedAt.Equal(stored.CreatedAt) {
				t.Fatalf("concurrent repeat = %+v, want the stored message %+v", got.message, stored)
			}
		case <-ctx.Done():
			t.Fatal("concurrent HTTP sends did not finish")
		}
	}

	var messageCount, taskCount int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM conversations_messages WHERE conversation_id = $1 AND kind = 'sent'),
		(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $2)`, group.ID, stored.ID).
		Scan(&messageCount, &taskCount); err != nil || messageCount != 1 || taskCount != 1 {
		t.Fatalf("concurrent sends = (%d messages, %d tasks, %v), want one message and one task", messageCount, taskCount, err)
	}
	if err := notificationLock.Commit(); err != nil {
		t.Fatal(err)
	}

	// Wait for the worker to atomically create the notification and remove the task.
	waitCtx, stopWaiting := context.WithTimeout(ctx, 5*time.Second)
	defer stopWaiting()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var notificationCount int
		if err := db.QueryRowContext(waitCtx, `SELECT
			(SELECT count(*) FROM notifications WHERE conversation_message_id = $1 AND kind = 'user_mention'),
			(SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1)`, stored.ID).
			Scan(&notificationCount, &taskCount); err != nil {
			t.Fatal(err)
		}
		if notificationCount == 1 && taskCount == 0 {
			break
		}
		select {
		case <-waitCtx.Done():
			t.Fatal("worker did not complete the mention notification")
		case <-ticker.C:
		}
	}

	// A repeat must not attempt to insert into the task queue after the first task was consumed.
	queueLock, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer queueLock.Rollback()
	if _, err := queueLock.ExecContext(ctx, "LOCK TABLE task_queue IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	var repeated dto.ConversationMessageResponse
	data = request(http.MethodPost, messagesPath, string(body), alternateCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &repeated); err != nil || repeated.ID != stored.ID ||
		repeated.ClientMessageID != clientMessageID || repeated.Text != text || !repeated.CreatedAt.Equal(stored.CreatedAt) {
		t.Fatalf("retry after notification = (%s, %v), want original message %+v", data, err, stored)
	}
	if err := queueLock.Commit(); err != nil {
		t.Fatal(err)
	}

	var history dto.ConversationMessagePageResponse
	data = request(http.MethodGet, messagesPath, "", recipientCookie, http.StatusOK)
	if err := json.Unmarshal(data, &history); err != nil || len(history.Messages) != 2 || history.NextCursor != nil ||
		history.Messages[0].ID != stored.ID || history.Messages[0].ClientMessageID != clientMessageID ||
		history.Messages[1].Kind != conversation.MessageKindJoinedByInvitation {
		t.Fatalf("recipient history = (%s, %v), want one text message and one join record", data, err)
	}
	var notifications dto.NotificationPageResponse
	data = request(http.MethodGet, "/notifications", "", recipientCookie, http.StatusOK)
	if err := json.Unmarshal(data, &notifications); err != nil {
		t.Fatal(err)
	}
	var mentions int
	for _, item := range notifications.Notifications {
		if item.ConversationID == group.ID && item.Kind == "user_mention" {
			mentions++
			if item.ConversationMessageID == nil || *item.ConversationMessageID != stored.ID || !item.CreatedAt.Equal(stored.CreatedAt) {
				t.Fatalf("unexpected mention notification: %+v", item)
			}
		}
	}
	if mentions != 1 {
		t.Fatalf("recipient has %d mention notifications, want one", mentions)
	}
}
