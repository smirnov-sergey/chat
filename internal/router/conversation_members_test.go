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

func TestConversationGroupMembershipRoutes(t *testing.T) {
	for _, tt := range []struct {
		name        string
		method      string
		path        string
		cookie      string
		crossOrigin bool
		status      int
		calls       int
	}{
		{"create invitations", "POST", "/conversations/7/invitations", "valid", false, 204, 1},
		{"missing session", "POST", "/conversations/7/invitations", "", false, 401, 0},
		{"invalid session", "POST", "/conversations/7/invitations", "invalid", false, 401, 0},
		{"cross origin", "POST", "/conversations/7/invitations", "valid", true, 403, 0},
		{"wrong method", "GET", "/conversations/7/invitations", "valid", false, 405, 0},
		{"direct additions removed", "POST", "/conversations/7/members", "valid", false, 404, 0},
		{"POST does not remove a member", "POST", "/conversations/7/members/20", "valid", false, 405, 0},
		{"remove member", "DELETE", "/conversations/7/members/20", "valid", false, 204, 1},
		{"remove member without session", "DELETE", "/conversations/7/members/20", "", false, 401, 0},
		{"remove member with invalid session", "DELETE", "/conversations/7/members/20", "invalid", false, 401, 0},
		{"remove member cross origin", "DELETE", "/conversations/7/members/20", "valid", true, 403, 0},
		{"wrong path", "DELETE", "/conversations/7/members/20/extra", "valid", false, 404, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{
				createInvitations: func(_ context.Context, conversationID, currentUserID int64, usernames []string) error {
					calls++
					if tt.method != http.MethodPost || currentUserID != 42 || conversationID != 7 || len(usernames) != 1 || usernames[0] != "anna" {
						t.Fatal("invitation route must use the verified user ID")
					}
					return nil
				},
				removeMember: func(_ context.Context, conversationID, currentUserID, memberUserID int64) error {
					calls++
					if tt.method != http.MethodDelete || currentUserID != 42 || conversationID != 7 || memberUserID != 20 {
						t.Fatal("remove route must use the verified user ID and the target from the path")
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
			appRouter := router.New(handlers.NewUserHandler(fakeUserService{}, true, 1024), handlers.NewConversationHandler(conversations), handlers.NewConversationMessageHandler(nil, 1024), nil, nil)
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
