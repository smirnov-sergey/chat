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
	"chat/internal/validation"
)

func groupManagementRequest(method, id, body string) *http.Request {
	req := httptest.NewRequest(method, "/conversations/"+id+"/group?user_id=999", strings.NewReader(body))
	req.SetPathValue("id", id)
	req.Header.Set("X-User-ID", "999")
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	return req
}

func TestConversationHandlerGroupManagement(t *testing.T) {
	for _, tt := range []struct {
		name, method string
		err          error
		status       int
		message      string
	}{
		{"read", http.MethodGet, nil, 200, ""},
		{"rename", http.MethodPatch, nil, 200, ""},
		{"read unavailable group", http.MethodGet, conversation.ErrNotFound, 404, conversation.ErrNotFound.Error()},
		{"rename unavailable group", http.MethodPatch, conversation.ErrNotFound, 404, conversation.ErrNotFound.Error()},
		{"rename by member", http.MethodPatch, conversation.ErrOwnerRequired, 403, conversation.ErrOwnerRequired.Error()},
		{"rename invalid name", http.MethodPatch, validation.ErrInvalidConversationGroupName, 400, validation.ErrInvalidConversationGroupName.Error()},
		{"storage error", http.MethodPatch, errors.New("private database details"), 500, "internal server error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			type traceKey struct{}
			ctx := context.WithValue(t.Context(), traceKey{}, "group-trace")
			createdAt := time.Date(2026, 12, 11, 15, 0, 0, 0, time.FixedZone("UTC+3", 10800))
			calls := 0
			respond := func(gotCtx context.Context, id, userID int64) (*conversation.Group, error) {
				calls++
				if gotCtx.Value(traceKey{}) != "group-trace" || id != 7 || userID != 42 {
					t.Fatal("service must receive request context, path ID and verified user ID")
				}
				if tt.err != nil {
					return nil, fmt.Errorf("group management: %w", tt.err)
				}
				return &conversation.Group{
					Conversation: conversation.Conversation{ID: id, Type: conversation.TypeGroup, CreatedAt: createdAt},
					OwnerUserID:  42,
					Name:         "Друзья",
				}, nil
			}
			var handle http.HandlerFunc
			var body string
			if tt.method == http.MethodGet {
				handle = handlers.NewConversationHandler(fakeConversationService{getGroupByID: respond}).GetGroupByID
			} else {
				fake := fakeConversationService{renameGroup: func(ctx context.Context, id, userID int64, name string) (*conversation.Group, error) {
					if name != " Друзья " {
						t.Fatal("service must receive the original name")
					}
					return respond(ctx, id, userID)
				}}
				handle = handlers.NewConversationHandler(fake).RenameGroup
				body = `{"name":" Друзья "}`
			}
			rec := httptest.NewRecorder()
			handlers.SessionMiddleware(conversationSessionAuthenticator{})(handle).ServeHTTP(rec, groupManagementRequest(tt.method, "7", body).WithContext(ctx))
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
				got.OwnerUserID != 42 || got.CreatedAt != createdAt.UTC() {
				t.Fatalf("unexpected response body: %s", rec.Body.String())
			}
		})
	}
}

func TestConversationHandlerGroupManagementRejectsInvalidRequest(t *testing.T) {
	groupHandler := handlers.NewConversationHandler(nil)
	for _, tt := range []struct {
		name, method, id, body string
		handle                 http.HandlerFunc
		status                 int
		message                string
	}{
		{"read invalid ID", http.MethodGet, "0", "", groupHandler.GetGroupByID, 400, "invalid conversation ID"},
		{"rename invalid ID", http.MethodPatch, "0", "", groupHandler.RenameGroup, 400, "invalid conversation ID"},
		{"missing name", http.MethodPatch, "7", `{}`, groupHandler.RenameGroup, 400, "invalid request body"},
		{"null name", http.MethodPatch, "7", `{"name":null}`, groupHandler.RenameGroup, 400, "invalid request body"},
		{"wrong name type", http.MethodPatch, "7", `{"name":1}`, groupHandler.RenameGroup, 400, "invalid request body"},
		{"unknown field", http.MethodPatch, "7", `{"name":"Друзья","owner_user_id":999}`, groupHandler.RenameGroup, 400, "invalid request body"},
		{"large body", http.MethodPatch, "7", strings.Repeat(" ", 4097), groupHandler.RenameGroup, 413, "request body too large"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler := handlers.SessionMiddleware(conversationSessionAuthenticator{})(tt.handle)
			handler.ServeHTTP(rec, groupManagementRequest(tt.method, tt.id, tt.body))
			assertConversationError(t, rec, tt.status, tt.message)
		})
	}
	for method, handle := range map[string]http.HandlerFunc{http.MethodGet: groupHandler.GetGroupByID, http.MethodPatch: groupHandler.RenameGroup} {
		req := groupManagementRequest(method, "7", `{"name":"Друзья"}`)
		req.Header.Del("Cookie")
		rec := httptest.NewRecorder()
		handle.ServeHTTP(rec, req)
		assertConversationError(t, rec, http.StatusUnauthorized, session.ErrInvalid.Error())
	}
}
