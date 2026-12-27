package router_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
)

func TestConversationMessageDeletionRoute(t *testing.T) {
	const path = "/conversations/7/messages/50"
	for _, tt := range []struct {
		name, method, path, query, cookie string
		crossOrigin                       bool
		scope                             conversation.MessageDeletionScope
		serviceErr                        error
		status                            int
		message                           string
	}{
		{"self", http.MethodDelete, path, "scope=self", "valid", false, conversation.MessageDeletionScopeSelf, nil, 204, ""},
		{"all", http.MethodDelete, path, "scope=all", "valid", false, conversation.MessageDeletionScopeAll, nil, 204, ""},
		{"not found", http.MethodDelete, path, "scope=all", "valid", false, conversation.MessageDeletionScopeAll, conversation.ErrNotFound, 404, conversation.ErrNotFound.Error()},
		{"invalid scope for personal", http.MethodDelete, path, "scope=self", "valid", false, conversation.MessageDeletionScopeSelf, conversation.ErrInvalidMessageDeletionScope, 400, conversation.ErrInvalidMessageDeletionScope.Error()},
		{"storage failure", http.MethodDelete, path, "scope=all", "valid", false, conversation.MessageDeletionScopeAll, errors.New("private SQL details"), 500, "internal server error"},
		{"missing session", http.MethodDelete, path, "scope=all", "", false, "", nil, 401, session.ErrInvalid.Error()},
		{"invalid session", http.MethodDelete, path, "scope=all", "invalid", false, "", nil, 401, session.ErrInvalid.Error()},
		{"cross origin", http.MethodDelete, path, "scope=all", "valid", true, "", nil, 403, "cross-origin request blocked"},
		{"invalid conversation ID", http.MethodDelete, "/conversations/0/messages/50", "scope=all", "valid", false, "", nil, 400, "invalid conversation ID"},
		{"invalid message ID", http.MethodDelete, "/conversations/7/messages/-1", "scope=all", "valid", false, "", nil, 400, "invalid message ID"},
		{"overflow message ID", http.MethodDelete, "/conversations/7/messages/9223372036854775808", "scope=all", "valid", false, "", nil, 400, "invalid message ID"},
		{"missing scope", http.MethodDelete, path, "", "valid", false, "", nil, 400, conversation.ErrInvalidMessageDeletionScope.Error()},
		{"empty scope", http.MethodDelete, path, "scope=", "valid", false, "", nil, 400, conversation.ErrInvalidMessageDeletionScope.Error()},
		{"invalid scope", http.MethodDelete, path, "scope=everyone", "valid", false, "", nil, 400, conversation.ErrInvalidMessageDeletionScope.Error()},
		{"duplicate scope", http.MethodDelete, path, "scope=self&scope=all", "valid", false, "", nil, 400, conversation.ErrInvalidMessageDeletionScope.Error()},
		{"malformed query", http.MethodDelete, path, "scope=%zz", "valid", false, "", nil, 400, conversation.ErrInvalidMessageDeletionScope.Error()},
		{"wrong method", http.MethodGet, path, "scope=all", "valid", false, "", nil, 405, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			type traceKey struct{}
			ctx := context.WithValue(t.Context(), traceKey{}, "trace")
			messages := fakeConversationMessageService{delete: func(gotCtx context.Context, conversationID, userID, messageID int64, scope conversation.MessageDeletionScope) error {
				calls++
				if gotCtx.Value(traceKey{}) != "trace" || conversationID != 7 || userID != 42 || messageID != 50 || scope != tt.scope {
					t.Fatal("route must use request context, path IDs, session user and requested scope")
				}
				if tt.serviceErr != nil {
					return fmt.Errorf("delete: %w", tt.serviceErr)
				}
				return nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, nil, handlers.NewConversationMessageHandler(messages, 1024), nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999&"+tt.query, nil).WithContext(ctx)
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
			wantCalls := 0
			if tt.scope != "" {
				wantCalls = 1
			}
			if rec.Code != tt.status || calls != wantCalls {
				t.Fatalf("status=%d, calls=%d, want %d/%d; body=%s", rec.Code, calls, tt.status, wantCalls, rec.Body.String())
			}
			if tt.message != "" && rec.Body.String() != fmt.Sprintf("{\"error\":%q}\n", tt.message) {
				t.Fatalf("unexpected error: %s", rec.Body.String())
			}
			if tt.status == http.StatusNoContent && (rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "") {
				t.Fatalf("unexpected deletion response: headers=%v body=%s", rec.Header(), rec.Body.String())
			}
		})
	}
}
