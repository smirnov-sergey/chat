package router_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
)

func TestConversationGroupInviteRoute(t *testing.T) {
	const inviteToken = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			successStatus := http.StatusOK
			if method == http.MethodDelete {
				successStatus = http.StatusNoContent
			}
			for _, tt := range []struct {
				name, id, cookie string
				crossOrigin      bool
				serviceError     error
				status, calls    int
			}{
				{"success", "7", "valid", false, nil, successStatus, 1},
				{"invalid ID", "0", "valid", false, nil, http.StatusBadRequest, 0},
				{"missing session", "0", "", false, nil, http.StatusUnauthorized, 0},
				{"invalid session", "7", "invalid", false, nil, http.StatusUnauthorized, 0},
				{"cross origin", "7", "valid", true, nil, http.StatusForbidden, 0},
				{"owner required", "7", "valid", false, conversation.ErrOwnerRequired, http.StatusForbidden, 1},
				{"group not found", "7", "valid", false, conversation.ErrNotFound, http.StatusNotFound, 1},
				{"store error", "7", "valid", false, errors.New("private store error"), http.StatusInternalServerError, 1},
			} {
				t.Run(tt.name, func(t *testing.T) {
					calls := 0
					checkCall := func(calledMethod string, conversationID, currentUserID int64) error {
						t.Helper()
						calls++
						if calledMethod != method || conversationID != 7 || currentUserID != 42 {
							t.Fatalf("unexpected call: %s, conversation %d, user %d", calledMethod, conversationID, currentUserID)
						}
						if tt.serviceError != nil {
							return fmt.Errorf("group invite: %w", tt.serviceError)
						}
						return nil
					}
					conversations := fakeConversationService{
						createGroupInvite: func(_ context.Context, id, actorID int64) (string, error) {
							return inviteToken, checkCall(http.MethodPost, id, actorID)
						},
						revokeGroupInvite: func(_ context.Context, id, actorID int64) error {
							return checkCall(http.MethodDelete, id, actorID)
						},
					}
					sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
						if token != "valid" {
							return nil, session.ErrInvalid
						}
						return &session.Session{UserID: 42}, nil
					})
					appRouter := router.New(nil, handlers.NewConversationHandler(conversations), nil, nil, nil)
					handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
					req := httptest.NewRequest(method, "/conversations/"+tt.id+"/invite?user_id=999", nil)
					req.Header.Set("X-User-ID", "999")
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
						t.Fatalf("status = %d, calls = %d, want %d and %d", rec.Code, calls, tt.status, tt.calls)
					}
					switch rec.Code {
					case http.StatusOK:
						if rec.Header().Get("Content-Type") != "application/json" || rec.Body.String() != `{"token":"`+inviteToken+`"}`+"\n" {
							t.Fatalf("unexpected invite response: %v %q", rec.Header(), rec.Body.String())
						}
					case http.StatusNoContent:
						if rec.Body.Len() != 0 {
							t.Fatal("revocation response must have an empty body")
						}
					}
					if rec.Code == successStatus && (rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "") {
						t.Fatal("invitation responses must disable caching without issuing a cookie")
					}
					if rec.Code != successStatus && strings.Contains(rec.Body.String(), inviteToken) {
						t.Fatal("an error response must not expose the invite token")
					}
				})
			}
		})
	}
}

func TestConversationGroupJoinRoute(t *testing.T) {
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const body = `{"token":"` + token + `"}`
	for _, tt := range []struct {
		name, body, cookie, contentType string
		crossOrigin                     bool
		serviceError                    error
		status, calls                   int
	}{
		{"join", body, "valid", "application/json", false, nil, http.StatusOK, 1},
		{"missing session", body, "", "application/json", false, nil, http.StatusUnauthorized, 0},
		{"invalid session", body, "invalid", "application/json", false, nil, http.StatusUnauthorized, 0},
		{"cross origin", body, "valid", "application/json", true, nil, http.StatusForbidden, 0},
		{"missing token", `{}`, "valid", "application/json", false, nil, http.StatusBadRequest, 0},
		{"null body", `null`, "valid", "application/json", false, nil, http.StatusBadRequest, 0},
		{"unexpected field", `{"token":"x","user_id":999}`, "valid", "application/json", false, nil, http.StatusBadRequest, 0},
		{"body too large", strings.Repeat("x", 4097), "valid", "application/json", false, nil, http.StatusRequestEntityTooLarge, 0},
		{"unsupported media", body, "valid", "text/plain", false, nil, http.StatusUnsupportedMediaType, 0},
		{"invite not found", body, "valid", "application/json", false, conversation.ErrNotFound, http.StatusNotFound, 1},
		{"group full", body, "valid", "application/json", false, conversation.ErrMemberLimit, http.StatusConflict, 1},
		{"store error", body, "valid", "application/json", false, errors.New("private store error"), http.StatusInternalServerError, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			conversations := fakeConversationService{joinByInvite: func(_ context.Context, userID int64, gotToken string) (*conversation.Group, error) {
				calls++
				if userID != 42 || gotToken != token {
					t.Fatal("join must use the authenticated user and the token from the body")
				}
				if tt.serviceError != nil {
					return nil, fmt.Errorf("join group: %w", tt.serviceError)
				}
				createdAt := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
				return &conversation.Group{
					Conversation: conversation.Conversation{ID: 7, Type: conversation.TypeGroup, CreatedAt: createdAt},
					OwnerUserID:  10,
					Name:         "Семья",
				}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, value string) (*session.Session, error) {
				if value != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, handlers.NewConversationHandler(conversations), nil, nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(http.MethodPost, "/conversations/join?user_id=999", strings.NewReader(tt.body))
			req.Header.Set("X-User-ID", "999")
			req.Header.Set("Content-Type", tt.contentType)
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
				t.Fatalf("status = %d, calls = %d, want %d and %d", rec.Code, calls, tt.status, tt.calls)
			}
			if rec.Code == http.StatusOK {
				want := `{"id":7,"type":"group","created_at":"2026-11-24T12:00:00Z","owner_user_id":10,"name":"Семья"}` + "\n"
				if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" ||
					rec.Header().Get("Set-Cookie") != "" || rec.Body.String() != want {
					t.Fatalf("unexpected join response: %v %q", rec.Header(), rec.Body.String())
				}
			}
		})
	}
}
