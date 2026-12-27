package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
)

func TestConversationGroupRoute(t *testing.T) {
	for _, tt := range []struct {
		name        string
		method      string
		path        string
		cookie      string
		crossOrigin bool
		status      int
		calls       int
	}{
		{"create", "POST", "/conversations/group", "valid", false, 201, 1},
		{"missing session", "POST", "/conversations/group", "", false, 401, 0},
		{"invalid session", "POST", "/conversations/group", "invalid", false, 401, 0},
		{"cross origin", "POST", "/conversations/group", "valid", true, 403, 0},
		{"GET does not create", "GET", "/conversations/group", "valid", false, 400, 0},
		{"wrong method", "DELETE", "/conversations/group", "valid", false, 405, 0},
		{"wrong path", "POST", "/conversations/group/extra", "valid", false, 404, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{createGroup: func(ctx context.Context, currentUserID int64, name string, usernames []string) (*conversation.Group, error) {
				calls++
				if currentUserID != 42 || name != "Team" || len(usernames) != 1 || usernames[0] != "anna" {
					t.Fatal("route must use the verified user ID")
				}
				return &conversation.Group{Conversation: conversation.Conversation{ID: 7, Type: conversation.TypeGroup}, OwnerUserID: 42, Name: name}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(handlers.NewUserHandler(fakeUserService{}, true, 1024), handlers.NewConversationHandler(conversations), handlers.NewConversationMessageHandler(nil, 1024), nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", strings.NewReader(`{"name":"Team","usernames":["anna"]}`))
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

func TestConversationGroupManagementRoutes(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, cookie string
		crossOrigin                bool
		status, reads, renames     int
	}{
		{"read", http.MethodGet, "/conversations/7/group", "valid", false, 200, 1, 0},
		{"rename", http.MethodPatch, "/conversations/7/group/name", "valid", false, 200, 0, 1},
		{"read without session", http.MethodGet, "/conversations/7/group", "", false, 401, 0, 0},
		{"rename without session", http.MethodPatch, "/conversations/7/group/name", "", false, 401, 0, 0},
		{"cross origin rename", http.MethodPatch, "/conversations/7/group/name", "valid", true, 403, 0, 0},
		{"wrong method", http.MethodDelete, "/conversations/7/group/name", "valid", false, 405, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads, renames := 0, 0
			group := &conversation.Group{Conversation: conversation.Conversation{ID: 7, Type: conversation.TypeGroup}, OwnerUserID: 42, Name: "Team"}
			conversations := fakeConversationService{
				getGroupByID: func(_ context.Context, id, userID int64) (*conversation.Group, error) {
					reads++
					if id != 7 || userID != 42 {
						t.Fatal("read must use the path ID and verified user ID")
					}
					return group, nil
				},
				renameGroup: func(_ context.Context, id, userID int64, name string) (*conversation.Group, error) {
					renames++
					if id != 7 || userID != 42 || name != "Team" {
						t.Fatal("rename must use the path ID, verified user ID and body name")
					}
					return group, nil
				},
			}
			sessions := fakeSessionAuthenticator(func(context.Context, string) (*session.Session, error) {
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, handlers.NewConversationHandler(conversations), nil, nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", strings.NewReader(`{"name":"Team"}`))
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
			if rec.Code != tt.status || reads != tt.reads || renames != tt.renames {
				t.Fatalf("status=%d reads=%d renames=%d, want %d/%d/%d; body=%s", rec.Code, reads, renames, tt.status, tt.reads, tt.renames, rec.Body.String())
			}
			if rec.Code == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodPatch {
				t.Fatalf("Allow = %q, want PATCH", rec.Header().Get("Allow"))
			}
		})
	}
}

func TestConversationGroupOwnershipRoute(t *testing.T) {
	const path = "/conversations/7/group/owner?user_id=999"
	for _, tt := range []struct {
		name, method, cookie string
		crossOrigin          bool
		status, calls        int
	}{
		{"transfer", http.MethodPut, "valid", false, 200, 1},
		{"missing session", http.MethodPut, "", false, 401, 0},
		{"invalid session", http.MethodPut, "invalid", false, 401, 0},
		{"cross origin", http.MethodPut, "valid", true, 403, 0},
		{"wrong method", http.MethodPatch, "valid", false, 405, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{transferOwnership: func(_ context.Context, id, currentUserID, newOwnerID int64) (*conversation.Group, error) {
				calls++
				if id != 7 || currentUserID != 42 || newOwnerID != 43 {
					t.Fatal("transfer must use the path ID, verified user ID and target from the body")
				}
				return &conversation.Group{Conversation: conversation.Conversation{ID: id, Type: conversation.TypeGroup}, OwnerUserID: newOwnerID, Name: "Team"}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, handlers.NewConversationHandler(conversations), nil, nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, path, strings.NewReader(`{"user_id":43}`))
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
				t.Fatalf("status=%d calls=%d, want %d/%d; body=%s", rec.Code, calls, tt.status, tt.calls, rec.Body.String())
			}
			if rec.Code == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodPut {
				t.Fatalf("Allow = %q, want PUT", rec.Header().Get("Allow"))
			}
		})
	}
}
