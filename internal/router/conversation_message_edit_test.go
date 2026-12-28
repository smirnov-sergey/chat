package router_test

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
	"chat/internal/router"
	"chat/internal/validation"
)

func TestConversationMessageEditRoute(t *testing.T) {
	const path = "/conversations/7/messages/50"
	const text = "  Привет!\n"
	const validBody = `{"text":"  Привет!\n"}`
	const jsonType = "application/json"
	clientID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	createdAt := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	editedAt := createdAt.Add(time.Minute)
	for _, tt := range []struct {
		name, method, path, cookie, mediaType, body string
		crossOrigin, call, edited                   bool
		wantText                                    string
		serviceErr                                  error
		status                                      int
		message                                     string
	}{
		{"edited", http.MethodPatch, path, "valid", jsonType, validBody, false, true, true, text, nil, 200, ""},
		{"unchanged original", http.MethodPatch, path, "valid", jsonType, validBody, false, true, false, text, nil, 200, ""},
		{"inaccessible message", http.MethodPatch, path, "valid", jsonType, validBody, false, true, false, text, conversation.ErrNotFound, 404, conversation.ErrNotFound.Error()},
		{"storage failure", http.MethodPatch, path, "valid", jsonType, validBody, false, true, false, text, errors.New("private SQL details"), 500, "internal server error"},
		{"missing session", http.MethodPatch, path, "", jsonType, validBody, false, false, false, "", nil, 401, session.ErrInvalid.Error()},
		{"invalid session", http.MethodPatch, path, "invalid", jsonType, validBody, false, false, false, "", nil, 401, session.ErrInvalid.Error()},
		{"cross origin", http.MethodPatch, path, "valid", jsonType, validBody, true, false, false, "", nil, 403, "cross-origin request blocked"},
		{"invalid conversation ID", http.MethodPatch, "/conversations/0/messages/50", "valid", jsonType, validBody, false, false, false, "", nil, 400, "invalid conversation ID"},
		{"invalid message ID", http.MethodPatch, "/conversations/7/messages/-1", "valid", jsonType, validBody, false, false, false, "", nil, 400, "invalid message ID"},
		{"overflow message ID", http.MethodPatch, "/conversations/7/messages/9223372036854775808", "valid", jsonType, validBody, false, false, false, "", nil, 400, "invalid message ID"},
		{"malformed JSON", http.MethodPatch, path, "valid", jsonType, `{"text":`, false, false, false, "", nil, 400, "invalid request body"},
		{"null body", http.MethodPatch, path, "valid", jsonType, `null`, false, false, false, "", nil, 400, "invalid request body"},
		{"wrong text type", http.MethodPatch, path, "valid", jsonType, `{"text":42}`, false, false, false, "", nil, 400, "invalid request body"},
		{"forged sender", http.MethodPatch, path, "valid", jsonType, `{"text":"hello","sender_user_id":999}`, false, false, false, "", nil, 400, "invalid request body"},
		{"client UUID in body", http.MethodPatch, path, "valid", jsonType, `{"text":"hello","client_message_id":"` + clientID + `"}`, false, false, false, "", nil, 400, "invalid request body"},
		{"additional JSON", http.MethodPatch, path, "valid", jsonType, validBody + `{}`, false, false, false, "", nil, 400, "invalid request body"},
		{"invalid UTF-8", http.MethodPatch, path, "valid", jsonType, "{\"text\":\"\xff\"}", false, false, false, "", nil, 400, "invalid request body"},
		{"missing text", http.MethodPatch, path, "valid", jsonType, `{}`, false, false, false, "", nil, 400, validation.ErrInvalidConversationMessageText.Error()},
		{"null text", http.MethodPatch, path, "valid", jsonType, `{"text":null}`, false, false, false, "", nil, 400, validation.ErrInvalidConversationMessageText.Error()},
		{"clear image caption", http.MethodPatch, path, "valid", jsonType, `{"text":""}`, false, true, true, "", nil, 200, ""},
		{"clear text-only message", http.MethodPatch, path, "valid", jsonType, `{"text":""}`, false, true, false, "", validation.ErrInvalidConversationMessageText, 400, validation.ErrInvalidConversationMessageText.Error()},
		{"invalid text", http.MethodPatch, path, "valid", jsonType, `{"text":"  "}`, false, true, false, "  ", validation.ErrInvalidConversationMessageText, 400, validation.ErrInvalidConversationMessageText.Error()},
		{"wrong media type", http.MethodPatch, path, "valid", "text/plain", validBody, false, false, false, "", nil, 415, "Content-Type must be application/json"},
		{"body too large", http.MethodPatch, path, "valid", jsonType, validBody + strings.Repeat(" ", 65536), false, false, false, "", nil, 413, "request body too large"},
		{"wrong method", http.MethodPost, path, "valid", jsonType, validBody, false, false, false, "", nil, 405, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var file *conversation.MessageFile
			if tt.status == http.StatusOK && tt.wantText == "" {
				file = &conversation.MessageFile{
					ID: 11, ConversationMessageID: 50, Filename: "photo.png", Size: 128, MimeType: "image/png",
					Metadata: conversation.FileMetadata{ImageWidth: 32, ImageHeight: 16},
				}
			}
			type traceKey struct{}
			ctx := context.WithValue(t.Context(), traceKey{}, "trace")
			messages := fakeConversationMessageService{edit: func(gotCtx context.Context, conversationID, userID, messageID int64, gotText string) (*conversation.Message, error) {
				calls++
				if gotCtx.Value(traceKey{}) != "trace" || conversationID != 7 || userID != 42 || messageID != 50 || gotText != tt.wantText {
					t.Fatal("route must use request context, path IDs, session user and unchanged text")
				}
				if tt.serviceErr != nil {
					return nil, fmt.Errorf("edit: %w", tt.serviceErr)
				}
				message := &conversation.Message{
					ID: messageID, ConversationID: conversationID, SenderUserID: userID, SenderUsername: "ivan",
					Kind: conversation.MessageKindSent, ClientMessageID: &clientID, Text: gotText, CreatedAt: createdAt, File: file,
				}
				if tt.edited {
					message.EditedAt = &editedAt
					message.OriginalTextHash = make([]byte, 32)
				}
				return message, nil
			}}
			sessions := fakeSessionAuthenticator(func(_ context.Context, token string) (*session.Session, error) {
				if token != "valid" {
					return nil, session.ErrInvalid
				}
				return &session.Session{UserID: 42}, nil
			})
			appRouter := router.New(nil, nil, handlers.NewConversationMessageHandler(messages, 1024), nil, nil)
			handler := handlers.CrossOriginProtectionMiddleware()(handlers.SessionMiddleware(sessions)(appRouter))
			req := httptest.NewRequest(tt.method, tt.path+"?user_id=999", strings.NewReader(tt.body)).WithContext(ctx)
			req.Header.Set("Content-Type", tt.mediaType)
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
			if rec.Code != tt.status || calls > 1 || (calls == 1) != tt.call {
				t.Fatalf("status=%d calls=%d, want %d/%t; body=%s", rec.Code, calls, tt.status, tt.call, rec.Body.String())
			}
			if tt.message != "" && rec.Body.String() != fmt.Sprintf("{\"error\":%q}\n", tt.message) {
				t.Fatalf("unexpected error: %s", rec.Body.String())
			}
			if tt.status != http.StatusOK {
				return
			}
			var got dto.ConversationMessageResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.ID != 50 || got.ConversationID != 7 || got.SenderUserID != 42 || got.SenderUsername != "ivan" || got.Text != tt.wantText ||
				got.Kind != conversation.MessageKindSent || got.ClientMessageID != clientID || !got.CreatedAt.Equal(createdAt) ||
				(tt.edited && (got.EditedAt == nil || !got.EditedAt.Equal(editedAt))) || (!tt.edited && got.EditedAt != nil) ||
				strings.Contains(rec.Body.String(), "original_text_hash") || (strings.Contains(rec.Body.String(), "edited_at") != tt.edited) {
				t.Fatalf("unexpected edited message: %s", rec.Body.String())
			}
			if file == nil {
				if got.File != nil {
					t.Fatalf("unexpected message file: %+v", got.File)
				}
			} else if got.File == nil || got.File.ID != file.ID || got.File.Filename != file.Filename ||
				got.File.Size != file.Size || got.File.MimeType != file.MimeType || got.File.Metadata != file.Metadata {
				t.Fatalf("message file was not preserved: %s", rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("unexpected headers: %v", rec.Header())
			}
		})
	}
}
