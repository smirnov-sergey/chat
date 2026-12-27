//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"
	"chat/internal/storage"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConversationMessageFileDeletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Now().UTC()
	group := createGroupWithMembers(t, ctx, db, "Группа", ids[0], ids[1:2], now)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], now)
	if err != nil {
		t.Fatal(err)
	}
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	logger := slog.New(slog.DiscardHandler)
	files, err := storage.NewFileStorage(directory, 1024, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close() })
	var subscriptions events.Subscriptions
	fileRepo := repository.NewConversationMessageFileRepository(db)
	messages := service.NewConversationMessageService(repository.NewConversationRepository(db), repository.NewConversationMessageRepository(db), fileRepo,
		repository.NewConversationMessageStore(db), &subscriptions, files, 1024, logger)
	data := testMessageUploadPNG(t)
	send := func(conversationID int64) *conversation.Message {
		t.Helper()
		message, err := messages.Create(ctx, conversationID, ids[0], "@anna, фото", newTestClientMessageID(t),
			&conversation.MessageFileUpload{Filename: "Фото.png", File: bytes.NewReader(data)})
		if err != nil || message == nil || message.File == nil {
			t.Fatalf("send = (%+v, %v)", message, err)
		}
		return message
	}
	assertPreserved := func(message *conversation.Message) {
		t.Helper()
		if got, err := fileRepo.FindByMessageID(ctx, message.ID); err != nil || !reflect.DeepEqual(got, message.File) {
			t.Fatalf("file metadata = (%+v, %v), want original metadata", got, err)
		}
		if got, err := os.ReadFile(filepath.Join(directory, message.File.StorageKey)); err != nil || !bytes.Equal(got, data) {
			t.Fatal("original physical file must remain")
		}
	}
	assertDeleted := func(message *conversation.Message) {
		t.Helper()
		if got, err := fileRepo.FindByMessageID(ctx, message.ID); err != nil || got != nil {
			t.Fatalf("deleted file metadata = (%+v, %v), want nil", got, err)
		}
		if _, err := os.Stat(filepath.Join(directory, message.File.StorageKey)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("physical file after deletion = %v, want not exist", err)
		}
		var text *string
		var deletedAt *time.Time
		var clientID string
		if err := db.QueryRowContext(ctx, `SELECT text, deleted_at, client_message_id::text FROM conversations_messages WHERE id = $1`, message.ID).
			Scan(&text, &deletedAt, &clientID); err != nil || text != nil || deletedAt == nil || clientID != *message.ClientMessageID {
			t.Fatalf("global deletion must clear the message and preserve its identity: %v", err)
		}
		if got, err := messages.GetFile(ctx, message.ConversationID, ids[0], message.ID, message.File.ID); got != nil || !errors.Is(err, conversation.ErrMessageFileNotFound) {
			t.Fatalf("get deleted file = (%+v, %v), want not found", got, err)
		}
	}

	untouched := send(group.ID)
	for _, tt := range []struct {
		name           string
		conversationID int64
		personal       bool
	}{
		{"group", group.ID, false},
		{"direct", direct.ID, false},
		{"personal", personal.ID, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			message := send(tt.conversationID)
			if err := messages.Delete(ctx, tt.conversationID, ids[1], message.ID, conversation.MessageDeletionScopeAll); !errors.Is(err, conversation.ErrNotFound) {
				t.Fatalf("delete by another user = %v, want not found", err)
			}
			assertPreserved(message)
			if tt.personal {
				if err := messages.Delete(ctx, tt.conversationID, ids[0], message.ID, conversation.MessageDeletionScopeSelf); !errors.Is(err, conversation.ErrInvalidMessageDeletionScope) {
					t.Fatalf("personal delete for self = %v, want invalid scope", err)
				}
				assertPreserved(message)
			} else {
				for range 2 {
					if err := messages.Delete(ctx, tt.conversationID, ids[0], message.ID, conversation.MessageDeletionScopeSelf); err != nil {
						t.Fatal(err)
					}
					assertPreserved(message)
				}
				if got, err := messages.GetFile(ctx, tt.conversationID, ids[1], message.ID, message.File.ID); err != nil || got == nil {
					t.Fatalf("peer download after self deletion = (%+v, %v)", got, err)
				} else {
					got.File.Close()
				}
			}
			for range 2 {
				if err := messages.Delete(ctx, tt.conversationID, ids[0], message.ID, conversation.MessageDeletionScopeAll); err != nil {
					t.Fatal(err)
				}
				assertDeleted(message)
				assertPreserved(untouched)
			}
			if tt.conversationID == group.ID {
				var tasks int
				if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).
					Scan(&tasks); err != nil || tasks != 0 {
					t.Fatalf("mention tasks after deletion = (%d, %v), want 0", tasks, err)
				}
			}
		})
	}

	missing := send(personal.ID)
	if err := files.Delete(missing.File.StorageKey); err != nil {
		t.Fatal(err)
	}
	if err := messages.Delete(ctx, personal.ID, ids[0], missing.ID, conversation.MessageDeletionScopeAll); err != nil {
		t.Fatalf("deleting a message whose file is missing = %v, want success", err)
	}
	assertDeleted(missing)
	assertPreserved(untouched)
}

