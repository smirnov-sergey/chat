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

func groupInvitationHandler(conversations fakeConversationService) http.Handler {
	sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
		if token != "valid" {
			return nil, session.ErrInvalid
		}
		return &session.Session{UserID: 42}, nil
	})
	appRouter := router.New(nil, handlers.NewConversationHandler(conversations), nil, nil, nil)
	return handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
}

func TestConversationGroupInvitationListRoute(t *testing.T) {
	createdAt := time.Date(2026, 12, 9, 15, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60))
	for _, tt := range []struct {
		name, cookie  string
		invitations   []conversation.GroupInvitation
		serviceError  error
		status, calls int
		body          string
	}{
		{"list", "valid", []conversation.GroupInvitation{{ConversationID: 7, GroupName: "Семья", CreatedAt: createdAt}}, nil, http.StatusOK, 1, `[{"conversation_id":7,"group_name":"Семья","created_at":"2026-12-09T12:00:00Z"}]`},
		{"empty", "valid", nil, nil, http.StatusOK, 1, `[]`},
		{"missing session", "", nil, nil, http.StatusUnauthorized, 0, `{"error":"invalid or expired session"}`},
		{"invalid session", "invalid", nil, nil, http.StatusUnauthorized, 0, `{"error":"invalid or expired session"}`},
		{"service failure", "valid", nil, errors.New("private store error"), http.StatusInternalServerError, 1, `{"error":"internal server error"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			handler := groupInvitationHandler(fakeConversationService{listPendingGroupInvitations: func(_ context.Context, userID int64) ([]conversation.GroupInvitation, error) {
				calls++
				if userID != 42 {
					t.Fatal("invitation list must use the authenticated user")
				}
				return tt.invitations, tt.serviceError
			}})
			req := httptest.NewRequest(http.MethodGet, "/conversations/invitations?user_id=999", nil)
			req.Header.Set("X-User-ID", "999")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || calls != tt.calls || rec.Body.String() != tt.body+"\n" {
				t.Fatalf("status = %d, calls = %d, body = %q, want %d, %d, %s", rec.Code, calls, rec.Body.String(), tt.status, tt.calls, tt.body)
			}
			if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("unexpected invitation list headers: %v", rec.Header())
			}
		})
	}
}

func TestConversationGroupInvitationResponseRoute(t *testing.T) {
	const accepted = `{"status":"accepted"}`
	const declined = `{"status":"declined"}`
	for _, tt := range []struct {
		name, id, body, cookie, contentType string
		crossOrigin                         bool
		response                            conversation.InvitationStatus
		serviceError                        error
		status, calls                       int
	}{
		{"accept", "7", accepted, "valid", "application/json", false, conversation.InvitationStatusAccepted, nil, http.StatusNoContent, 1},
		{"decline", "7", declined, "valid", "application/json", false, conversation.InvitationStatusDeclined, nil, http.StatusNoContent, 1},
		{"missing session", "7", accepted, "", "application/json", false, "", nil, http.StatusUnauthorized, 0},
		{"cross origin", "7", accepted, "valid", "application/json", true, "", nil, http.StatusForbidden, 0},
		{"invalid ID", "0", accepted, "valid", "application/json", false, "", nil, http.StatusBadRequest, 0},
		{"null body", "7", `null`, "valid", "application/json", false, "", nil, http.StatusBadRequest, 0},
		{"unexpected recipient", "7", `{"status":"accepted","user_id":999}`, "valid", "application/json", false, "", nil, http.StatusBadRequest, 0},
		{"invalid status", "7", `{"status":"pending"}`, "valid", "application/json", false, conversation.InvitationStatusPending, conversation.ErrInvalidInvitationResponse, http.StatusBadRequest, 1},
		{"missing status", "7", `{}`, "valid", "application/json", false, "", conversation.ErrInvalidInvitationResponse, http.StatusBadRequest, 1},
		{"invitation not found", "7", accepted, "valid", "application/json", false, conversation.InvitationStatusAccepted, conversation.ErrInvitationNotFound, http.StatusNotFound, 1},
		{"already answered", "7", declined, "valid", "application/json", false, conversation.InvitationStatusDeclined, conversation.ErrInvitationAlreadyAnswered, http.StatusConflict, 1},
		{"group full", "7", accepted, "valid", "application/json", false, conversation.InvitationStatusAccepted, conversation.ErrMemberLimit, http.StatusConflict, 1},
		{"body too large", "7", strings.Repeat("x", 4097), "valid", "application/json", false, "", nil, http.StatusRequestEntityTooLarge, 0},
		{"unsupported media", "7", accepted, "valid", "text/plain", false, "", nil, http.StatusUnsupportedMediaType, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			handler := groupInvitationHandler(fakeConversationService{respondToInvitation: func(_ context.Context, id, userID int64, response conversation.InvitationStatus) error {
				calls++
				if id != 7 || userID != 42 || response != tt.response {
					t.Fatalf("unexpected response: conversation %d, user %d, status %q", id, userID, response)
				}
				if tt.serviceError != nil {
					return fmt.Errorf("respond to invitation: %w", tt.serviceError)
				}
				return nil
			}})
			req := httptest.NewRequest(http.MethodPatch, "/conversations/invitations/"+tt.id+"?user_id=999", strings.NewReader(tt.body))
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
				t.Fatalf("status = %d, calls = %d, want %d, %d", rec.Code, calls, tt.status, tt.calls)
			}
			if tt.status == http.StatusNoContent && (rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "") {
				t.Fatalf("unexpected response: %v %q", rec.Header(), rec.Body.String())
			}
			if tt.serviceError != nil && rec.Body.String() != fmt.Sprintf("{\"error\":%q}\n", tt.serviceError.Error()) {
				t.Fatalf("response body = %q, want error %q", rec.Body.String(), tt.serviceError)
			}
		})
	}
}
