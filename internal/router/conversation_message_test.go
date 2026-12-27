package router_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
	"chat/internal/service"
)

type fakeConversationMessageService struct {
	create                  func(context.Context, int64, int64, string, string) (*conversation.Message, error)
	getFile                 func(context.Context, int64, int64, int64, int64) (*service.MessageFileDownload, error)
	edit                    func(context.Context, int64, int64, int64, string) (*conversation.Message, error)
	list                    func(context.Context, int64, int64, *int64) (*conversation.MessagePage, error)
	search                  func(context.Context, int64, int64, string, *int64) (*conversation.MessagePage, error)
	advanceReadMarker       func(context.Context, int64, int64, int64) error
	listGroupMessageReaders func(context.Context, int64, int64, int64) ([]conversation.GroupMember, error)
	delete                  func(context.Context, int64, int64, int64, conversation.MessageDeletionScope) error
}

func (fake fakeConversationMessageService) GetFile(ctx context.Context, conversationID, userID, messageID, fileID int64) (*service.MessageFileDownload, error) {
	return fake.getFile(ctx, conversationID, userID, messageID, fileID)
}

func (fake fakeConversationMessageService) Edit(ctx context.Context, conversationID, userID, messageID int64, text string) (*conversation.Message, error) {
	return fake.edit(ctx, conversationID, userID, messageID, text)
}

func (fake fakeConversationMessageService) Delete(ctx context.Context, conversationID, userID, messageID int64, scope conversation.MessageDeletionScope) error {
	return fake.delete(ctx, conversationID, userID, messageID, scope)
}

func (fake fakeConversationMessageService) ListGroupMessageReaders(ctx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error) {
	return fake.listGroupMessageReaders(ctx, conversationID, currentUserID, messageID)
}

func (fake fakeConversationMessageService) Search(ctx context.Context, conversationID, currentUserID int64, query string, beforeID *int64) (*conversation.MessagePage, error) {
	return fake.search(ctx, conversationID, currentUserID, query, beforeID)
}

func (fake fakeConversationMessageService) Create(ctx context.Context, conversationID, userID int64, text string, clientMessageID string, upload *conversation.MessageFileUpload) (*conversation.Message, error) {
	if upload != nil {
		panic("unexpected file upload")
	}
	return fake.create(ctx, conversationID, userID, text, clientMessageID)
}

func TestConversationMessageRoute(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, cookie string
		crossOrigin                bool
		status, calls              int
	}{
		{"create", "POST", "/conversations/7/messages", "valid", false, 201, 1},
		{"missing session", "POST", "/conversations/7/messages", "", false, 401, 0},
		{"invalid session", "POST", "/conversations/7/messages", "invalid", false, 401, 0},
		{"cross origin", "POST", "/conversations/7/messages", "valid", true, 403, 0},
		{"invalid ID", "POST", "/conversations/abc/messages", "valid", false, 400, 0},
		{"wrong method", "DELETE", "/conversations/7/messages", "valid", false, 405, 0},
		{"wrong path", "POST", "/conversations/7/messages/extra/unknown", "valid", false, 404, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			messages := fakeConversationMessageService{create: func(_ context.Context, conversationID, userID int64, text string, clientMessageID string) (*conversation.Message, error) {
				calls++
				if conversationID != 7 || userID != 42 || text != "hello" || clientMessageID != "0c9346c6-bc87-4a2d-b813-22c4110d3a14" {
					t.Fatal("route must use path ID, session user and body text")
				}
				return &conversation.Message{ID: 9, ConversationID: conversationID, SenderUserID: userID, Text: text}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(handlers.NewUserHandler(fakeUserService{}, true, 1024), handlers.NewConversationHandler(nil), handlers.NewConversationMessageHandler(messages, 1024), nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", strings.NewReader(`{"text":"hello","client_message_id":"0c9346c6-bc87-4a2d-b813-22c4110d3a14"}`))
			req.Header.Set("Content-Type", "application/json")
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
				t.Fatalf("status=%d calls=%d, want %d/%d; body=%s", rec.Code, calls, tt.status, tt.calls, rec.Body.String())
			}
		})
	}
}

func (fake fakeConversationMessageService) List(ctx context.Context, conversationID, userID int64, beforeID *int64) (*conversation.MessagePage, error) {
	return fake.list(ctx, conversationID, userID, beforeID)
}

func (fakeConversationMessageService) ListAfter(context.Context, int64, int64, int64) (*conversation.MessagePage, error) {
	panic("unexpected ListAfter call")
}

func (fake fakeConversationMessageService) AdvanceReadMarker(ctx context.Context, conversationID, userID, messageID int64) error {
	return fake.advanceReadMarker(ctx, conversationID, userID, messageID)
}

