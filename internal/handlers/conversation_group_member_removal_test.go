package handlers_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
)

func TestConversationHandlerRemoveMember(t *testing.T) {
	for _, tt := range []struct {
		name     string
		memberID int64
		err      error
		status   int
		message  string
	}{
		{name: "leave", memberID: 42, status: http.StatusNoContent},
		{name: "remove another member", memberID: 20, status: http.StatusNoContent},
		{name: "owner cannot leave", memberID: 42, err: conversation.ErrOwnerCannotLeave, status: http.StatusConflict, message: conversation.ErrOwnerCannotLeave.Error()},
		{name: "owner required", memberID: 20, err: conversation.ErrOwnerRequired, status: http.StatusForbidden, message: conversation.ErrOwnerRequired.Error()},
		{name: "not found", memberID: 20, err: conversation.ErrNotFound, status: http.StatusNotFound, message: conversation.ErrNotFound.Error()},
		{name: "unexpected error", memberID: 20, err: errors.New("private SQL details"), status: http.StatusInternalServerError, message: "internal server error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			s := fakeConversationService{removeMember: func(_ context.Context, id, actorID, memberID int64) error {
				called = true
				if id != 7 || actorID != 42 || memberID != tt.memberID {
					t.Fatalf("unexpected service arguments: group=%d, actor=%d, member=%d", id, actorID, memberID)
				}
				if tt.err != nil {
					return fmt.Errorf("service: %w", tt.err)
				}
				return nil
			}}

			req := httptest.NewRequest(http.MethodDelete, "/conversations/7/members/"+strconv.FormatInt(tt.memberID, 10)+"?user_id=999", nil)
			req.SetPathValue("id", "7")
			req.SetPathValue("user_id", strconv.FormatInt(tt.memberID, 10))
			req.Header.Set("X-User-ID", "999")
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			rec := httptest.NewRecorder()
			handler := handlers.SessionMiddleware(conversationSessionAuthenticator{})(http.HandlerFunc(handlers.NewConversationHandler(s).RemoveMember))
			handler.ServeHTTP(rec, req)

			if !called {
				t.Fatal("service was not called")
			}
			if tt.err != nil {
				assertConversationError(t, rec, tt.status, tt.message)
				return
			}
			if rec.Code != tt.status || rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("unexpected response: %d %q, headers %v", rec.Code, rec.Body.String(), rec.Header())
			}
		})
	}
}

func TestConversationHandlerRemoveMemberRejectsInvalidRequest(t *testing.T) {
	for _, tt := range []struct {
		name, id, memberID string
		authenticated      bool
		status             int
		message            string
	}{
		{"missing identity", "invalid", "invalid", false, http.StatusUnauthorized, session.ErrInvalid.Error()},
		{"invalid group ID", "0", "20", true, http.StatusBadRequest, "invalid conversation ID"},
		{"invalid member ID", "7", "-1", true, http.StatusBadRequest, "invalid user ID"},
		{"overflowing member ID", "7", "9223372036854775808", true, http.StatusBadRequest, "invalid user ID"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodDelete, "/conversations/7/members/20", nil)
			req.SetPathValue("id", tt.id)
			req.SetPathValue("user_id", tt.memberID)
			var handler http.Handler = http.HandlerFunc(handlers.NewConversationHandler(nil).RemoveMember)
			if tt.authenticated {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
				handler = handlers.SessionMiddleware(conversationSessionAuthenticator{})(handler)
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assertConversationError(t, rec, tt.status, tt.message)
		})
	}
}
