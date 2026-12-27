package router_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
	"chat/internal/validation"
)

func TestConversationMessageSearchRoute(t *testing.T) {
	const path = "/conversations/7/messages/search"
	const query = " Привет 100%_ "
	validQuery := "q=" + url.QueryEscape(query)
	cursor := int64(150)
	nextCursor := int64(100)
	message := conversation.Message{
		ID: 100, ConversationID: 7, SenderUserID: 42, Kind: conversation.MessageKindSent,
		Text: "Привет 100%_", CreatedAt: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
	}
	for _, tt := range []struct {
		name, method, path, rawQuery, cookie string
		wantQuery                            string
		wantCursor                           *int64
		page                                 *conversation.MessagePage
		serviceErr                           error
		status, calls                        int
	}{
		{"first page", "GET", path, validQuery, "valid", query, nil, &conversation.MessagePage{Messages: []conversation.Message{message}, NextCursor: &nextCursor}, nil, 200, 1},
		{"next page", "GET", path, validQuery + "&before_id=150", "valid", query, &cursor, &conversation.MessagePage{}, nil, 200, 1},
		{"missing session", "GET", path, validQuery, "", "", nil, nil, nil, 401, 0},
		{"invalid session", "GET", path, validQuery, "invalid", "", nil, nil, nil, 401, 0},
		{"invalid path ID", "GET", "/conversations/0/messages/search", validQuery, "valid", "", nil, nil, nil, 400, 0},
		{"missing query", "GET", path, "", "valid", "", nil, nil, nil, 400, 0},
		{"duplicate query", "GET", path, "q=first&q=second", "valid", "", nil, nil, nil, 400, 0},
		{"malformed encoding", "GET", path, "q=%ZZ", "valid", "", nil, nil, nil, 400, 0},
		{"invalid query", "GET", path, "q=ab", "valid", "ab", nil, nil, validation.ErrInvalidMessageSearchQuery, 400, 1},
		{"empty cursor", "GET", path, validQuery + "&before_id=", "valid", "", nil, nil, nil, 400, 0},
		{"zero cursor", "GET", path, validQuery + "&before_id=0", "valid", "", nil, nil, nil, 400, 0},
		{"negative cursor", "GET", path, validQuery + "&before_id=-1", "valid", "", nil, nil, nil, 400, 0},
		{"overflowing cursor", "GET", path, validQuery + "&before_id=9223372036854775808", "valid", "", nil, nil, nil, 400, 0},
		{"duplicate cursor", "GET", path, validQuery + "&before_id=1&before_id=2", "valid", "", nil, nil, nil, 400, 0},
		{"inaccessible conversation", "GET", path, validQuery, "valid", query, nil, nil, conversation.ErrNotFound, 404, 1},
		{"storage failure", "GET", path, validQuery, "valid", query, nil, nil, errors.New("storage failure"), 500, 1},
		{"wrong method", "POST", path, validQuery, "valid", "", nil, nil, nil, 405, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			messages := fakeConversationMessageService{search: func(_ context.Context, id, userID int64, query string, beforeID *int64) (*conversation.MessagePage, error) {
				calls++
				if id != 7 || userID != 42 || query != tt.wantQuery || (beforeID == nil) != (tt.wantCursor == nil) {
					t.Fatal("incorrect search service arguments")
				}
				if beforeID != nil && *beforeID != *tt.wantCursor {
					t.Fatal("incorrect cursor")
				}
				return tt.page, tt.serviceErr
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, nil, handlers.NewConversationMessageHandler(messages, 1024), nil, nil)
			handler := handlers.SessionMiddleware(sessions)(appRouter)
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.URL.RawQuery = tt.rawQuery + "&user_id=999"
			req.Header.Set("X-User-ID", "999")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || calls != tt.calls {
				t.Fatalf("status=%d calls=%d, want %d/%d; body=%s", rec.Code, calls, tt.status, tt.calls, rec.Body.String())
			}
			if tt.status == 200 {
				if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
					t.Fatalf("unexpected search response headers: %v", rec.Header())
				}
				var page dto.ConversationMessagePageResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.Messages == nil || len(page.Messages) != len(tt.page.Messages) || (page.NextCursor == nil) != (tt.page.NextCursor == nil) {
					t.Fatalf("unexpected search page: %s (%v)", rec.Body.String(), err)
				}
				if page.NextCursor != nil && (*page.NextCursor != nextCursor || page.Messages[0].ID != message.ID || page.Messages[0].Text != message.Text) {
					t.Fatalf("unexpected search page: %s", rec.Body.String())
				}
			}
		})
	}
}
