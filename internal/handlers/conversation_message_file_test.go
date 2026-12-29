package handlers_test

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"chat/internal/handlers"
	"chat/internal/model/conversation"
	"chat/internal/validation"
)

func multipartMessageRequest(t *testing.T, fields [][2]string, filenames []string, contents string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, filename := range filenames {
		part, err := writer.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/conversations/7/messages?text=forged", &body)
	req.SetPathValue("id", "7")
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: "chat_session", Value: "session-token"})
	return req
}

func TestConversationMessageHandlerCreateMultipart(t *testing.T) {
	const clientID = "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	const contents = "image bytes"
	for _, withCaption := range []bool{false, true} {
		fields := [][2]string{{"client_message_id", clientID}}
		caption := ""
		if withCaption {
			caption = " Фото\n"
			fields = append(fields, [2]string{"text", caption})
		}
		calls := 0
		messages := fakeConversationMessageService{createWithFile: func(_ context.Context, conversationID, userID int64, text, id string, upload *conversation.MessageFileUpload) (*conversation.Message, error) {
			calls++
			if conversationID != 7 || userID != 42 || text != caption || id != clientID || upload.Filename != "Фото.png" {
				t.Fatalf("unexpected upload: %+v, %q, %q", upload, text, id)
			}
			data, err := io.ReadAll(upload.File)
			if err != nil || string(data) != contents {
				t.Fatalf("file = %q, %v", data, err)
			}
			return &conversation.Message{ID: 9, Text: text, File: &conversation.MessageFile{ID: 2, Filename: upload.Filename, Size: int64(len(data)), MimeType: "image/png"}}, nil
		}}
		req := multipartMessageRequest(t, fields, []string{"Фото.png"}, contents)
		rec := httptest.NewRecorder()
		conversationMessageHandler(messages).ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated || calls != 1 || !strings.Contains(rec.Body.String(), `"file":{"id":2`) || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("response = %d, %s", rec.Code, rec.Body.String())
		}
	}
}

func TestConversationMessageHandlerRemovesMultipartTemporaryFile(t *testing.T) {
	var uploaded *os.File
	messages := fakeConversationMessageService{createWithFile: func(_ context.Context, _, _ int64, _, _ string, upload *conversation.MessageFileUpload) (*conversation.Message, error) {
		var ok bool
		uploaded, ok = upload.File.(*os.File)
		if !ok {
			t.Fatal("expected multipart file on disk")
		}
		return nil, conversation.ErrNotFound
	}}
	req := multipartMessageRequest(t, nil, []string{"a.png"}, strings.Repeat("a", 2<<20))
	rec := httptest.NewRecorder()
	h := handlers.NewConversationMessageHandler(messages, 2<<20)
	handlers.SessionMiddleware(conversationSessionAuthenticator{})(http.HandlerFunc(h.Create)).ServeHTTP(rec, req)
	assertConversationError(t, rec, http.StatusNotFound, conversation.ErrNotFound.Error())
	if uploaded == nil {
		t.Fatal("expected service call")
	}
	if _, err := uploaded.Stat(); err == nil {
		t.Fatal("multipart file is still open")
	}
	if _, err := os.Stat(uploaded.Name()); !os.IsNotExist(err) {
		t.Fatalf("multipart temporary file remains: %v", err)
	}
}

func TestConversationMessageHandlerRejectsInvalidMultipart(t *testing.T) {
	const clientID = "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	for _, tt := range []struct {
		name      string
		fields    [][2]string
		filenames []string
		contents  string
		status    int
		errorText string
	}{
		{"missing file", [][2]string{{"client_message_id", clientID}}, nil, "", 400, validation.ErrFileRequired.Error()},
		{"two files", nil, []string{"a.png", "b.png"}, "data", 400, "invalid request body"},
		{"forged sender", [][2]string{{"sender_user_id", "9"}}, []string{"a.png"}, "data", 400, "invalid request body"},
		{"duplicate text", [][2]string{{"text", "a"}, {"text", "b"}}, []string{"a.png"}, "data", 400, "invalid request body"},
		{"invalid UTF-8", [][2]string{{"text", "\xff"}}, []string{"a.png"}, "data", 400, "invalid request body"},
		{"oversized file", nil, []string{"a.png"}, strings.Repeat("a", 1025), 413, validation.ErrFileTooLarge.Error()},
		{"oversized body", nil, []string{"a.png"}, strings.Repeat("a", 2<<20), 413, "request body too large"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			conversationMessageHandler(nil).ServeHTTP(rec, multipartMessageRequest(t, tt.fields, tt.filenames, tt.contents))
			assertConversationError(t, rec, tt.status, tt.errorText)
		})
	}
}

func TestConversationMessageHandlerMultipartServiceErrors(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
	}{
		{validation.ErrInvalidFilename, 400}, {validation.ErrInvalidFileSize, 400},
		{validation.ErrInvalidImage, 400}, {validation.ErrInvalidImageDimensions, 400},
		{validation.ErrInvalidDOCX, 400},
		{validation.ErrUnsupportedMimeType, 415}, {validation.ErrUnsupportedFileExtension, 415},
		{validation.ErrFileTooLarge, 413}, {conversation.ErrClientMessageIDConflict, 409},
	} {
		messages := fakeConversationMessageService{createWithFile: func(context.Context, int64, int64, string, string, *conversation.MessageFileUpload) (*conversation.Message, error) {
			return nil, tt.err
		}}
		req := multipartMessageRequest(t, nil, []string{"a.png"}, "data")
		rec := httptest.NewRecorder()
		h := handlers.NewConversationMessageHandler(messages, 1024)
		handlers.SessionMiddleware(conversationSessionAuthenticator{})(http.HandlerFunc(h.Create)).ServeHTTP(rec, req)
		assertConversationError(t, rec, tt.status, tt.err.Error())
	}
}
