package router_test

import (
	"bytes"
	"context"
	"mime"
	"net/http"
	"net/http/httptest"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/model/session"
	"chat/internal/router"
	"chat/internal/service"
)

type testMessageDownload struct {
	*bytes.Reader
	closed bool
}

func (file *testMessageDownload) Close() error {
	file.closed = true
	return nil
}

func TestConversationMessageFileRoute(t *testing.T) {
	const path = "/conversations/7/messages/9/files/11"
	const data = "image bytes"
	for _, tt := range []struct {
		name, method, path, cookie, byteRange string
		serviceErr                            error
		status, calls                         int
		body                                  string
	}{
		{"get", "GET", path, "valid", "", nil, 200, 1, data},
		{"head", "HEAD", path, "valid", "", nil, 200, 1, ""},
		{"range", "GET", path, "valid", "bytes=0-4", nil, 206, 1, "image"},
		{"missing session", "GET", path, "", "", nil, 401, 0, ""},
		{"invalid conversation", "GET", "/conversations/0/messages/9/files/11", "valid", "", nil, 400, 0, ""},
		{"invalid message", "GET", "/conversations/7/messages/0/files/11", "valid", "", nil, 400, 0, ""},
		{"invalid file", "GET", "/conversations/7/messages/9/files/0", "valid", "", nil, 400, 0, ""},
		{"inaccessible", "GET", path, "valid", "", conversation.ErrMessageFileNotFound, 404, 1, ""},
		{"inaccessible head", "HEAD", path, "valid", "", conversation.ErrMessageFileNotFound, 404, 1, ""},
		{"wrong method", "POST", path, "valid", "", nil, 405, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			file := &testMessageDownload{Reader: bytes.NewReader([]byte(data))}
			messages := fakeConversationMessageService{getFile: func(_ context.Context, conversationID, userID, messageID, fileID int64) (*service.MessageFileDownload, error) {
				calls++
				if conversationID != 7 || userID != 42 || messageID != 9 || fileID != 11 {
					t.Fatal("unexpected file access IDs")
				}
				if tt.serviceErr != nil {
					return nil, tt.serviceErr
				}
				return &service.MessageFileDownload{MessageFile: &conversation.MessageFile{ID: fileID, Filename: "Фото.png", MimeType: "image/png"}, File: file}, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			h := handlers.SessionMiddleware(sessions)(router.New(nil, nil, handlers.NewConversationMessageHandler(messages, 1024), nil, nil))
			req := httptest.NewRequest(tt.method, tt.path, nil)
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "chat_session", Value: tt.cookie})
			}
			if tt.byteRange != "" {
				req.Header.Set("Range", tt.byteRange)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.status || calls != tt.calls {
				t.Fatalf("response = %d, calls = %d, body = %s", rec.Code, calls, rec.Body.String())
			}
			if rec.Code != 200 && rec.Code != 206 {
				if file.closed {
					t.Fatal("unexpected file close on rejected request")
				}
				return
			}
			disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
			if err != nil || disposition != "inline" || params["filename"] != "Фото.png" || !file.closed || rec.Body.String() != tt.body ||
				rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Type") != "image/png" {
				t.Fatalf("unexpected file response: %v, %s", rec.Header(), rec.Body.String())
			}
			if tt.byteRange != "" && rec.Header().Get("Content-Range") != "bytes 0-4/11" {
				t.Fatalf("Content-Range = %q", rec.Header().Get("Content-Range"))
			}
		})
	}
}