func TestConversationMessageFileDeletionRollback(t *testing.T) {
	for _, tt := range []struct {
		name       string
		constraint string
	}{
		{"metadata deletion failure", ""},
		{"commit failure", "DEFERRABLE INITIALLY DEFERRED"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db, ids := conversationTestDB(t, ctx)
			group := createGroupWithMembers(t, ctx, db, "Группа", ids[0], ids[1:2], time.Now().UTC())
			directory := t.TempDir()
			logger := slog.New(slog.DiscardHandler)
			files, err := storage.NewFileStorage(directory, 1024, logger)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { files.Close() })
			var subscriptions events.Subscriptions
			fileRepo := repository.NewConversationMessageFileRepository(db)
			messageRepo := repository.NewConversationMessageRepository(db)
			messages := service.NewConversationMessageService(repository.NewConversationRepository(db), messageRepo, fileRepo,
				repository.NewConversationMessageStore(db), &subscriptions, files, 1024, logger)
			data := testMessageUploadPNG(t)
			clientID := newTestClientMessageID(t)
			message, err := messages.Create(ctx, group.ID, ids[0], "@anna", clientID, &conversation.MessageFileUpload{Filename: "image.png", File: bytes.NewReader(data)})
			if err != nil || message == nil || message.File == nil {
				t.Fatalf("send = (%+v, %v)", message, err)
			}
			if _, err := db.ExecContext(ctx, `CREATE TABLE file_deletion_blocker (
				file_id BIGINT NOT NULL CONSTRAINT reject_file_deletion REFERENCES conversations_messages_files(id) `+tt.constraint+`)`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, `INSERT INTO file_deletion_blocker (file_id) VALUES ($1)`, message.File.ID); err != nil {
				t.Fatal(err)
			}
			deletions, unsubscribe := subscriptions.SubscribeMessageDeletions(group.ID, ids[1], []byte("recipient-session"))
			defer unsubscribe()
			err = messages.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.ConstraintName != "reject_file_deletion" {
				t.Fatalf("delete = %v, want foreign key violation", err)
			}
			if stored, err := messageRepo.FindByClientMessageID(ctx, group.ID, ids[0], clientID); err != nil || stored == nil || stored.Text != message.Text {
				t.Fatalf("message after rollback = (%+v, %v), want original message", stored, err)
			}
			if stored, err := fileRepo.FindByMessageID(ctx, message.ID); err != nil || !reflect.DeepEqual(stored, message.File) {
				t.Fatalf("file metadata after rollback = (%+v, %v)", stored, err)
			}
			if got, err := os.ReadFile(filepath.Join(directory, message.File.StorageKey)); err != nil || !bytes.Equal(got, data) {
				t.Fatal("failed deletion must preserve the physical file")
			}
			var tasks int
			if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1`, message.ID).
				Scan(&tasks); err != nil || tasks != 1 || len(deletions) != 0 {
				t.Fatalf("rollback: tasks=%d, signals=%d, error=%v", tasks, len(deletions), err)
			}
			if _, err := db.ExecContext(ctx, `DROP TABLE file_deletion_blocker`); err != nil {
				t.Fatal(err)
			}
			if err := messages.Delete(ctx, group.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll); err != nil {
				t.Fatalf("retry after rollback = %v", err)
			}
			if got, err := fileRepo.FindByMessageID(ctx, message.ID); got != nil || err != nil {
				t.Fatalf("file after successful retry = (%+v, %v)", got, err)
			}
			if _, err := os.Stat(filepath.Join(directory, message.File.StorageKey)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("file after successful retry = %v, want not exist", err)
			}
		})
	}
}
