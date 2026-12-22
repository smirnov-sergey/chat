package router_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/session"
	"chat/internal/model/user"
)

func TestUserSearchRoute(t *testing.T) {
	for _, tt := range []struct {
		name       string
		method     string
		token      string
		wantStatus int
		wantCalls  int
	}{
		{"authenticated", http.MethodGet, "valid", http.StatusOK, 1},
		{"missing session", http.MethodGet, "", http.StatusUnauthorized, 0},
		{"invalid session", http.MethodGet, "invalid", http.StatusUnauthorized, 0},
		{"unsupported method", http.MethodPost, "valid", http.StatusMethodNotAllowed, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			users := fakeUserService{searchByUsername: func(_ context.Context, currentUserID int64, prefix string) ([]user.SearchResult, error) {
				calls++
				if currentUserID != 42 || prefix != "alex" {
					t.Fatal("unexpected search service arguments")
				}
				return []user.SearchResult{{ID: 10, Username: "alex", Name: "Алексей"}}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			h := newTestHTTPHandler(handlers.NewUserHandler(users, false, 5*1024*1024), sessions)
			req := httptest.NewRequest(tt.method, "/users/search?q=alex", nil)
			if tt.token != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.token})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus || calls != tt.wantCalls {
				t.Fatalf("status = %d, search calls = %d; want %d, %d; body = %s", rec.Code, calls, tt.wantStatus, tt.wantCalls, rec.Body.String())
			}
			if tt.wantStatus == http.StatusOK {
				var body []map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if len(body) != 1 || len(body[0]) != 3 || body[0]["id"] != float64(10) || body[0]["username"] != "alex" || body[0]["name"] != "Алексей" {
					t.Fatalf("unexpected search response: %s", rec.Body.String())
				}
			}
		})
	}
}
