//go:build integration

package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"chat/internal/dto"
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

	findGroupNotification := func(cookie *http.Cookie) *dto.NotificationResponse {
		t.Helper()
		var items []dto.NotificationResponse
		data := request(http.MethodGet, listPath, "", cookie, http.StatusOK)
		if err := json.Unmarshal(data, &items); err != nil || items == nil {
			t.Fatalf("notification list = %s, error = %v, want an array", data, err)
		}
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
}
