//go:build integration

package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/validation"
)

func newAppMessageFileRequest(t *testing.T, ctx context.Context, conversationURL string, cookie *http.Cookie, clientID, caption, filename string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("client_message_id", clientID); err != nil {
		t.Fatal(err)
	}
	if caption != "" {
		if err := writer.WriteField("text", caption); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, conversationURL+"/messages", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return req
}

func assertAppMessageFileStored(t *testing.T, ctx context.Context, db *sql.DB, directory string, message dto.ConversationMessageResponse, data []byte) string {
	t.Helper()
	file, err := repository.NewConversationMessageFileRepository(db).FindByMessageID(ctx, message.ID)
	if err != nil || file == nil || message.File == nil {
		t.Fatalf("file metadata = (%+v, %v)", file, err)
	}
	hash := sha256.Sum256(data)
	if file.ID != message.File.ID || file.ConversationMessageID != message.ID || file.Filename != message.File.Filename ||
		file.Size != int64(len(data)) || file.MimeType != message.File.MimeType || file.Metadata != message.File.Metadata || !bytes.Equal(file.FileSHA256, hash[:]) {
		t.Fatalf("stored file = %+v, response = %+v", file, message.File)
	}
	storedPath := filepath.Join(directory, file.StorageKey)
	if got, err := os.ReadFile(storedPath); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("stored file differs from uploaded bytes: %v", err)
	}
	return storedPath
}

