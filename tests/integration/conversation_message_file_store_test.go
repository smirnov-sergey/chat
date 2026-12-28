//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"
	"chat/internal/storage"

	"github.com/jackc/pgx/v5/pgconn"
)

func testMessageUploadPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 32, 16))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestConversationMessageStoreCreateWithFile(t *testing.T) {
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
	store := repository.NewConversationMessageStore(db)
	messages := service.NewConversationMessageService(repository.NewConversationRepository(db), repository.NewConversationMessageRepository(db), repository.NewConversationMessageFileRepository(db), store, &subscriptions, files, 1024, logger)
	data := testMessageUploadPNG(t)
	hash := sha256.Sum256(data)
	clientID := newTestClientMessageID(t)
	const caption = "@Anna, фото"
	message, err := messages.Create(ctx, group.ID, ids[0], caption, clientID, &conversation.MessageFileUpload{Filename: "Фото.png", File: bytes.NewReader(data)})
	if err != nil || message == nil || message.File == nil {
		t.Fatalf("send with file = (%+v, %v)", message, err)
	}
	if message.Text != caption || message.Kind != conversation.MessageKindSent || message.File.ConversationMessageID != message.ID ||
		message.File.ID <= 0 || message.File.Filename != "Фото.png" || message.File.Size != int64(len(data)) || message.File.MimeType != "image/png" ||
		!bytes.Equal(message.File.FileSHA256, hash[:]) || message.File.Metadata != (conversation.FileMetadata{ImageWidth: 32, ImageHeight: 16}) {
		t.Fatalf("unexpected message or file: %+v, %+v", message, message.File)
	}
	assertConversationMessage(t, ctx, db, *message)
	fileRepo := repository.NewConversationMessageFileRepository(db)
	if file, err := fileRepo.FindByMessageID(ctx, message.ID); err != nil || !reflect.DeepEqual(file, message.File) {
		t.Fatalf("stored metadata = (%+v, %v), want %+v", file, err, message.File)
	}
	if raw, err := os.ReadFile(filepath.Join(directory, message.File.StorageKey)); err != nil || !bytes.Equal(raw, data) {
		t.Fatal("original image bytes were not preserved")
	}
	var tasks int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1 AND recipient_user_id = $2`,
		message.ID, ids[1]).Scan(&tasks); err != nil || tasks != 1 {
		t.Fatalf("mention tasks = (%d, %v), want 1", tasks, err)
	}

	repeated, err := messages.Create(ctx, group.ID, ids[0], caption, clientID, &conversation.MessageFileUpload{Filename: "Фото.png", File: bytes.NewReader(data)})
	if err != nil || repeated == nil || repeated.ID != message.ID || !reflect.DeepEqual(repeated.File, message.File) {
		t.Fatalf("retry = (%+v, %v), want the existing message and file", repeated, err)
	}
	if got, err := messages.Create(ctx, group.ID, ids[0], caption, clientID, nil); got != nil || !errors.Is(err, conversation.ErrClientMessageIDConflict) {
		t.Fatalf("text-only retry of image message = (%+v, %v), want conflict", got, err)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 || entries[0].Name() != message.File.StorageKey {
		t.Fatalf("retry created or removed files: %v, %v", entries, err)
	}

	withoutCaption, err := messages.Create(ctx, group.ID, ids[0], "", newTestClientMessageID(t), &conversation.MessageFileUpload{Filename: "image.png", File: bytes.NewReader(data)})
	if err != nil || withoutCaption == nil || withoutCaption.File == nil || withoutCaption.Text != "" {
		t.Fatalf("send without caption = (%+v, %v)", withoutCaption, err)
	}
	assertConversationMessage(t, ctx, db, *withoutCaption)
	if withoutCaption.File.StorageKey == message.File.StorageKey {
		t.Fatal("distinct messages must have distinct files")
	}
	if denied, err := messages.Create(ctx, group.ID, ids[2], "", newTestClientMessageID(t), &conversation.MessageFileUpload{Filename: "image.png", File: bytes.NewReader(data)}); denied != nil || !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("non-member send = (%+v, %v), want not found", denied, err)
	}
	var messageCount, fileCount, taskCount int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM conversations_messages),
		(SELECT count(*) FROM conversations_messages_files), (SELECT count(*) FROM task_queue_user_mentions)`).
		Scan(&messageCount, &fileCount, &taskCount); err != nil || messageCount != 2 || fileCount != 2 || taskCount != 1 {
		t.Fatalf("messages/files/tasks = %d/%d/%d, error = %v, want 2/2/1", messageCount, fileCount, taskCount, err)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 2 {
		t.Fatalf("storage entries = %v, error = %v, want two files", entries, err)
	}
}

