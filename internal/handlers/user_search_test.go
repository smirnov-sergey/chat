package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/session"
	"chat/internal/model/user"
	"chat/internal/validation"
)

func newUserSearchHandler(users fakeUserService) http.Handler {
	handler := handlers.NewUserHandler(users, false, 5*1024*1024)
	return handlers.SessionMiddleware(photoSessionAuthenticator{})(http.HandlerFunc(handler.Search))
}

func TestUserHandlerSearch(t *testing.T) {
	for _, tt := range []struct {
		name  string
		users []user.SearchResult
		body  string
	}{
		{
			name: "matches",
			users: []user.SearchResult{
				{ID: 10, Username: "alex", Name: "Алексей"},
				{ID: 11, Username: "alex_1", Name: "Александр"},
			},
			body: `[{"id":10,"username":"alex","name":"Алексей"},{"id":11,"username":"alex_1","name":"Александр"}]`,
		},
		{name: "empty results", users: []user.SearchResult{}, body: `[]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			type traceKey struct{}
			ctx := context.WithValue(t.Context(), traceKey{}, "user-search")
			calls := 0
			users := fakeUserService{searchByUsername: func(gotCtx context.Context, currentUserID int64, prefix string) ([]user.SearchResult, error) {
				calls++
				if gotCtx.Value(traceKey{}) != "user-search" || currentUserID != 42 || prefix != " AlEx " {
					t.Fatal("search must receive request context, session user ID and decoded query")
				}
				return tt.users, nil
			}}
			req := httptest.NewRequest(http.MethodGet, "/users/search?q=%20AlEx%20&user_id=999", nil).WithContext(ctx)
			req.Header.Set("X-User-ID", "999")
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			rec := httptest.NewRecorder()
			newUserSearchHandler(users).ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || calls != 1 || strings.TrimSpace(rec.Body.String()) != tt.body {
				t.Fatalf("status = %d, calls = %d, body = %s; want 200, one call, %s", rec.Code, calls, rec.Body.String(), tt.body)
			}
			if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("unexpected response headers: %v", rec.Header())
			}
		})
	}
}

func TestUserHandlerSearchRejectsInvalidRequests(t *testing.T) {
	for _, tt := range []struct {
		name          string
		query         string
		authenticated bool
		status        int
		message       string
	}{
		{"missing session", "?q=alex", false, http.StatusUnauthorized, session.ErrInvalid.Error()},
		{"missing session before query validation", "", false, http.StatusUnauthorized, session.ErrInvalid.Error()},
		{"missing query", "", true, http.StatusBadRequest, validation.ErrInvalidUsername.Error()},
		{"duplicate query", "?q=alex&q=anna", true, http.StatusBadRequest, validation.ErrInvalidUsername.Error()},
		{"malformed query", "?q=%ZZ", true, http.StatusBadRequest, validation.ErrInvalidUsername.Error()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			users := fakeUserService{searchByUsername: func(context.Context, int64, string) ([]user.SearchResult, error) {
				t.Fatal("invalid request must not reach the service")
				return nil, nil
			}}
			req := httptest.NewRequest(http.MethodGet, "/users/search"+tt.query, nil)
			rec := httptest.NewRecorder()
			if tt.authenticated {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
				newUserSearchHandler(users).ServeHTTP(rec, req)
			} else {
				handlers.NewUserHandler(users, false, 5*1024*1024).Search(rec, req)
			}
			if rec.Code != tt.status || assertLoginError(t, rec).Error != tt.message {
				t.Fatalf("status = %d, body = %s; want %d, %s", rec.Code, rec.Body.String(), tt.status, tt.message)
			}
		})
	}
}

func TestUserHandlerSearchServiceErrors(t *testing.T) {
	for _, tt := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{"invalid prefix", validation.ErrInvalidUsername, http.StatusBadRequest, validation.ErrInvalidUsername.Error()},
		{"database error", errors.New("private database error"), http.StatusInternalServerError, "internal server error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			users := fakeUserService{searchByUsername: func(context.Context, int64, string) ([]user.SearchResult, error) {
				return nil, tt.err
			}}
			req := httptest.NewRequest(http.MethodGet, "/users/search?q=alex", nil)
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			rec := httptest.NewRecorder()
			newUserSearchHandler(users).ServeHTTP(rec, req)
			if rec.Code != tt.status || assertLoginError(t, rec).Error != tt.message {
				t.Fatalf("status = %d, body = %s; want %d, %s", rec.Code, rec.Body.String(), tt.status, tt.message)
			}
		})
	}
}
