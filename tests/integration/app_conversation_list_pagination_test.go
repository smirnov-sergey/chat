//go:build integration

package integration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/model/user"
	"chat/internal/repository"
	"chat/internal/service"
)

func testAppConversationListPagination(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL string, otherUserID int64) {
	t.Helper()
	now := time.Now().UTC()
	owner := user.User{
		Username: "pageowner", Name: "Владелец переписок", PasswordHash: "private-stored-hash", CreatedAt: now, UpdatedAt: now,
	}
	if err := repository.NewUserRepository(db).Create(ctx, &owner); err != nil {
		t.Fatal(err)
	}
	sessions, err := service.NewSessionService(repository.NewSessionRepository(db), time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	token, err := sessions.Create(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	ownerCookie := &http.Cookie{Name: "chat_session", Value: token.Value}

	get := func(query url.Values, cookie *http.Cookie, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/conversations?"+query.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		response, data := doAppRequest(t, client, req, status)
		if status == http.StatusOK && (response.Header.Get("Content-Type") != "application/json" ||
			response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "") {
			t.Fatal("list must return JSON without caching or a new cookie")
		}
		return data
	}
	read := func(query url.Values) dto.ConversationListPageResponse {
		t.Helper()
		data := get(query, ownerCookie, http.StatusOK)
		var page dto.ConversationListPageResponse
		if err := json.Unmarshal(data, &page); err != nil || page.Conversations == nil {
			t.Fatalf("conversation page = %s, error = %v", data, err)
		}
		return page
	}

	activityAt := time.Date(2026, 12, 21, 12, 0, 0, 123456000, time.UTC)
	groups := repository.NewConversationGroupStore(db)
	createGroup := func(userID int64, name string, createdAt time.Time) int64 {
		t.Helper()
		group, err := groups.Create(ctx, name, userID, nil, createdAt)
		if err != nil {
			t.Fatal(err)
		}
		return group.ID
	}
	var ids [51]int64
	for i := range ids {
		createdAt := activityAt
		if i == 1 {
			createdAt = activityAt.Add(-time.Hour)
		}
		ids[i] = createGroup(owner.ID, fmt.Sprintf("Группа %d", i), createdAt)
	}
	clientMessageID := newTestClientMessageID(t)
	message := conversation.Message{
		ConversationID: ids[1], SenderUserID: owner.ID, Text: "Последнее сообщение", CreatedAt: activityAt, ClientMessageID: &clientMessageID,
	}
	if err := repository.NewConversationMessageRepository(db).Create(ctx, &message); err != nil {
		t.Fatal(err)
	}
	olderAt := activityAt.Add(-2 * time.Hour)
	olderID := createGroup(owner.ID, "Старая группа", olderAt)
	createGroup(otherUserID, "Чужая группа", activityAt.Add(time.Hour))

	get(nil, nil, http.StatusUnauthorized)
	first := read(nil)
	if len(first.Conversations) != 50 || first.NextCursor == nil || first.NextCursor.ID != ids[1] || !first.NextCursor.ActivityAt.Equal(activityAt) {
		t.Fatalf("first page has %d conversations and cursor %+v, want 50 and cursor at %d (%v)",
			len(first.Conversations), first.NextCursor, ids[1], activityAt)
	}
	for i, item := range first.Conversations {
		if want := ids[len(ids)-1-i]; item.ID != want {
			t.Fatalf("first page conversation %d = %d, want %d", i, item.ID, want)
		}
	}

	createGroup(owner.ID, "Новая группа", activityAt.Add(2*time.Hour))
	query := url.Values{
		"before_id":          {strconv.FormatInt(first.NextCursor.ID, 10)},
		"before_activity_at": {first.NextCursor.ActivityAt.Format(time.RFC3339Nano)},
	}
	last := read(query)
	if len(last.Conversations) != 2 || last.Conversations[0].ID != ids[0] || last.Conversations[1].ID != olderID || last.NextCursor != nil {
		t.Fatalf("last page = %+v, want %d and %d without a cursor", last, ids[0], olderID)
	}
	query.Set("before_id", strconv.FormatInt(olderID, 10))
	query.Set("before_activity_at", olderAt.Format(time.RFC3339Nano))
	empty := read(query)
	if len(empty.Conversations) != 0 || empty.NextCursor != nil {
		t.Fatalf("page before the oldest conversation = %+v, want an empty page", empty)
	}

	query.Del("before_activity_at")
	body := get(query, ownerCookie, http.StatusBadRequest)
	var response dto.ErrorResponse
	if err := json.Unmarshal(body, &response); err != nil || response.Error != "invalid conversation list cursor" {
		t.Fatalf("partial cursor error = %s, decode error = %v", body, err)
	}
}
