//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"chat/internal/dto"
	"chat/internal/model/conversation"
)

func testAppConcurrentMessageFileRetries(t *testing.T, ctx context.Context, db *sql.DB, client *http.Client, baseURL, directory string, conversationID int64, ownerCookie, alternateCookie *http.Cookie) {
	t.Helper()
	firstData := testMessageUploadPNG(t)
	var differentData bytes.Buffer
	if err := png.Encode(&differentData, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name        string
		secondData  []byte
		wantCreated int
	}{
		{"same file", firstData, 2},
		{"different file", differentData.Bytes(), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			assertAppMessageFilesCount(t, ctx, db, directory, 0)
			conversationURL := fmt.Sprintf("%s/conversations/%d", baseURL, conversationID)
			clientID := newTestClientMessageID(t)
			const filename = "Фото.png"
			const caption = "Параллельная отправка"
			data := [][]byte{firstData, tt.secondData}
			requests := []*http.Request{
				newAppMessageFileRequest(t, ctx, conversationURL, ownerCookie, clientID, caption, filename, data[0]),
				newAppMessageFileRequest(t, ctx, conversationURL, alternateCookie, clientID, caption, filename, data[1]),
			}

			// Hold the conversation lock until both requests have published their candidate files.
			lock, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Rollback()
			var lockedID int64
			if err := lock.QueryRowContext(ctx, `SELECT id FROM conversations WHERE id = $1 FOR NO KEY UPDATE`, conversationID).Scan(&lockedID); err != nil {
				t.Fatal(err)
			}
			type result struct {
				index, status int
				body          []byte
				err           error
			}
			start := make(chan struct{})
			done := make(chan result, len(requests))
			for i, req := range requests {
				go func(index int, request *http.Request) {
					<-start
					response, err := client.Do(request)
					if err != nil {
						done <- result{index: index, err: err}
						return
					}
					defer response.Body.Close()
					body, err := io.ReadAll(response.Body)
					done <- result{index: index, status: response.StatusCode, body: body, err: err}
				}(i, req)
			}
			close(start)
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			for {
				entries, err := os.ReadDir(directory)
				if err != nil {
					t.Fatal(err)
				}
				published := 0
				for _, entry := range entries {
					if !strings.HasPrefix(entry.Name(), ".tmp-") {
						published++
					}
				}
				if published == len(requests) {
					break
				}
				select {
				case got := <-done:
					t.Fatalf("upload finished before the conversation lock was released: %+v", got)
				case <-ctx.Done():
					t.Fatal("both candidate files were not published")
				case <-ticker.C:
				}
			}
			if err := lock.Commit(); err != nil {
				t.Fatal(err)
			}

			var stored dto.ConversationMessageResponse
			var storedData []byte
			created, conflicts := 0, 0
			for range requests {
				var got result
				select {
				case got = <-done:
				case <-ctx.Done():
					t.Fatal("concurrent uploads did not finish")
				}
				if got.err != nil {
					t.Fatal(got.err)
				}
				switch got.status {
				case http.StatusCreated:
					created++
					var message dto.ConversationMessageResponse
					if err := json.Unmarshal(got.body, &message); err != nil || message.ID <= 0 || message.File == nil || message.File.ID <= 0 ||
						message.ConversationID != conversationID || message.ClientMessageID != clientID || message.Text != caption || message.File.Filename != filename {
						t.Fatalf("unexpected upload response = (%s, %v)", got.body, err)
					}
					if stored.ID == 0 {
						stored = message
						storedData = data[got.index]
					} else if message.ID != stored.ID || !message.CreatedAt.Equal(stored.CreatedAt) || !reflect.DeepEqual(message.File, stored.File) {
						t.Fatalf("retry returned a different message or file: %+v, %+v", stored, message)
					}
				case http.StatusConflict:
					conflicts++
					var response dto.ErrorResponse
					if err := json.Unmarshal(got.body, &response); err != nil || response.Error != conversation.ErrClientMessageIDConflict.Error() {
						t.Fatalf("unexpected conflict response: %s (%v)", got.body, err)
					}
				default:
					t.Fatalf("unexpected status %d: %s", got.status, got.body)
				}
			}
			if created != tt.wantCreated || conflicts != len(requests)-tt.wantCreated {
				t.Fatalf("concurrent results: created=%d, conflicts=%d", created, conflicts)
			}
			var count int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM conversations_messages WHERE conversation_id = $1 AND sender_user_id = $2 AND client_message_id = $3`,
				conversationID, stored.SenderUserID, clientID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("concurrent attempts created %d messages, %v", count, err)
			}
			assertAppMessageFilesCount(t, ctx, db, directory, 1)
			assertAppMessageFileStored(t, ctx, db, directory, stored, storedData)
			fileURL := fmt.Sprintf("%s/messages/%d/files/%d", conversationURL, stored.ID, stored.File.ID)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(alternateCookie)
			_, body := doAppRequest(t, client, req, http.StatusOK)
			if !bytes.Equal(body, storedData) {
				t.Fatal("download does not contain the winning upload")
			}
			req, err = http.NewRequestWithContext(ctx, http.MethodDelete, fmt.Sprintf("%s/messages/%d?scope=all", conversationURL, stored.ID), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(ownerCookie)
			doAppRequest(t, client, req, http.StatusNoContent)
			assertAppMessageFilesCount(t, ctx, db, directory, 0)
		})
	}
}
