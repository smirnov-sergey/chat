package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"chat/internal/handlers"
	"chat/internal/model/notification"
)

type fakeNotificationService struct {
	listPageByRecipient func(context.Context, int64, *notification.Cursor) (*notification.Page, error)
	markRead            func(context.Context, int64, int64) error
}

func (s fakeNotificationService) ListPageByRecipient(ctx context.Context, currentUserID int64, before *notification.Cursor) (*notification.Page, error) {
	return s.listPageByRecipient(ctx, currentUserID, before)
}

func (s fakeNotificationService) MarkRead(ctx context.Context, currentUserID, notificationID int64) error {
	return s.markRead(ctx, currentUserID, notificationID)
}

func serveNotificationRequest(handler http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	rec := httptest.NewRecorder()
	handlers.SessionMiddleware(conversationSessionAuthenticator{})(handler).ServeHTTP(rec, req)
	return rec
}

func TestNotificationHandlerListByRecipient(t *testing.T) {
	createdAt := time.Date(2026, 12, 14, 15, 0, 0, 0, time.FixedZone("MSK", 3*60*60))
	readAt := createdAt.Add(time.Minute)
	messageID := int64(48)
	for _, tt := range []struct {
		name  string
		items []notification.Notification
		next  *notification.Cursor
		want  string
	}{
		{
			name: "notifications",
			items: []notification.Notification{
				{ID: 8, ConversationID: 11, ConversationMessageID: &messageID, Kind: notification.KindUserMention, CreatedAt: createdAt},
				{ID: 7, ConversationID: 10, Kind: "group_invitation", ReadAt: &readAt, CreatedAt: createdAt},
			},
			next: &notification.Cursor{ID: 7, CreatedAt: createdAt},
			want: `{"notifications":[{"id":8,"conversation_id":11,"conversation_message_id":48,"kind":"user_mention","read_at":null,"created_at":"2026-12-14T12:00:00Z"},` +
				`{"id":7,"conversation_id":10,"conversation_message_id":null,"kind":"group_invitation","read_at":"2026-12-14T12:01:00Z","created_at":"2026-12-14T12:00:00Z"}],` +
				`"next_cursor":{"id":7,"created_at":"2026-12-14T12:00:00Z"}}`,
		},
		{name: "empty", want: `{"notifications":[],"next_cursor":null}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := fakeNotificationService{
				listPageByRecipient: func(_ context.Context, currentUserID int64, before *notification.Cursor) (*notification.Page, error) {
					if currentUserID != 42 || before != nil {
						t.Fatalf("user = %d, cursor = %+v, want the session user and first page", currentUserID, before)
					}
					return &notification.Page{Notifications: tt.items, NextCursor: tt.next}, nil
				},
			}
			handler := handlers.NewNotificationHandler(service)
			req := httptest.NewRequest(http.MethodGet, "/notifications?user_id=999", nil)
			rec := serveNotificationRequest(handler.ListByRecipient, req)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tt.want ||
				rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("list = (%d, %s, %v), want JSON %s", rec.Code, rec.Body.String(), rec.Header(), tt.want)
			}
		})
	}
}

func TestNotificationHandlerListByRecipientCursor(t *testing.T) {
	const timestamp = "2026-12-14T15:00:00.123456%2B03:00"
	calls := 0
	service := fakeNotificationService{
		listPageByRecipient: func(_ context.Context, currentUserID int64, before *notification.Cursor) (*notification.Page, error) {
			calls++
			want := time.Date(2026, 12, 14, 12, 0, 0, 123456000, time.UTC)
			if currentUserID != 42 || before == nil || before.ID != 7 || !before.CreatedAt.Equal(want) {
				t.Fatalf("user = %d, cursor = %+v, want user 42 and cursor (7, %v)", currentUserID, before, want)
			}
			return &notification.Page{}, nil
		},
	}
	handler := handlers.NewNotificationHandler(service)
	req := httptest.NewRequest(http.MethodGet, "/notifications?before_id=7&before_created_at="+timestamp, nil)
	if rec := serveNotificationRequest(handler.ListByRecipient, req); rec.Code != http.StatusOK || calls != 1 {
		t.Fatalf("valid cursor = (%d, %s), calls = %d", rec.Code, rec.Body.String(), calls)
	}

	handler = handlers.NewNotificationHandler(nil)
	for _, query := range []string{
		"before_id=7",
		"before_created_at=" + timestamp,
		"before_id=0&before_created_at=" + timestamp,
		"before_id=7&before_created_at=bad",
		"before_id=7&before_created_at=0001-01-01T00:00:00Z",
		"before_id=7&before_id=8&before_created_at=" + timestamp,
		"before_id=7&before_created_at=" + timestamp + "&before_created_at=" + timestamp,
		"before_id=7&before_created_at=%XX",
	} {
		req := httptest.NewRequest(http.MethodGet, "/notifications?"+query, nil)
		rec := serveNotificationRequest(handler.ListByRecipient, req)
		if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != `{"error":"invalid notification cursor"}` {
			t.Fatalf("query %q = (%d, %s), want invalid notification cursor", query, rec.Code, rec.Body.String())
		}
	}
}

func TestNotificationHandlerMarkRead(t *testing.T) {
	calls := 0
	service := fakeNotificationService{
		markRead: func(_ context.Context, currentUserID, notificationID int64) error {
			calls++
			if currentUserID != 42 || notificationID != 7 {
				t.Fatalf("mark read = user %d, notification %d, want session user 42 and notification 7", currentUserID, notificationID)
			}
			return nil
		},
	}
	handler := handlers.NewNotificationHandler(service)
	req := httptest.NewRequest(http.MethodPut, "/notifications/7/read?user_id=999", nil)
	req.SetPathValue("id", "7")
	rec := serveNotificationRequest(handler.MarkRead, req)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || calls != 1 {
		t.Fatalf("mark read = (%d, %s, %v), calls = %d", rec.Code, rec.Body.String(), rec.Header(), calls)
	}
}

func TestNotificationHandlerRequiresIdentity(t *testing.T) {
	handler := handlers.NewNotificationHandler(nil)
	for _, action := range []http.HandlerFunc{handler.ListByRecipient, handler.MarkRead} {
		rec := httptest.NewRecorder()
		action(rec, httptest.NewRequest(http.MethodGet, "/notifications", nil))
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unauthenticated response = (%d, %s, %v)", rec.Code, rec.Body.String(), rec.Header())
		}
	}
}

func TestNotificationHandlerErrors(t *testing.T) {
	handler := handlers.NewNotificationHandler(nil)
	for _, id := range []string{"0", "-1", "abc", "9223372036854775808"} {
		req := httptest.NewRequest(http.MethodPut, "/notifications/"+id+"/read", nil)
		req.SetPathValue("id", id)
		rec := serveNotificationRequest(handler.MarkRead, req)
		if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != `{"error":"invalid notification ID"}` {
			t.Fatalf("mark %q = (%d, %s), want invalid notification ID", id, rec.Code, rec.Body.String())
		}
	}

	storageErr := errors.New("storage failed")
	service := fakeNotificationService{
		listPageByRecipient: func(context.Context, int64, *notification.Cursor) (*notification.Page, error) {
			return nil, storageErr
		},
		markRead: func(context.Context, int64, int64) error {
			return notification.ErrNotFound
		},
	}
	handler = handlers.NewNotificationHandler(service)
	list := serveNotificationRequest(handler.ListByRecipient, httptest.NewRequest(http.MethodGet, "/notifications", nil))
	if list.Code != http.StatusInternalServerError || strings.TrimSpace(list.Body.String()) != `{"error":"internal server error"}` {
		t.Fatalf("list = (%d, %s), want internal server error", list.Code, list.Body.String())
	}

	req := httptest.NewRequest(http.MethodPut, "/notifications/7/read", nil)
	req.SetPathValue("id", "7")
	mark := serveNotificationRequest(handler.MarkRead, req)
	if mark.Code != http.StatusNotFound || strings.TrimSpace(mark.Body.String()) != `{"error":"notification not found"}` {
		t.Fatalf("mark = (%d, %s), want notification not found", mark.Code, mark.Body.String())
	}
}
