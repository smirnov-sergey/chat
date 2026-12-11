package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
)

func groupOwnershipRequest(id, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPut, "/conversations/"+id+"/group/owner?user_id=999", strings.NewReader(body))
	req.SetPathValue("id", id)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-ID", "999")
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	return req
}

func TestConversationHandlerTransferGroupOwnership(t *testing.T) {
	for _, tt := range []struct {
		name    string
		err     error
		status  int
		message string
	}{
		{"transfer", nil, 200, ""},
		{"not owner", conversation.ErrOwnerRequired, 403, conversation.ErrOwnerRequired.Error()},
		{"group or participant not found", conversation.ErrNotFound, 404, conversation.ErrNotFound.Error()},
		{"storage failure", errors.New("private database details"), 500, "internal server error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			type traceKey struct{}
			ctx := context.WithValue(t.Context(), traceKey{}, "transfer-trace")
			createdAt := time.Date(2026, 12, 11, 15, 0, 0, 0, time.FixedZone("UTC+3", 10800))
			calls := 0
			fake := fakeConversationService{transferOwnership: func(gotCtx context.Context, id, currentUserID, newOwnerID int64) (*conversation.Group, error) {
				calls++
				if gotCtx.Value(traceKey{}) != "transfer-trace" || id != 7 || currentUserID != 42 || newOwnerID != 43 {
					t.Fatal("service must receive the request context, path ID, verified user and target user")
				}
				if tt.err != nil {
					return nil, fmt.Errorf("transfer group ownership: %w", tt.err)
				}
				return &conversation.Group{
					Conversation: conversation.Conversation{ID: id, Type: conversation.TypeGroup, CreatedAt: createdAt},
					OwnerUserID:  newOwnerID,
					Name:         "Друзья",
				}, nil
			}}
			handler := http.HandlerFunc(handlers.NewConversationHandler(fake).TransferGroupOwnership)
			rec := httptest.NewRecorder()
			handlers.SessionMiddleware(conversationSessionAuthenticator{})(handler).ServeHTTP(rec, groupOwnershipRequest("7", `{"user_id":43}`).WithContext(ctx))
			if calls != 1 {
				t.Fatalf("service calls = %d, want 1", calls)
			}
			if tt.err != nil {
				assertConversationError(t, rec, tt.status, tt.message)
				return
			}
			if rec.Code != tt.status || rec.Header().Get("Content-Type") != "application/json" ||
				rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("unexpected response: %d %v %s", rec.Code, rec.Header(), rec.Body.String())
			}
			var got dto.ConversationGroupResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.ID != 7 || got.Type != conversation.TypeGroup || got.Name != "Друзья" ||
				got.OwnerUserID != 43 || got.CreatedAt != createdAt.UTC() {
				t.Fatalf("unexpected response body: %s", rec.Body.String())
			}
		})
	}
}

func TestConversationHandlerTransferGroupOwnershipRejectsInvalidRequest(t *testing.T) {
	handle := http.HandlerFunc(handlers.NewConversationHandler(nil).TransferGroupOwnership)
	handler := handlers.SessionMiddleware(conversationSessionAuthenticator{})(handle)
	for _, tt := range []struct {
		name, id, body, contentType string
		status                      int
		message                     string
	}{
		{"invalid conversation ID", "0", `{"user_id":43}`, "application/json", 400, "invalid conversation ID"},
		{"missing user ID", "7", `{}`, "application/json", 400, "invalid request body"},
		{"null user ID", "7", `{"user_id":null}`, "application/json", 400, "invalid request body"},
		{"zero user ID", "7", `{"user_id":0}`, "application/json", 400, "invalid request body"},
		{"negative user ID", "7", `{"user_id":-1}`, "application/json", 400, "invalid request body"},
		{"wrong user ID type", "7", `{"user_id":"43"}`, "application/json", 400, "invalid request body"},
		{"forged owner", "7", `{"user_id":43,"owner_user_id":999}`, "application/json", 400, "invalid request body"},
		{"large body", "7", strings.Repeat(" ", 4097), "application/json", 413, "request body too large"},
		{"wrong content type", "7", `{"user_id":43}`, "text/plain", 415, "Content-Type must be application/json"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := groupOwnershipRequest(tt.id, tt.body)
			req.Header.Set("Content-Type", tt.contentType)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assertConversationError(t, rec, tt.status, tt.message)
		})
	}
	req := groupOwnershipRequest("7", `{"user_id":43}`)
	req.Header.Del("Cookie")
	rec := httptest.NewRecorder()
	handle.ServeHTTP(rec, req)
	assertConversationError(t, rec, http.StatusUnauthorized, session.ErrInvalid.Error())
}