func TestConversationMessageStoreCreateWithFileRollsBack(t *testing.T) {
	for _, tt := range []struct {
		name         string
		setup        []string
		constraint   string
		commitFailed bool
	}{
		{"file insert failure", []string{`ALTER TABLE conversations_messages_files ADD CONSTRAINT reject_file CHECK (size < 0)`}, "reject_file", false},
		{"mention failure", []string{`ALTER TABLE task_queue_user_mentions ADD CONSTRAINT reject_mention_task CHECK (recipient_user_id < 0)`}, "reject_mention_task", false},
		{"deferred constraint failure", []string{
			`CREATE TABLE allowed_file_sizes (size BIGINT PRIMARY KEY)`,
			`ALTER TABLE conversations_messages_files ADD CONSTRAINT reject_file_on_commit FOREIGN KEY (size) REFERENCES allowed_file_sizes(size) DEFERRABLE INITIALLY DEFERRED`,
		}, "reject_file_on_commit", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			db, ids := conversationTestDB(t, ctx)
			group := createGroupWithMembers(t, ctx, db, "Группа", ids[0], ids[1:2], time.Now().UTC())
			for _, query := range tt.setup {
				if _, err := db.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			directory := t.TempDir()
			logger := slog.New(slog.DiscardHandler)
			files, err := storage.NewFileStorage(directory, 1024, logger)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { files.Close() })
			var subscriptions events.Subscriptions
			signal, unsubscribe := subscriptions.Subscribe(group.ID, ids[1], []byte("session"))
			defer unsubscribe()
			messages := service.NewConversationMessageService(repository.NewConversationRepository(db), repository.NewConversationMessageRepository(db), repository.NewConversationMessageFileRepository(db),
				repository.NewConversationMessageStore(db), &subscriptions, files, 1024, logger)
			data := testMessageUploadPNG(t)
			message, err := messages.Create(ctx, group.ID, ids[0], "@anna", newTestClientMessageID(t), &conversation.MessageFileUpload{Filename: "image.png", File: bytes.NewReader(data)})
			var pgErr *pgconn.PgError
			if message != nil || !errors.As(err, &pgErr) || pgErr.ConstraintName != tt.constraint || errors.Is(err, conversation.ErrMessageCommitUnknown) != tt.commitFailed {
				t.Fatalf("send = (%+v, %v), want %s violation, commit failed = %v", message, err, tt.constraint, tt.commitFailed)
			}
			var messageCount, fileCount, taskCount int
			if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM conversations_messages),
				(SELECT count(*) FROM conversations_messages_files), (SELECT count(*) FROM task_queue)`).
				Scan(&messageCount, &fileCount, &taskCount); err != nil || messageCount != 0 || fileCount != 0 || taskCount != 0 {
				t.Fatalf("rollback left messages/files/tasks = %d/%d/%d, error = %v", messageCount, fileCount, taskCount, err)
			}
			entries, err := os.ReadDir(directory)
			if err != nil {
				t.Fatal(err)
			}
			if tt.commitFailed {
				if len(entries) != 1 {
					t.Fatalf("commit failure must preserve one file, got %v", entries)
				}
				if got, err := os.ReadFile(filepath.Join(directory, entries[0].Name())); err != nil || !bytes.Equal(got, data) {
					t.Fatal("preserved file must contain the original bytes")
				}
			} else if len(entries) != 0 {
				t.Fatalf("failure before commit left files: %v", entries)
			}
			select {
			case <-signal:
				t.Fatal("rolled-back message produced a notification")
			default:
			}
		})
	}
}

func TestConversationMessageFileStorageFailure(t *testing.T) {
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
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	var subscriptions events.Subscriptions
	signal, unsubscribe := subscriptions.Subscribe(group.ID, ids[1], []byte("session"))
	defer unsubscribe()
	messages := service.NewConversationMessageService(repository.NewConversationRepository(db), repository.NewConversationMessageRepository(db), repository.NewConversationMessageFileRepository(db),
		repository.NewConversationMessageStore(db), &subscriptions, files, 1024, logger)
	message, err := messages.Create(ctx, group.ID, ids[0], "@anna, фото", newTestClientMessageID(t),
		&conversation.MessageFileUpload{Filename: "image.png", File: bytes.NewReader(testMessageUploadPNG(t))})
	if message != nil || err == nil || !strings.Contains(err.Error(), "save message file:") {
		t.Fatalf("upload with closed file storage = (%+v, %v)", message, err)
	}
	var messageCount, fileCount, taskCount int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM conversations_messages),
		(SELECT count(*) FROM conversations_messages_files), (SELECT count(*) FROM task_queue)`).Scan(&messageCount, &fileCount, &taskCount); err != nil || messageCount != 0 || fileCount != 0 || taskCount != 0 {
		t.Fatalf("storage failure left messages/files/tasks = %d/%d/%d, error = %v", messageCount, fileCount, taskCount, err)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
		t.Fatalf("storage failure left files: %v, %v", entries, err)
	}
	select {
	case <-signal:
		t.Fatal("storage failure produced a notification")
	default:
	}
}

