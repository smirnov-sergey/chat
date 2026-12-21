//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/notification"
	"chat/internal/repository"
)

func testAppNotifications(t *testing.T, ctx context.Context, client *http.Client, baseURL string, ownerCookie, recipientCookie *http.Cookie) {
	t.Helper()
	const listPath = "/notifications"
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
		_, data := doAppRequest(t, client, req, status)
		return data
	}

	request(http.MethodGet, listPath, "", nil, http.StatusUnauthorized)
	var group dto.ConversationGroupResponse
	data := request(http.MethodPost, "/conversations/group", `{"name":"Уведомления","usernames":["anna"]}`, ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &group); err != nil || group.ID <= 0 {
		t.Fatalf("created group = (%+v, %v)", group, err)
	}

	readNotifications := func(cookie *http.Cookie) []dto.NotificationResponse {
		t.Helper()
		var page dto.NotificationPageResponse
		data := request(http.MethodGet, listPath, "", cookie, http.StatusOK)
		if err := json.Unmarshal(data, &page); err != nil || page.Notifications == nil {
			t.Fatalf("notification list = %s, error = %v, want a page", data, err)
		}
		return page.Notifications
	}

	findGroupNotification := func(cookie *http.Cookie) *dto.NotificationResponse {
		t.Helper()
		items := readNotifications(cookie)
		index := slices.IndexFunc(items, func(item dto.NotificationResponse) bool {
			return item.ConversationID == group.ID
		})
		if index < 0 {
			return nil
		}
		return &items[index]
	}

	first := findGroupNotification(recipientCookie)
	if first == nil || first.ID <= 0 || first.Kind != "group_invitation" || first.ReadAt != nil || first.CreatedAt.IsZero() {
		t.Fatalf("recipient's notification = %+v, want an unread invitation to group %d", first, group.ID)
	}
	if item := findGroupNotification(ownerCookie); item != nil {
		t.Fatalf("owner received the recipient's notification: %+v", item)
	}

	readPath := listPath + "/" + strconv.FormatInt(first.ID, 10) + "/read"
	request(http.MethodPut, readPath, "", nil, http.StatusUnauthorized)
	request(http.MethodPut, readPath, "", ownerCookie, http.StatusNotFound)
	invitationPath := "/conversations/invitations/" + strconv.FormatInt(group.ID, 10)
	request(http.MethodPatch, invitationPath, `{"status":"declined"}`, recipientCookie, http.StatusNoContent)
	if item := findGroupNotification(recipientCookie); item == nil || item.ID != first.ID || item.ReadAt != nil {
		t.Fatalf("notification after declining the invitation = %+v, want unread notification %d", item, first.ID)
	}

	if body := request(http.MethodPut, readPath, "", recipientCookie, http.StatusNoContent); len(body) != 0 {
		t.Fatalf("mark read response has a body: %q", body)
	}
	read := findGroupNotification(recipientCookie)
	if read == nil || read.ID != first.ID || read.ReadAt == nil || read.ReadAt.IsZero() {
		t.Fatalf("notification after mark read = %+v, want read notification %d", read, first.ID)
	}
	request(http.MethodPut, readPath, "", recipientCookie, http.StatusNoContent)
	again := findGroupNotification(recipientCookie)
	if again == nil || again.ID != first.ID || again.ReadAt == nil || !again.ReadAt.Equal(*read.ReadAt) {
		t.Fatalf("notification after repeat = %+v, want original read time %v on notification %d", again, read.ReadAt, first.ID)
	}

	var mentionsGroup dto.ConversationGroupResponse
	data = request(http.MethodPost, "/conversations/group", `{"name":"Упоминания","usernames":["anna"]}`, ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &mentionsGroup); err != nil || mentionsGroup.ID <= 0 {
		t.Fatalf("created mentions group = (%+v, %v)", mentionsGroup, err)
	}
	groupID := strconv.FormatInt(mentionsGroup.ID, 10)
	messagesPath := "/conversations/" + groupID + "/messages"
	const messageText = "@Anna, привет! @ANNA и @ivan"
	readMentions := func(cookie *http.Cookie) []dto.NotificationResponse {
		t.Helper()
		var mentions []dto.NotificationResponse
		for _, item := range readNotifications(cookie) {
			if item.ConversationID == mentionsGroup.ID && item.Kind == "user_mention" {
				mentions = append(mentions, item)
			}
		}
		return mentions
	}

	request(http.MethodPost, messagesPath, appMessageBody(t, messageText), ownerCookie, http.StatusCreated)
	if mentions := readMentions(recipientCookie); len(mentions) != 0 {
		t.Fatalf("pending invitee received a mention notification: %+v", mentions)
	}
	request(http.MethodPatch, "/conversations/invitations/"+groupID, `{"status":"accepted"}`, recipientCookie, http.StatusNoContent)

	var message dto.ConversationMessageResponse
	data = request(http.MethodPost, messagesPath, appMessageBody(t, messageText), ownerCookie, http.StatusCreated)
	if err := json.Unmarshal(data, &message); err != nil || message.ID <= 0 || message.ConversationID != mentionsGroup.ID {
		t.Fatalf("created mention message = (%+v, %v)", message, err)
	}
	waitCtx, stopWaiting := context.WithTimeout(ctx, 5*time.Second)
	defer stopWaiting()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	mentions := readMentions(recipientCookie)
	for len(mentions) == 0 {
		select {
		case <-waitCtx.Done():
			t.Fatalf("no mention notification for message %d: %v", message.ID, waitCtx.Err())
		case <-ticker.C:
			mentions = readMentions(recipientCookie)
		}
	}
	if len(mentions) != 1 || mentions[0].ID <= 0 || mentions[0].ReadAt != nil ||
		mentions[0].ConversationMessageID == nil || *mentions[0].ConversationMessageID != message.ID {
		t.Fatalf("recipient's mentions = %+v, want one unread notification for message %d", mentions, message.ID)
	}
	if mentions := readMentions(ownerCookie); len(mentions) != 0 {
		t.Fatalf("author received a mention notification: %+v", mentions)
	}

	var page dto.ConversationMessagePageResponse
	afterID := strconv.FormatInt(*mentions[0].ConversationMessageID-1, 10)
	data = request(http.MethodGet, messagesPath+"?after_id="+afterID, "", recipientCookie, http.StatusOK)
	if err := json.Unmarshal(data, &page); err != nil || len(page.Messages) != 1 ||
		page.Messages[0].ID != message.ID || page.Messages[0].Text != message.Text {
		t.Fatalf("messages from notification = (%+v, %v), want message %d", page.Messages, err, message.ID)
	}
}

