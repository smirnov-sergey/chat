package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/session"
	"chat/internal/router"
)

func TestConversationMembersRoute(t *testing.T) {
	for _, tt := range []struct {
		name        string
		method      string
		path        string
		cookie      string
		crossOrigin bool
		status      int
		calls       int
	}{
		{"add members", "POST", "/conversations/7/members", "valid", false, 204, 1},
		{"missing session", "POST", "/conversations/7/members", "", false, 401, 0},
		{"invalid session", "POST", "/conversations/7/members", "invalid", false, 401, 0},
		{"cross origin", "POST", "/conversations/7/members", "valid", true, 403, 0},
		{"GET does not add members", "GET", "/conversations/7/members", "valid", false, 405, 0},
		{"wrong method", "DELETE", "/conversations/7/members", "valid", false, 405, 0},
		{"wrong path", "POST", "/conversations/7/members/extra", "valid", false, 404, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{addMembers: func(ctx context.Context, conversationID, currentUserID int64, usernames []string) error {
				calls++
				if currentUserID != 42 || conversationID != 7 || len(usernames) != 1 || usernames[0] != "anna" {
					t.Fatal("route must use the verified user ID")
				}
				return nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(handlers.NewUserHandler(fakeUserService{}, true, 1024), handlers.NewConversationHandler(conversations), handlers.NewConversationMessageHandler(nil))
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", strings.NewReader(`{"usernames":["anna"]}`))
			req.Header.Set("X-User-ID", "999")
			req.Header.Set("Content-Type", "application/json")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			if tt.crossOrigin {
				req.Header.Set("Origin", "https://other.example")
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || calls != tt.calls {
				t.Fatalf("status=%d, calls=%d; want %d and %d; body=%s", rec.Code, calls, tt.status, tt.calls, rec.Body.String())
			}
		})
	}
}