func TestConversationMessageFileIdempotencyAndCaptionEdit(t *testing.T) {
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
	messages := service.NewConversationMessageService(repository.NewConversationRepository(db), repository.NewConversationMessageRepository(db), repository.NewConversationMessageFileRepository(db),
		repository.NewConversationMessageStore(db), &subscriptions, files, 1024, logger)
	data := testMessageUploadPNG(t)
	var otherImage bytes.Buffer
	if err := png.Encode(&otherImage, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	upload := func(filename string, content []byte) *conversation.MessageFileUpload {
		return &conversation.MessageFileUpload{Filename: filename, File: bytes.NewReader(content)}
	}
	const filename = "Фото.png"
	const caption = "@anna, фото"
	clientID := newTestClientMessageID(t)
	original, err := messages.Create(ctx, group.ID, ids[0], caption, clientID, upload(filename, data))
	if err != nil || original == nil || original.File == nil {
		t.Fatalf("send = (%+v, %v)", original, err)
	}
	fileRepo := repository.NewConversationMessageFileRepository(db)
	assertFile := func(message *conversation.Message, text string) {
		t.Helper()
		if message == nil || message.ID != original.ID || message.Text != text ||
			!message.CreatedAt.Equal(original.CreatedAt) || !reflect.DeepEqual(message.File, original.File) {
			t.Fatalf("message = %+v, want text %q and original file %+v", message, text, original.File)
		}
		if stored, err := fileRepo.FindByMessageID(ctx, original.ID); err != nil || !reflect.DeepEqual(stored, original.File) {
			t.Fatalf("stored file = (%+v, %v), want original metadata", stored, err)
		}
		if got, err := os.ReadFile(filepath.Join(directory, original.File.StorageKey)); err != nil || !bytes.Equal(got, data) {
			t.Fatal("original image changed")
		}
	}
	assertTasks := func(want int) {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM task_queue_user_mentions WHERE conversation_message_id = $1`, original.ID).Scan(&count); err != nil || count != want {
			t.Fatalf("mention tasks = (%d, %v), want %d", count, err, want)
		}
	}
	assertTasks(1)
	cleared, err := messages.Edit(ctx, group.ID, ids[0], original.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	assertFile(cleared, "")
	captionHash := sha256.Sum256([]byte(caption))
	if cleared.EditedAt == nil || !bytes.Equal(cleared.OriginalTextHash, captionHash[:]) {
		t.Fatal("first caption edit must store its original hash and timestamp")
	}
	assertTasks(0)
	unchanged, err := messages.Edit(ctx, group.ID, ids[0], original.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	assertFile(unchanged, "")
	if unchanged.EditedAt == nil || !unchanged.EditedAt.Equal(*cleared.EditedAt) {
		t.Fatal("repeated caption edit changed the timestamp")
	}
	repeated, err := messages.Create(ctx, group.ID, ids[0], caption, clientID, upload(filename, data))
	if err != nil {
		t.Fatal(err)
	}
	assertFile(repeated, "")
	assertTasks(0)
	for _, tt := range []struct {
		name string
		text string
		file *conversation.MessageFileUpload
	}{
		{"missing file", caption, nil},
		{"different name", caption, upload("another.png", data)},
		{"different content", caption, upload(filename, otherImage.Bytes())},
		{"current empty caption", "", upload(filename, data)},
		{"different caption", "Другой текст", upload(filename, data)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := messages.Create(ctx, group.ID, ids[0], tt.text, clientID, tt.file)
			if got != nil || !errors.Is(err, conversation.ErrClientMessageIDConflict) {
				t.Fatalf("retry = (%+v, %v), want conflict", got, err)
			}
		})
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 || entries[0].Name() != original.File.StorageKey {
		t.Fatalf("retry left unexpected files: %v, %v", entries, err)
	}
	restored, err := messages.Edit(ctx, group.ID, ids[0], original.ID, "@anna, новая подпись")
	if err != nil {
		t.Fatal(err)
	}
	assertFile(restored, "@anna, новая подпись")
	if !bytes.Equal(restored.OriginalTextHash, captionHash[:]) {
		t.Fatal("second edit must preserve the initial caption hash")
	}
	assertTasks(1)

	emptyID := newTestClientMessageID(t)
	empty, err := messages.Create(ctx, group.ID, ids[0], "", emptyID, upload(filename, data))
	if err != nil || empty == nil || empty.File == nil {
		t.Fatalf("image without caption = (%+v, %v)", empty, err)
	}
	edited, err := messages.Edit(ctx, group.ID, ids[0], empty.ID, "Новая подпись")
	emptyHash := sha256.Sum256(nil)
	if err != nil || edited == nil || !bytes.Equal(edited.OriginalTextHash, emptyHash[:]) || !reflect.DeepEqual(edited.File, empty.File) {
		t.Fatalf("add caption = (%+v, %v), want original empty hash and file", edited, err)
	}
	if got, err := messages.Create(ctx, group.ID, ids[0], "", emptyID, upload(filename, data)); err != nil || got == nil || got.ID != empty.ID || got.Text != edited.Text || !reflect.DeepEqual(got.File, empty.File) {
		t.Fatalf("retry with initial empty caption = (%+v, %v), want edited image message", got, err)
	}
	if got, err := messages.Create(ctx, group.ID, ids[0], edited.Text, emptyID, upload(filename, data)); got != nil || !errors.Is(err, conversation.ErrClientMessageIDConflict) {
		t.Fatalf("retry with new caption = (%+v, %v), want conflict", got, err)
	}

	textID := newTestClientMessageID(t)
	if _, err := messages.Create(ctx, group.ID, ids[0], "Текст", textID, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := messages.Create(ctx, group.ID, ids[0], "Текст", textID, upload(filename, data)); got != nil || !errors.Is(err, conversation.ErrClientMessageIDConflict) {
		t.Fatalf("retry text message with file = (%+v, %v), want conflict", got, err)
	}
	if entries, err := os.ReadDir(directory); err != nil || len(entries) != 2 {
		t.Fatalf("storage entries = %v, %v, want only two original files", entries, err)
	}
	for _, tt := range []struct {
		message  *conversation.Message
		clientID string
		caption  string
		scope    conversation.MessageDeletionScope
	}{
		{original, clientID, caption, conversation.MessageDeletionScopeSelf},
		{empty, emptyID, "", conversation.MessageDeletionScopeAll},
	} {
		if err := messages.Delete(ctx, group.ID, ids[0], tt.message.ID, tt.scope); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadDir(directory)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := messages.Create(ctx, group.ID, ids[0], tt.caption, tt.clientID, upload(filename, data)); got != nil || !errors.Is(err, conversation.ErrMessageDeleted) {
			t.Fatalf("retry after %s deletion = (%+v, %v), want deleted", tt.scope, got, err)
		}
		if after, err := os.ReadDir(directory); err != nil || len(after) != len(before) {
			t.Fatalf("deleted message retry changed storage: %v, %v", after, err)
		}
	}
}
