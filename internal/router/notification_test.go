package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/notification"
	"chat/internal/model/session"
	"chat/internal/router"
)

type fakeNotificationService struct {
	listPageByRecipient func(int64, *notification.Cursor) (*notification.Page, error)
	markRead            func(int64, int64) error
}

func (s fakeNotificationService) ListPageByRecipient(_ context.Context, currentUserID int64, before *notification.Cursor) (*notification.Page, error) {
	return s.listPageByRecipient(currentUserID, before)
}

func (s fakeNotificationService) MarkRead(_ context.Context, currentUserID, notificationID int64) error {
	return s.markRead(currentUserID, notificationID)
}

func TestNotificationRoutes(t *testing.T) {
	const listPath = "/notifications?user_id=999"
	const readPath = "/notifications/7/read?user_id=999"
	for _, tt := range []struct {
		name, method, path, cookie string
		crossOrigin                bool
		status, listCalls, marks   int
	}{
		{"list", http.MethodGet, listPath, "valid", false, 200, 1, 0},
		{"mark read", http.MethodPut, readPath, "valid", false, 204, 0, 1},
		{"list without session", http.MethodGet, listPath, "", false, 401, 0, 0},
		{"mark with invalid session", http.MethodPut, readPath, "invalid", false, 401, 0, 0},
		{"mark from another origin", http.MethodPut, readPath, "valid", true, 403, 0, 0},
		{"mark with wrong method", http.MethodPatch, readPath, "valid", false, 405, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listCalls, marks := 0, 0
			notifications := fakeNotificationService{
				listPageByRecipient: func(userID int64, _ *notification.Cursor) (*notification.Page, error) {
					listCalls++
					if userID != 42 {
						t.Fatalf("list user = %d, want session user 42", userID)
					}
					return &notification.Page{}, nil
				},
				markRead: func(userID, notificationID int64) error {
					marks++
					if userID != 42 || notificationID != 7 {
						t.Fatalf("mark read = user %d, notification %d, want 42 and 7", userID, notificationID)
					}
					return nil
				},
			}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, nil, nil, nil, handlers.NewNotificationHandler(notifications))
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			if tt.crossOrigin {
				req.Header.Set("Origin", "https://other.example")
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || listCalls != tt.listCalls || marks != tt.marks {
				t.Fatalf("status=%d list calls=%d mark calls=%d, want %d/%d/%d; body=%s",
					rec.Code, listCalls, marks, tt.status, tt.listCalls, tt.marks, rec.Body.String())
			}
		})
	}
}