func TestConversationReadMarkerRoute(t *testing.T) {
	const validBody = `{"message_id":50}`
	for _, tt := range []struct {
		name, id, cookie, mediaType, body string
		crossOrigin, call                 bool
		serviceErr                        error
		status                            int
	}{
		{"success", "7", "valid", "application/json", validBody, false, true, nil, 204},
		{"inaccessible target", "7", "valid", "application/json", validBody, false, true, conversation.ErrNotFound, 404},
		{"missing session", "7", "", "application/json", validBody, false, false, nil, 401},
		{"cross origin", "7", "valid", "application/json", validBody, true, false, nil, 403},
		{"invalid conversation ID", "0", "valid", "application/json", validBody, false, false, nil, 400},
		{"missing message ID", "7", "valid", "application/json", `{}`, false, false, nil, 400},
		{"null message ID", "7", "valid", "application/json", `{"message_id":null}`, false, false, nil, 400},
		{"negative message ID", "7", "valid", "application/json", `{"message_id":-1}`, false, false, nil, 400},
		{"forged user ID", "7", "valid", "application/json", `{"message_id":50,"user_id":999}`, false, false, nil, 400},
		{"wrong media type", "7", "valid", "text/plain", validBody, false, false, nil, 415},
		{"body too large", "7", "valid", "application/json", validBody + strings.Repeat(" ", 4096), false, false, nil, 413},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			messages := fakeConversationMessageService{advanceReadMarker: func(_ context.Context, conversationID, userID, messageID int64) error {
				called = true
				if conversationID != 7 || userID != 42 || messageID != 50 {
					t.Fatal("route must use path conversation, session user and body message")
				}
				return tt.serviceErr
			}}
			sessions := fakeSessionAuthenticator(func(context.Context, string) (*session.Session, error) {
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, nil, handlers.NewConversationMessageHandler(messages, 1024), nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(http.MethodPut, "/conversations/"+tt.id+"/messages/read-marker?user_id=999", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.mediaType)
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			if tt.crossOrigin {
				req.Header.Set("Origin", "https://other.example")
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || called != tt.call {
				t.Fatalf("status=%d called=%t, want %d/%t; body=%s", rec.Code, called, tt.status, tt.call, rec.Body.String())
			}
			if tt.status == 204 && (rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "") {
				t.Fatal("204 must have an empty body, no-store and no new cookie")
			}
		})
	}
}

func TestGroupMessageReadersRoute(t *testing.T) {
	for _, tt := range []struct {
		name, method, conversationID, messageID, cookie string
		readers                                         []conversation.GroupMember
		serviceErr                                      error
		status                                          int
		call                                            bool
		body                                            string
	}{
		{"success", "GET", "7", "50", "valid", []conversation.GroupMember{{UserID: 43, Username: "anna"}}, nil, 200, true, `[{"user_id":43,"username":"anna"}]`},
		{"no readers", "GET", "7", "50", "valid", nil, nil, 200, true, `[]`},
		{"inaccessible message", "GET", "7", "50", "valid", nil, conversation.ErrNotFound, 404, true, ""},
		{"storage failure", "GET", "7", "50", "valid", nil, errors.New("storage failure"), 500, true, ""},
		{"missing session", "GET", "7", "50", "", nil, nil, 401, false, ""},
		{"invalid conversation ID", "GET", "0", "50", "valid", nil, nil, 400, false, ""},
		{"invalid message ID", "GET", "7", "abc", "valid", nil, nil, 400, false, ""},
		{"nonpositive message ID", "GET", "7", "0", "valid", nil, nil, 400, false, ""},
		{"wrong method", "POST", "7", "50", "valid", nil, nil, 405, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			messages := fakeConversationMessageService{listGroupMessageReaders: func(_ context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error) {
				called = true
				if conversationID != 7 || currentUserID != 42 || messageID != 50 {
					t.Fatal("route must use path IDs and session user")
				}
				return tt.readers, tt.serviceErr
			}}
			sessions := fakeSessionAuthenticator(func(context.Context, string) (*session.Session, error) {
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, nil, handlers.NewConversationMessageHandler(messages, 1024), nil, nil)
			handler := handlers.SessionMiddleware(sessions)(appRouter)
			req := httptest.NewRequest(tt.method, "/conversations/"+tt.conversationID+"/messages/"+tt.messageID+"/readers?user_id=999", nil)
			req.Header.Set("X-User-ID", "999")
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status || called != tt.call {
				t.Fatalf("status=%d called=%t, want %d/%t; body=%s", rec.Code, called, tt.status, tt.call, rec.Body.String())
			}
			if tt.status == 200 && (strings.TrimSpace(rec.Body.String()) != tt.body || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "") {
				t.Fatalf("unexpected readers response: headers=%v body=%s", rec.Header(), rec.Body.String())
			}
		})
	}
}