func testAppNotificationPagination(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string,
	ownerID int64) {
	t.Helper()
	request := func(method, path, body string, cookie *http.Cookie, status int) (*http.Response, []byte) {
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
		return doAppRequest(t, client, req, status)
	}

	registered, body := request(http.MethodPost, "/auth/register",
		`{"username":"maria","name":"Мария","password":"long notification password"}`, nil, http.StatusCreated)
	var recipient dto.UserResponse
	if err := json.Unmarshal(body, &recipient); err != nil || recipient.ID <= 0 {
		t.Fatalf("registered recipient = %s, error = %v", body, err)
	}
	recipientCookies := registered.Cookies()
	if len(recipientCookies) != 1 {
		t.Fatal("notification recipient must have a session")
	}

	createdAt := time.Date(2026, 12, 14, 12, 0, 0, 123456000, time.UTC)
	group, err := repository.NewConversationGroupStore(db).Create(ctx, "Пагинация уведомлений", ownerID, nil, createdAt)
	if err != nil {
		t.Fatal(err)
	}

	get := func(query url.Values, status int) []byte {
		t.Helper()
		path := "/notifications"
		if len(query) > 0 {
			path += "?" + query.Encode()
		}
		_, body := request(http.MethodGet, path, "", recipientCookies[0], status)
		return body
	}
	read := func(query url.Values) dto.NotificationPageResponse {
		t.Helper()
		body := get(query, http.StatusOK)
		var page dto.NotificationPageResponse
		if err := json.Unmarshal(body, &page); err != nil || page.Notifications == nil {
			t.Fatalf("notification page = %s, error = %v", body, err)
		}
		return page
	}
	add := func(userID int64, createdAt time.Time) int64 {
		t.Helper()
		var id int64
		err := db.QueryRowContext(ctx, `
			INSERT INTO notifications (conversation_id, recipient_user_id, kind, created_at)
			VALUES ($1, $2, $3, $4) RETURNING id`,
			group.ID, userID, notification.KindGroupTransferOwnership, createdAt).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	var ids [51]int64
	for i := range ids {
		ids[i] = add(recipient.ID, createdAt)
	}
	olderAt := createdAt.Add(-time.Hour)
	olderID := add(recipient.ID, olderAt)
	add(ownerID, createdAt)

	first := read(nil)
	if len(first.Notifications) != 50 || first.NextCursor == nil ||
		first.NextCursor.ID != ids[1] || !first.NextCursor.CreatedAt.Equal(createdAt) {
		t.Fatalf("first page has %d notifications and cursor %+v, want 50 and cursor at %d (%v)",
			len(first.Notifications), first.NextCursor, ids[1], createdAt)
	}
	for i, item := range first.Notifications {
		if want := ids[len(ids)-1-i]; item.ID != want {
			t.Fatalf("first page notification %d = %d, want %d", i, item.ID, want)
		}
	}

	add(recipient.ID, createdAt.Add(time.Hour))
	query := url.Values{
		"before_id":         {strconv.FormatInt(first.NextCursor.ID, 10)},
		"before_created_at": {first.NextCursor.CreatedAt.Format(time.RFC3339Nano)},
	}
	last := read(query)
	if len(last.Notifications) != 2 || last.Notifications[0].ID != ids[0] ||
		last.Notifications[1].ID != olderID || last.NextCursor != nil {
		t.Fatalf("last page = %+v, want %d and %d without a cursor", last, ids[0], olderID)
	}

	query.Set("before_id", strconv.FormatInt(olderID, 10))
	query.Set("before_created_at", olderAt.Format(time.RFC3339Nano))
	empty := read(query)
	if len(empty.Notifications) != 0 || empty.NextCursor != nil {
		t.Fatalf("page before the oldest notification = %+v, want an empty page", empty)
	}

	query.Del("before_created_at")
	body = get(query, http.StatusBadRequest)
	var response dto.ErrorResponse
	if err := json.Unmarshal(body, &response); err != nil || response.Error != "invalid notification cursor" {
		t.Fatalf("partial cursor error = %s, decode error = %v", body, err)
	}
}