func testMessageUploadPDF() []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] /Resources << >> >>",
	}
	var data bytes.Buffer
	data.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = data.Len()
		fmt.Fprintf(&data, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xrefOffset := data.Len()
	fmt.Fprintf(&data, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&data, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&data, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return data.Bytes()
}

const docxMimeType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

func testMessageUploadZIP(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		part, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, entries[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func testMessageUploadWordDocument(t *testing.T, contentType, text string) []byte {
	t.Helper()
	return testMessageUploadZIP(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="` + contentType + `"/></Types>`,
		"_rels/.rels":         `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`,
	})
}

func testAppConversationMessageFiles(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL, directory string, ownerCookie, alternateCookie, memberCookie *http.Cookie) {
	t.Helper()
	client = &http.Client{Transport: client.Transport, Timeout: 10 * time.Second}
	request := func(method, path, body string, cookie *http.Cookie, status int) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		return doAppRequest(t, client, req, status)
	}
	createConversation := func(kind, body string, status int) int64 {
		t.Helper()
		_, data := request(http.MethodPost, "/conversations/"+kind, body, ownerCookie, status)
		var result dto.ConversationResponse
		if err := json.Unmarshal(data, &result); err != nil || result.ID <= 0 {
			t.Fatalf("conversation = (%s, %v)", data, err)
		}
		return result.ID
	}
	directID := createConversation("direct", `{"recipient_username":"anna"}`, 200)
	personalID := createConversation("personal", "", 200)
	groupID := createConversation("group", `{"name":"Изображения","usernames":["anna"]}`, 201)
	pdfGroupID := createConversation("group", `{"name":"Документы","usernames":["anna"]}`, 201)
	docxGroupID := createConversation("group", `{"name":"Документы Word","usernames":["anna"]}`, 201)
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 32, 16)), nil); err != nil {
		t.Fatal(err)
	}
	pngData := testMessageUploadPNG(t)
	pdfData := testMessageUploadPDF()
	docxData := testMessageUploadWordDocument(t, docxMimeType+".main+xml", "Original document")
	differentDOCXData := testMessageUploadWordDocument(t, docxMimeType+".main+xml", "Different document")
	differentPDFData := append(bytes.Clone(pdfData), '\n')
	imageMetadata := conversation.FileMetadata{ImageWidth: 32, ImageHeight: 16}
	for _, tt := range []struct {
		id                                       int64
		kind                                     conversation.Type
		filename, mimeType, disposition, caption string
		data, differentData                      []byte
		metadata                                 conversation.FileMetadata
	}{
		{directID, conversation.TypeDirect, "Фото диалога.png", "image/png", "inline", "фотодиалога", pngData, nil, imageMetadata},
		{groupID, conversation.TypeGroup, "Фото группы.png", "image/png", "inline", "фотогруппы", pngData, nil, imageMetadata},
		{personalID, conversation.TypePersonal, "Фото.jpg", "image/jpeg", "inline", "", jpegData.Bytes(), nil, imageMetadata},
		{directID, conversation.TypeDirect, "Отчёт диалога.pdf", "application/pdf", "attachment", "документдиалога", pdfData, differentPDFData, conversation.FileMetadata{}},
		{pdfGroupID, conversation.TypeGroup, "Отчёт группы.pdf", "application/pdf", "attachment", "документгруппы", pdfData, differentPDFData, conversation.FileMetadata{}},
		{personalID, conversation.TypePersonal, "Отчёт.pdf", "application/pdf", "attachment", "", pdfData, nil, conversation.FileMetadata{}},
		{directID, conversation.TypeDirect, "Договор.docx", docxMimeType, "attachment", "договордиалога", docxData, differentDOCXData, conversation.FileMetadata{}},
		{docxGroupID, conversation.TypeGroup, "Договор группы.docx", docxMimeType, "attachment", "договоргруппы", docxData, differentDOCXData, conversation.FileMetadata{}},
		{personalID, conversation.TypePersonal, "Договор.docx", docxMimeType, "attachment", "", docxData, nil, conversation.FileMetadata{}},
	} {
		path := fmt.Sprintf("/conversations/%d", tt.id)
		messagesPath := path + "/messages"
		anchor := sendAppConversationMessage(t, ctx, client, baseURL+path, ownerCookie, "Текст без файла")
		if anchor.File != nil {
			t.Fatal("text message unexpectedly contains file metadata")
		}
		clientID := newTestClientMessageID(t)
		upload := func(cookie *http.Cookie, caption, filename string, data []byte, status int) dto.ConversationMessageResponse {
			t.Helper()
			req := newAppMessageFileRequest(t, ctx, baseURL+path, cookie, clientID, caption, filename, data)
			response, body := doAppRequest(t, client, req, status)
			if response.Header.Get("Content-Type") != "application/json" || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" {
				t.Fatal("upload must return JSON without caching or a new cookie")
			}
			var result dto.ConversationMessageResponse
			if status == http.StatusCreated {
				if err := json.Unmarshal(body, &result); err != nil || result.File == nil {
					t.Fatalf("upload response = (%s, %v)", body, err)
				}
				if bytes.Contains(body, []byte(`"storage_key"`)) || bytes.Contains(body, []byte(`"file_sha256"`)) {
					t.Fatal("upload response exposes internal file data")
				}
			}
			return result
		}
		if tt.kind == conversation.TypeGroup {
			upload(memberCookie, tt.caption, tt.filename, tt.data, 404)
			request(http.MethodPatch, fmt.Sprintf("/conversations/invitations/%d", tt.id), `{"status":"accepted"}`, memberCookie, 204)
		}
		var messageStream, listStream io.ReadCloser
		if tt.id == directID {
			messageStream = openConversationEventStream(t, ctx, client, baseURL+path+"/events", memberCookie)
			listStream = openConversationEventStream(t, ctx, client, baseURL+"/conversations/events", memberCookie)
		}
		message := upload(ownerCookie, tt.caption, tt.filename, tt.data, 201)
		if messageStream != nil {
			assertEventFrame(t, messageStream, messagesChangedFrame)
			assertEventFrame(t, listStream, conversationsChangedFrame)
			messageStream.Close()
			listStream.Close()
		}
		wantFile := dto.ConversationMessageFileResponse{ID: message.File.ID, Filename: tt.filename, Size: int64(len(tt.data)), MimeType: tt.mimeType,
			Metadata: tt.metadata}
		if message.ID <= anchor.ID || message.ConversationID != tt.id || message.SenderUserID != anchor.SenderUserID || message.Kind != conversation.MessageKindSent ||
			message.ClientMessageID != clientID || message.Text != tt.caption || message.File.ID <= 0 || *message.File != wantFile {
			t.Fatalf("unexpected uploaded message: %+v, file=%+v", message, message.File)
		}
		storedPath := assertAppMessageFileStored(t, ctx, db, directory, message, tt.data)
		repeated := upload(alternateCookie, tt.caption, tt.filename, tt.data, 201)
		if repeated.ID != message.ID || repeated.Text != message.Text || !reflect.DeepEqual(repeated.File, message.File) {
			t.Fatalf("retry of uploaded message = %+v, want %+v", repeated, message)
		}
		assertAppMessageFilesCount(t, ctx, db, directory, 1)
		messagePath := fmt.Sprintf("%s/%d", messagesPath, message.ID)
		filePath := fmt.Sprintf("%s/files/%d", messagePath, message.File.ID)

		_, inaccessible := request(http.MethodGet, fmt.Sprintf("%s/%d/files/%d", messagesPath, anchor.ID, message.File.ID), "", ownerCookie, 404)
		for _, wrongPath := range []string{
			fmt.Sprintf("%s/files/%d", messagePath, message.File.ID+1000000),
			fmt.Sprintf("/conversations/9223372036854775807/messages/%d/files/%d", message.ID, message.File.ID),
		} {
			_, body := request(http.MethodGet, wrongPath, "", ownerCookie, 404)
			if !bytes.Equal(body, inaccessible) {
				t.Fatal("inaccessible file responses must be identical")
			}
		}
		request(http.MethodGet, filePath, "", nil, 401)
		if tt.kind == conversation.TypePersonal {
			_, body := request(http.MethodGet, filePath, "", memberCookie, 404)
			if !bytes.Equal(body, inaccessible) {
				t.Fatal("a nonmember must receive the same not-found response")
			}
			upload(memberCookie, tt.caption, tt.filename, tt.data, 404)
		}
		readFile := func(cookie *http.Cookie) {
			t.Helper()
			response, data := request(http.MethodGet, filePath, "", cookie, 200)
			disposition, params, err := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
			if err != nil || disposition != tt.disposition || params["filename"] != tt.filename || response.Header.Get("Content-Type") != tt.mimeType ||
				response.Header.Get("Accept-Ranges") != "bytes" || response.Header.Get("X-Content-Type-Options") != "nosniff" ||
				response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Set-Cookie") != "" || response.ContentLength != int64(len(tt.data)) || !bytes.Equal(data, tt.data) {
				t.Fatalf("unexpected file download: %v, %v", response.Header, err)
			}
		}
		readFile(ownerCookie)
		response, body := request(http.MethodHead, filePath, "", alternateCookie, 200)
		if len(body) != 0 || response.ContentLength != int64(len(tt.data)) || response.Header.Get("Content-Type") != tt.mimeType {
			t.Fatalf("HEAD = %v, %d bytes", response.Header, len(body))
		}
		rangeReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+filePath, nil)
		if err != nil {
			t.Fatal(err)
		}
		rangeReq.AddCookie(ownerCookie)
		rangeReq.Header.Set("Range", "bytes=0-7")
		response, body = doAppRequest(t, client, rangeReq, 206)
		if response.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-7/%d", len(tt.data)) || !bytes.Equal(body, tt.data[:8]) {
			t.Fatal("Range must return the original requested bytes")
		}
		if tt.kind != conversation.TypePersonal {
			readFile(memberCookie)
		}
		if tt.id == directID {
			rangeReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+filePath, nil)
			if err != nil {
				t.Fatal(err)
			}
			rangeReq.AddCookie(ownerCookie)
			rangeReq.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(tt.data)))
			response, _ := doAppRequest(t, client, rangeReq, 416)
			if response.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", len(tt.data)) {
				t.Fatal("unsatisfied Range must include the complete file size")
			}
		}

		assertVisible := func(cookie *http.Cookie, want dto.ConversationMessageResponse) {
			t.Helper()
			for _, query := range []string{"", fmt.Sprintf("?after_id=%d", anchor.ID), fmt.Sprintf("?before_id=%d", message.ID+1)} {
				_, data := request(http.MethodGet, messagesPath+query, "", cookie, 200)
				var page dto.ConversationMessagePageResponse
				if err := json.Unmarshal(data, &page); err != nil {
					t.Fatal(err)
				}
				index := slices.IndexFunc(page.Messages, func(item dto.ConversationMessageResponse) bool { return item.ID == message.ID })
				if index < 0 || page.Messages[index].Text != want.Text || !reflect.DeepEqual(page.Messages[index].File, want.File) || !reflect.DeepEqual(page.Messages[index].EditedAt, want.EditedAt) {
					t.Fatalf("history %q does not contain expected message: %s", query, data)
				}
			}
			items := readAppConversationList(t, ctx, client, baseURL, cookie)
			index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == tt.id })
			if index < 0 || items[index].LastMessage == nil || items[index].LastMessage.ID != message.ID || !reflect.DeepEqual(items[index].LastMessage.File, want.File) || items[index].LastMessage.Text != want.Text {
				t.Fatalf("preview does not contain expected file: %+v", items)
			}
		}
		assertVisible(ownerCookie, message)
		if tt.kind != conversation.TypePersonal {
			assertVisible(memberCookie, message)
		}
		search := func(cookie *http.Cookie, term string, visible bool) {
			t.Helper()
			_, data := request(http.MethodGet, messagesPath+"/search?q="+url.QueryEscape(term), "", cookie, 200)
			var page dto.ConversationMessagePageResponse
			if err := json.Unmarshal(data, &page); err != nil {
				t.Fatal(err)
			}
			index := slices.IndexFunc(page.Messages, func(item dto.ConversationMessageResponse) bool { return item.ID == message.ID })
			if (index >= 0) != visible || (index >= 0 && !reflect.DeepEqual(page.Messages[index].File, message.File)) {
				t.Fatalf("search %q = %s, visible=%t", term, data, visible)
			}
		}
		if tt.caption != "" {
			search(memberCookie, tt.caption, true)
		}
		search(ownerCookie, tt.filename, false)
		currentMessage := message
		if tt.caption != "" {
			_, body = request(http.MethodPatch, messagePath, `{"text":""}`, alternateCookie, 200)
			var edited dto.ConversationMessageResponse
			if err := json.Unmarshal(body, &edited); err != nil || edited.Text != "" || edited.ID != message.ID || edited.EditedAt == nil ||
				!edited.CreatedAt.Equal(message.CreatedAt) || !reflect.DeepEqual(edited.File, message.File) {
				t.Fatalf("caption edit = (%s, %v)", body, err)
			}
			assertVisible(memberCookie, edited)
			currentMessage = edited
			search(memberCookie, tt.caption, false)
			repeated := upload(alternateCookie, tt.caption, tt.filename, tt.data, 201)
			if !reflect.DeepEqual(repeated.File, message.File) || repeated.ID != message.ID || repeated.Text != "" || !reflect.DeepEqual(repeated.EditedAt, edited.EditedAt) {
				t.Fatalf("retry after caption edit = %+v", repeated)
			}
			upload(ownerCookie, tt.caption, "другое"+filepath.Ext(tt.filename), tt.data, 409)
			if tt.differentData != nil {
				upload(ownerCookie, tt.caption, tt.filename, tt.differentData, 409)
			}
			assertAppMessageFileStored(t, ctx, db, directory, message, tt.data)
			assertAppMessageFilesCount(t, ctx, db, directory, 1)
		}
		assertHidden := func(cookie *http.Cookie) {
			t.Helper()
			_, data := request(http.MethodGet, messagesPath, "", cookie, 200)
			var page dto.ConversationMessagePageResponse
			if err := json.Unmarshal(data, &page); err != nil || slices.ContainsFunc(page.Messages, func(item dto.ConversationMessageResponse) bool { return item.ID == message.ID }) {
				t.Fatalf("deleted file message appears in history: %s (%v)", data, err)
			}
			items := readAppConversationList(t, ctx, client, baseURL, cookie)
			index := slices.IndexFunc(items, func(item dto.ConversationListItemResponse) bool { return item.ID == tt.id })
			if index < 0 || items[index].LastMessage == nil || items[index].LastMessage.ID == message.ID || items[index].LastMessage.File != nil {
				t.Fatal("deleted file message appears in conversation preview")
			}
		}

		if tt.kind == conversation.TypePersonal {
			request(http.MethodDelete, messagePath+"?scope=self", "", ownerCookie, 400)
			if err := os.Remove(storedPath); err != nil {
				t.Fatal(err)
			}
			_, body := request(http.MethodGet, filePath, "", ownerCookie, 404)
			if !bytes.Equal(body, inaccessible) {
				t.Fatal("missing physical file must return the same not-found response")
			}
		} else {
			request(http.MethodDelete, messagePath+"?scope=self", "", ownerCookie, 204)
			request(http.MethodGet, filePath, "", ownerCookie, 404)
			request(http.MethodHead, filePath, "", alternateCookie, 404)
			assertHidden(ownerCookie)
			assertHidden(alternateCookie)
			readFile(memberCookie)
			assertAppMessageFileStored(t, ctx, db, directory, message, tt.data)
			assertVisible(memberCookie, currentMessage)
			if tt.kind == conversation.TypeGroup {
				_, body := request(http.MethodGet, "/users/me", "", memberCookie, 200)
				var member dto.UserResponse
				if err := json.Unmarshal(body, &member); err != nil || member.ID <= 0 {
					t.Fatalf("member profile = (%s, %v)", body, err)
				}
				request(http.MethodDelete, fmt.Sprintf("%s/members/%d", path, member.ID), "", ownerCookie, 204)
				_, body = request(http.MethodGet, filePath, "", memberCookie, 404)
				if !bytes.Equal(body, inaccessible) {
					t.Fatal("removed member must receive the same not-found response")
				}
			}
		}
		request(http.MethodDelete, messagePath+"?scope=all", "", ownerCookie, 204)
		for _, cookie := range []*http.Cookie{ownerCookie, memberCookie} {
			request(http.MethodGet, filePath, "", cookie, 404)
		}
		assertHidden(ownerCookie)
		if tt.kind == conversation.TypeDirect {
			assertHidden(memberCookie)
		}
		if file, err := repository.NewConversationMessageFileRepository(db).FindByMessageID(ctx, message.ID); err != nil || file != nil {
			t.Fatalf("metadata after global deletion = (%+v, %v)", file, err)
		}
		if _, err := os.Stat(storedPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("physical file after deletion = %v", err)
		}
		upload(ownerCookie, tt.caption, tt.filename, tt.data, 410)
	}

	testAppRejectedMessageFiles(t, ctx, db, client, baseURL, directory, directID, ownerCookie)
	testAppConcurrentMessageFileRetries(t, ctx, db, client, baseURL, directory, directID, ownerCookie, alternateCookie)
}

func testAppRejectedMessageFiles(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL, directory string, conversationID int64, ownerCookie *http.Cookie) {
	t.Helper()
	var initialCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_messages`).Scan(&initialCount); err != nil {
		t.Fatal(err)
	}
	data := testMessageUploadPNG(t)
	pdfData := testMessageUploadPDF()
	docxData := testMessageUploadWordDocument(t, docxMimeType+".main+xml", "Original document")
	docmData := testMessageUploadWordDocument(t, "application/vnd.ms-word.document.macroEnabled.main+xml", "Macro-enabled document")
	zipData := testMessageUploadZIP(t, map[string]string{"note.txt": "Ordinary archive"})
	invalidDOCX := testMessageUploadZIP(t, map[string]string{
		"[Content_Types].xml": "<Types>",
		"_rels/.rels":         "<Relationships/>",
		"word/document.xml":   "<document/>",
	})
	for _, tt := range []struct {
		filename, caption string
		data              []byte
		cookie            *http.Cookie
		crossOrigin       bool
		status            int
		message           string
	}{
		{"photo.png", "", data, nil, false, 401, "invalid or expired session"},
		{"photo.png", "", data, ownerCookie, true, 403, "cross-origin request blocked"},
		{"../photo.png", "", data, ownerCookie, false, 400, validation.ErrInvalidFilename.Error()},
		{"photo.png", "", nil, ownerCookie, false, 400, validation.ErrInvalidFileSize.Error()},
		{"photo.png", "", data[:16], ownerCookie, false, 400, validation.ErrInvalidImage.Error()},
		{"photo.jpg", "", data, ownerCookie, false, 415, validation.ErrUnsupportedFileExtension.Error()},
		{"photo.png", "", []byte("not an image"), ownerCookie, false, 415, validation.ErrUnsupportedMimeType.Error()},
		{"document.pdf", "", []byte("not a PDF"), ownerCookie, false, 415, validation.ErrUnsupportedMimeType.Error()},
		{"document.pdf", "", data, ownerCookie, false, 415, validation.ErrUnsupportedFileExtension.Error()},
		{"document.png", "", pdfData, ownerCookie, false, 415, validation.ErrUnsupportedFileExtension.Error()},
		{"document.pdf", "", nil, ownerCookie, false, 400, validation.ErrInvalidFileSize.Error()},
		{"document.docx", "", zipData, ownerCookie, false, 415, validation.ErrUnsupportedMimeType.Error()},
		{"document.docx", "", docmData, ownerCookie, false, 415, validation.ErrUnsupportedMimeType.Error()},
		{"document.docx", "", invalidDOCX, ownerCookie, false, 400, validation.ErrInvalidDOCX.Error()},
		{"document.docx", "", pdfData, ownerCookie, false, 415, validation.ErrUnsupportedFileExtension.Error()},
		{"document.pdf", "", docxData, ownerCookie, false, 415, validation.ErrUnsupportedFileExtension.Error()},
		{"document.docx", "", nil, ownerCookie, false, 400, validation.ErrInvalidFileSize.Error()},
		{"photo.png", " \t", data, ownerCookie, false, 400, validation.ErrInvalidConversationMessageText.Error()},
		{"photo.png", "", make([]byte, 10*1024*1024+1), ownerCookie, false, 413, validation.ErrFileTooLarge.Error()},
	} {
		req := newAppMessageFileRequest(t, ctx, fmt.Sprintf("%s/conversations/%d", baseURL, conversationID), tt.cookie, newTestClientMessageID(t), tt.caption, tt.filename, tt.data)
		if tt.crossOrigin {
			req.Header.Set("Origin", "https://other.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		_, body := doAppRequest(t, client, req, tt.status)
		var response dto.ErrorResponse
		if err := json.Unmarshal(body, &response); err != nil || response.Error != tt.message {
			t.Fatalf("upload %q = (%s, %v), want %q", tt.filename, body, err, tt.message)
		}
	}
	var finalCount int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_messages`).Scan(&finalCount); err != nil || finalCount != initialCount {
		t.Fatalf("rejected uploads changed message count: %d -> %d, %v", initialCount, finalCount, err)
	}
	assertAppMessageFilesCount(t, ctx, db, directory, 0)
}

func assertAppMessageFilesCount(t *testing.T, ctx context.Context, db *sql.DB, directory string, want int) {
	t.Helper()
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_messages_files`).Scan(&count); err != nil || count != want {
		t.Fatalf("database file count = %d, %v, want %d", count, err, want)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != want {
		t.Fatalf("physical file count = %d, %v, want %d", len(entries), err, want)
	}
}
