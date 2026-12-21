//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/notification"
)

func testAppMentionNotificationRetry(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string,
	ownerCookie, recipientCookie *http.Cookie) {
	t.Helper()
	waitCtx, stopWaiting := context.WithTimeout(ctx, 15*time.Second)
	defer stopWaiting()
	request := func(method, path, body string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(waitCtx, method, baseURL+path, strings.NewReader(body))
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
	data := request(http.MethodPost, "/conversations/group", `{"name":"Повтор уведомления","usernames":["anna"]}`, ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &group); err != nil || group.ID <= 0 {
		t.Fatalf("created group = (%s, %v)", data, err)
	}
	groupID := strconv.FormatInt(group.ID, 10)
	request(http.MethodPatch, "/conversations/invitations/"+groupID, `{"status":"accepted"}`, recipientCookie, http.StatusNoContent)

	if _, err := db.ExecContext(waitCtx, `
		ALTER TABLE notifications
		ADD CONSTRAINT app_reject_mention_notification CHECK (kind <> 'user_mention') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	const dropConstraint = "ALTER TABLE notifications DROP CONSTRAINT IF EXISTS app_reject_mention_notification"
	constraintActive := true
	defer func() {
		if constraintActive {
			if _, err := db.ExecContext(ctx, dropConstraint); err != nil {
				t.Errorf("remove mention notification constraint: %v", err)
			}
		}
	}()

	messagesPath := "/conversations/" + groupID + "/messages"
	const messageText = "@anna, сообщение сохранится"
	var message dto.ConversationMessageResponse
	data = request(http.MethodPost, messagesPath, appMessageBody(t, messageText), ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &message); err != nil || message.ID <= 0 || message.ConversationID != group.ID {
		t.Fatalf("created message = (%s, %v)", data, err)
	}

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var attempts int
		var lastError sql.NullString
		var failedAt sql.NullTime
		if err := db.QueryRowContext(waitCtx, `
			SELECT task_queue.attempts, task_queue.last_error, task_queue.failed_at
			FROM task_queue
				JOIN task_queue_user_mentions ON task_queue_user_mentions.task_id = task_queue.id
			WHERE task_queue_user_mentions.conversation_message_id = $1`, message.ID).
			Scan(&attempts, &lastError, &failedAt); err != nil {
			t.Fatalf("read mention task for message %d: %v", message.ID, err)
		}
		if attempts > 0 {
			if failedAt.Valid || !lastError.Valid || !strings.Contains(lastError.String, "app_reject_mention_notification") {
				t.Fatalf("mention task after failure: attempts = %d, last_error = %v, failed_at = %v", attempts, lastError, failedAt)
			}
			break
		}
		select {
		case <-waitCtx.Done():
			t.Fatal("worker did not record the failed attempt")
		case <-ticker.C:
		}
	}

	var history dto.ConversationMessagePageResponse
	data = request(http.MethodGet, messagesPath, "", recipientCookie, http.StatusOK)
	if err := json.Unmarshal(data, &history); err != nil || len(history.Messages) != 2 ||
		history.Messages[0].ID != message.ID || history.Messages[0].Text != messageText {
		t.Fatalf("history after failed notification = (%s, %v), want message %d", data, err, message.ID)
	}

	findMention := func() *dto.NotificationResponse {
		t.Helper()
		var page dto.NotificationPageResponse
		data := request(http.MethodGet, "/notifications", "", recipientCookie, http.StatusOK)
		if err := json.Unmarshal(data, &page); err != nil {
			t.Fatalf("read notifications = (%s, %v)", data, err)
		}
		for _, item := range page.Notifications {
			if item.ConversationID == group.ID && item.Kind == notification.KindUserMention {
				return &item
			}
		}
		return nil
	}
	if item := findMention(); item != nil {
		t.Fatalf("notification before retry = %+v, want none", item)
	}
	if _, err := db.ExecContext(waitCtx, dropConstraint); err != nil {
		t.Fatal(err)
	}
	constraintActive = false

	for {
		if item := findMention(); item != nil {
			if item.ConversationMessageID == nil || *item.ConversationMessageID != message.ID ||
				item.ReadAt != nil || !item.CreatedAt.Equal(message.CreatedAt) {
				t.Fatalf("notification after retry = %+v, want an unread mention for message %d", item, message.ID)
			}
			return
		}
		select {
		case <-waitCtx.Done():
			t.Fatalf("notification for message %d did not appear after retry", message.ID)
		case <-ticker.C:
		}
	}
}
