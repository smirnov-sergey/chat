package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/model/user"
)

func TestConversationHandlerListByUser(t *testing.T) {
	createdAt := time.Date(2026, 11, 21, 15, 0, 0, 123456000, time.FixedZone("UTC+3", 3*60*60))
	peerReadID := int64(8)
	groupReadID := int64(10)
	for _, tt := range []struct {
		name          string
		conversations []conversation.ListItem
	}{
		{"ordered list", []conversation.ListItem{
			{
				ID: 7, Type: conversation.TypeDirect, Title: "Анна", CreatedAt: createdAt,
				LastMessage:           &conversation.Message{ID: 9, ConversationID: 7, SenderUserID: 43, Text: "Привет!", CreatedAt: createdAt.Add(time.Minute)},
				HasUnread:             true,
				PeerLastReadMessageID: &peerReadID,
			},
			{ID: 6, Type: conversation.TypeDirect, Title: "Олег", CreatedAt: createdAt},
			{ID: 3, Type: conversation.TypePersonal, Title: "Избранное", CreatedAt: createdAt.Add(-time.Hour)},
			{ID: 2, Type: conversation.TypeGroup, Title: "Семья", CreatedAt: createdAt.Add(-2 * time.Hour), GroupMaxReadMessageID: &groupReadID},
			{ID: 1, Type: conversation.TypeGroup, Title: "Друзья", CreatedAt: createdAt.Add(-3 * time.Hour)},
		}},
		{"empty list", []conversation.ListItem{}},
		{"nil list", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			type traceKey struct{}
			ctx := context.WithValue(t.Context(), traceKey{}, "list-trace")
			original := slices.Clone(tt.conversations)
			calls := 0
			s := fakeConversationService{listByUser: func(gotCtx context.Context, currentUserID int64) ([]conversation.ListItem, error) {
				calls++
				if gotCtx.Value(traceKey{}) != "list-trace" || currentUserID != 42 {
					t.Fatal("service must receive the request context and verified user ID")
				}
				return tt.conversations, nil
			}}
			handler := handlers.SessionMiddleware(conversationSessionAuthenticator{})(http.HandlerFunc(handlers.NewConversationHandler(s).ListByUser))
			req := httptest.NewRequest(http.MethodGet, "/conversations?user_id=999", nil).WithContext(ctx)
			req.Header.Set("X-User-ID", "999")
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || calls != 1 {
				t.Fatalf("status=%d, calls=%d; want 200 and 1", rec.Code, calls)
			}
			if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatal("list must return JSON without caching or a new cookie")
			}
			var body []map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body == nil || len(body) != len(tt.conversations) {
				t.Fatalf("unexpected JSON array: %s", rec.Body.String())
			}
			for i, c := range tt.conversations {
				var title string
				if err := json.Unmarshal(body[i]["title"], &title); err != nil {
					t.Fatal(err)
				}
				wantFields := 6
				if c.PeerLastReadMessageID != nil {
					wantFields++
					if string(body[i]["peer_last_read_message_id"]) != fmt.Sprint(*c.PeerLastReadMessageID) {
						t.Fatalf("unexpected peer read marker for item %d: %s", i, rec.Body.String())
					}
				} else if _, exists := body[i]["peer_last_read_message_id"]; exists {
					t.Fatalf("peer read marker must be absent for item %d: %s", i, rec.Body.String())
				}
				if c.GroupMaxReadMessageID != nil {
					wantFields++
					if string(body[i]["group_max_read_message_id"]) != fmt.Sprint(*c.GroupMaxReadMessageID) {
						t.Fatalf("unexpected group read marker for item %d: %s", i, rec.Body.String())
					}
				} else if _, exists := body[i]["group_max_read_message_id"]; exists {
					t.Fatalf("group read marker must be absent for item %d: %s", i, rec.Body.String())
				}
				if len(body[i]) != wantFields || title != c.Title || string(body[i]["id"]) != fmt.Sprint(c.ID) || string(body[i]["type"]) != `"`+string(c.Type)+`"` ||
					string(body[i]["created_at"]) != `"`+c.CreatedAt.UTC().Format(time.RFC3339Nano)+`"` || string(body[i]["has_unread"]) != fmt.Sprint(c.HasUnread) {
					t.Fatalf("unexpected item %d: %s", i, rec.Body.String())
				}
				lastMessage := body[i]["last_message"]
				if c.LastMessage == nil {
					if string(lastMessage) != "null" {
						t.Fatalf("item %d last_message = %s, want null", i, lastMessage)
					}
					continue
				}
				var message dto.ConversationMessageResponse
				if err := json.Unmarshal(lastMessage, &message); err != nil {
					t.Fatal(err)
				}
				if message.ID != c.LastMessage.ID || message.ConversationID != c.ID || message.SenderUserID != c.LastMessage.SenderUserID ||
					message.Text != c.LastMessage.Text || message.CreatedAt != c.LastMessage.CreatedAt.UTC() {
					t.Fatalf("unexpected last_message for item %d: %s", i, lastMessage)
				}
			}
			if len(tt.conversations) == 0 && strings.TrimSpace(rec.Body.String()) != "[]" {
				t.Fatal("empty result must be an empty array, not null")
			}
			if !slices.Equal(tt.conversations, original) {
				t.Fatal("response conversion must not modify the service result")
			}
		})
	}
}

func TestConversationHandlerListByUserRequiresIdentity(t *testing.T) {
	for _, withMiddleware := range []bool{false, true} {
		t.Run(fmt.Sprintf("middleware_%v", withMiddleware), func(t *testing.T) {
			var handler http.Handler = http.HandlerFunc(handlers.NewConversationHandler(nil).ListByUser)
			if withMiddleware {
				handler = handlers.SessionMiddleware(conversationSessionAuthenticator{})(handler)
			}
			req := httptest.NewRequest(http.MethodGet, "/conversations", nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assertConversationError(t, rec, http.StatusUnauthorized, session.ErrInvalid.Error())
		})
	}
}

func TestConversationHandlerListByUserServiceErrors(t *testing.T) {
	for _, tt := range []struct {
		err     error
		status  int
		message string
	}{
		{user.ErrNotFound, http.StatusNotFound, user.ErrNotFound.Error()},
		{errors.New("private database details"), http.StatusInternalServerError, "internal server error"},
	} {
		t.Run(tt.message, func(t *testing.T) {
			s := fakeConversationService{listByUser: func(context.Context, int64) ([]conversation.ListItem, error) {
				return nil, fmt.Errorf("list failed: %w", tt.err)
			}}
			handler := handlers.SessionMiddleware(conversationSessionAuthenticator{})(http.HandlerFunc(handlers.NewConversationHandler(s).ListByUser))
			req := httptest.NewRequest(http.MethodGet, "/conversations", nil)
			req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assertConversationError(t, rec, tt.status, tt.message)
		})
	}
}
