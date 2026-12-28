//go:build integration

package integration_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/repository"

	"github.com/jackc/pgx/v5/pgconn"
)

func newTestMessageFile(t *testing.T, messageID int64) conversation.MessageFile {
	t.Helper()
	content := []byte("original image bytes")
	hash := sha256.Sum256(content)
	return conversation.MessageFile{
		ConversationMessageID: messageID,
		StorageKey:            newTestClientMessageID(t),
		Filename:              "Фото.jpg",
		Size:                  int64(len(content)),
		MimeType:              "image/jpeg",
		FileSHA256:            hash[:],
		Metadata:              conversation.FileMetadata{ImageWidth: 640, ImageHeight: 480},
	}
}

func TestConversationMessageFileInHistorySearchAndPreview(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	direct, err := repository.NewConversationDirectStore(db).Create(ctx, ids[0], ids[1], time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	store := repository.NewConversationMessageStore(db)
	messages := repository.NewConversationMessageRepository(db)
	conversations := repository.NewConversationRepository(db)
	plain, err := store.Create(ctx, direct.ID, ids[0], "Текст", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	file := newTestMessageFile(t, 0)
	clientID := newTestClientMessageID(t)
	created, err := store.Create(ctx, direct.ID, ids[0], "Подпись", clientID, &file)
	if err != nil {
		t.Fatal(err)
	}
	message := created.Message
	assertFile := func(got *conversation.Message) {
		t.Helper()
		if got == nil || got.ID != message.ID || !reflect.DeepEqual(got.File, message.File) {
			t.Fatalf("message or file = %+v, want %+v", got, message)
		}
	}
	for _, userID := range ids[:2] {
		page, err := messages.List(ctx, direct.ID, userID, nil)
		if err != nil || len(page.Messages) != 2 || page.Messages[1].ID != plain.Message.ID || page.Messages[1].File != nil {
			t.Fatalf("history = (%+v, %v)", page, err)
		}
		assertFile(&page.Messages[0])
		before := message.ID + 1
		previous, err := messages.List(ctx, direct.ID, userID, &before)
		if err != nil || len(previous.Messages) != 2 {
			t.Fatalf("history before cursor = (%+v, %v)", previous, err)
		}
		assertFile(&previous.Messages[0])
		older, err := messages.List(ctx, direct.ID, userID, &message.ID)
		if err != nil || len(older.Messages) != 1 || older.Messages[0].File != nil || older.Messages[0].ID != plain.Message.ID {
			t.Fatalf("older history = (%+v, %v)", older, err)
		}
		newer, err := messages.ListAfter(ctx, direct.ID, userID, plain.Message.ID)
		if err != nil || len(newer.Messages) != 1 {
			t.Fatalf("newer history = (%+v, %v)", newer, err)
		}
		assertFile(&newer.Messages[0])
		found, err := messages.Search(ctx, direct.ID, userID, "Подпись", nil)
		if err != nil || len(found.Messages) != 1 {
			t.Fatalf("search = (%+v, %v)", found, err)
		}
		assertFile(&found.Messages[0])
		items, err := listRepositoryConversations(ctx, conversations, userID)
		if err != nil || len(items) != 1 {
			t.Fatalf("conversations = (%+v, %v)", items, err)
		}
		assertFile(items[0].LastMessage)
	}
	got, err := messages.FindByClientMessageID(ctx, direct.ID, ids[0], clientID)
	if err != nil {
		t.Fatal(err)
	}
	assertFile(got)

	if _, err := store.Delete(ctx, direct.ID, ids[0], message.ID, conversation.MessageDeletionScopeSelf, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	assertHidden := func(userID int64) {
		t.Helper()
		page, err := messages.List(ctx, direct.ID, userID, nil)
		if err != nil || len(page.Messages) != 1 || page.Messages[0].ID != plain.Message.ID {
			t.Fatalf("history after deletion = (%+v, %v)", page, err)
		}
		found, err := messages.Search(ctx, direct.ID, userID, "Подпись", nil)
		if err != nil || len(found.Messages) != 0 {
			t.Fatalf("search after deletion = (%+v, %v)", found, err)
		}
		items, err := listRepositoryConversations(ctx, conversations, userID)
		if err != nil || len(items) != 1 || items[0].LastMessage == nil || items[0].LastMessage.ID != plain.Message.ID || items[0].LastMessage.File != nil {
			t.Fatalf("preview after deletion = (%+v, %v)", items, err)
		}
	}
	assertHidden(ids[0])
	items, err := listRepositoryConversations(ctx, conversations, ids[1])
	if err != nil || len(items) != 1 {
		t.Fatalf("peer conversations = (%+v, %v)", items, err)
	}
	assertFile(items[0].LastMessage)
	if _, err := store.Delete(ctx, direct.ID, ids[0], message.ID, conversation.MessageDeletionScopeAll, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	assertHidden(ids[1])
}

func TestConversationMessageFileRepository(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	messages := repository.NewConversationMessageRepository(db)
	var messageIDs [3]int64
	for i := range messageIDs {
		clientID := newTestClientMessageID(t)
		message := conversation.Message{
			ConversationID: personal.ID, SenderUserID: ids[0], Text: "Подпись", CreatedAt: now, ClientMessageID: &clientID,
		}
		if err := messages.Create(ctx, &message); err != nil {
			t.Fatal(err)
		}
		messageIDs[i] = message.ID
	}

	repo := repository.NewConversationMessageFileRepository(db)
	first := newTestMessageFile(t, messageIDs[0])
	if err := repo.Create(ctx, &first); err != nil || first.ID <= 0 {
		t.Fatalf("create file = (%+v, %v), want assigned ID", first, err)
	}
	second := newTestMessageFile(t, messageIDs[1])
	second.Filename = "Документ.pdf"
	second.MimeType = "application/pdf"
	second.Metadata = conversation.FileMetadata{}
	if err := repo.Create(ctx, &second); err != nil || second.ID <= 0 || second.ID == first.ID {
		t.Fatalf("create second file = (%+v, %v), want distinct ID", second, err)
	}

	for _, want := range []conversation.MessageFile{first, second} {
		got, err := repo.FindByMessageID(ctx, want.ConversationMessageID)
		if err != nil || got == nil || !reflect.DeepEqual(*got, want) {
			t.Fatalf("find file = (%+v, %v), want %+v", got, err, want)
		}
	}
	for _, messageID := range []int64{messageIDs[2], -1} {
		if got, err := repo.FindByMessageID(ctx, messageID); got != nil || err != nil {
			t.Fatalf("find absent file = (%+v, %v), want (nil, nil)", got, err)
		}
		if key, err := repo.DeleteByMessageID(ctx, messageID); key != nil || err != nil {
			t.Fatalf("delete absent file = (%v, %v), want (nil, nil)", key, err)
		}
	}

	for _, tt := range []struct {
		name       string
		messageID  int64
		storageKey string
		code       string
		constraint string
	}{
		{"unknown message", -1, newTestClientMessageID(t), "23503", "conversations_messages_files_conversation_message_id_fkey"},
		{"duplicate message", messageIDs[0], newTestClientMessageID(t), "23505", "conversations_messages_files_conversation_message_id_key"},
		{"duplicate storage key", messageIDs[2], first.StorageKey, "23505", "conversations_messages_files_storage_key_key"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			file := newTestMessageFile(t, tt.messageID)
			file.ID = 42
			file.StorageKey = tt.storageKey
			before := file
			err := repo.Create(ctx, &file)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tt.code || pgErr.ConstraintName != tt.constraint {
				t.Fatalf("create error = %v, want PostgreSQL code %s, constraint %s", err, tt.code, tt.constraint)
			}
			if !reflect.DeepEqual(file, before) {
				t.Fatal("failed creation must not change the file")
			}
		})
	}

	t.Run("canceled context", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		file := newTestMessageFile(t, messageIDs[2])
		if err := repo.Create(canceledCtx, &file); !errors.Is(err, context.Canceled) || file.ID != 0 {
			t.Fatalf("canceled creation = (%+v, %v)", file, err)
		}
		if got, err := repo.FindByMessageID(canceledCtx, messageIDs[0]); got != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled find = (%+v, %v)", got, err)
		}
		if key, err := repo.DeleteByMessageID(canceledCtx, messageIDs[0]); key != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled deletion = (%v, %v)", key, err)
		}
	})

	if _, err := db.ExecContext(ctx, `UPDATE conversations_messages_files
		SET metadata = '{"image_width":"unknown"}'::jsonb WHERE id = $1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.FindByMessageID(ctx, messageIDs[0]); got != nil || err == nil {
		t.Fatalf("find malformed metadata = (%+v, %v), want error", got, err)
	}

	key, err := repo.DeleteByMessageID(ctx, messageIDs[0])
	if err != nil || key == nil || *key != first.StorageKey {
		t.Fatalf("delete file = (%v, %v), want its storage key", key, err)
	}
	if key, err := repo.DeleteByMessageID(ctx, messageIDs[0]); key != nil || err != nil {
		t.Fatalf("repeated deletion = (%v, %v), want (nil, nil)", key, err)
	}
	if got, err := repo.FindByMessageID(ctx, messageIDs[0]); got != nil || err != nil {
		t.Fatalf("find deleted file = (%+v, %v), want (nil, nil)", got, err)
	}
	if got, err := repo.FindByMessageID(ctx, messageIDs[1]); err != nil || got == nil || !reflect.DeepEqual(*got, second) {
		t.Fatalf("deleting another file changed the second file: (%+v, %v)", got, err)
	}
	var text string
	if err := db.QueryRowContext(ctx, `SELECT text FROM conversations_messages WHERE id = $1`, messageIDs[0]).Scan(&text); err != nil || text != "Подпись" {
		t.Fatalf("deleting a file changed its message: (%q, %v)", text, err)
	}
}

func TestConversationMessageFileRepositoryTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db, ids := conversationTestDB(t, ctx)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	personal, err := repository.NewConversationPersonalStore(db).Create(ctx, ids[0], now)
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewConversationMessageFileRepository(db)
	for _, commit := range []bool{false, true} {
		name := "rollback"
		if commit {
			name = "commit"
		}
		t.Run(name, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			clientID := newTestClientMessageID(t)
			message := conversation.Message{
				ConversationID: personal.ID, SenderUserID: ids[0], CreatedAt: now, ClientMessageID: &clientID,
			}
			if err := repository.NewConversationMessageRepository(tx).Create(ctx, &message); err != nil {
				t.Fatal(err)
			}
			file := newTestMessageFile(t, message.ID)
			txRepo := repository.NewConversationMessageFileRepository(tx)
			if err := txRepo.Create(ctx, &file); err != nil {
				t.Fatal(err)
			}
			if got, err := txRepo.FindByMessageID(ctx, message.ID); err != nil || got == nil || !reflect.DeepEqual(*got, file) {
				t.Fatalf("find file inside transaction = (%+v, %v)", got, err)
			}
			if commit {
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				if got, err := repo.FindByMessageID(ctx, message.ID); err != nil || got == nil || !reflect.DeepEqual(*got, file) {
					t.Fatalf("find committed file = (%+v, %v)", got, err)
				}
				assertConversationMessage(t, ctx, db, message)
			} else {
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				if got, err := repo.FindByMessageID(ctx, message.ID); got != nil || err != nil {
					t.Fatalf("find rolled-back file = (%+v, %v), want (nil, nil)", got, err)
				}
				if got, err := repository.NewConversationMessageRepository(db).FindByClientMessageID(ctx, personal.ID, ids[0], clientID); got != nil || err != nil {
					t.Fatalf("find rolled-back message = (%+v, %v), want (nil, nil)", got, err)
				}
			}
		})
	}

	var messageID int64
	if err := db.QueryRowContext(ctx, `SELECT conversation_message_id FROM conversations_messages_files`).Scan(&messageID); err != nil {
		t.Fatal(err)
	}
	for _, commit := range []bool{false, true} {
		name := "delete rollback"
		if commit {
			name = "delete commit"
		}
		t.Run(name, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			txRepo := repository.NewConversationMessageFileRepository(tx)
			file, err := txRepo.FindByMessageID(ctx, messageID)
			if err != nil || file == nil {
				t.Fatalf("file before deletion = (%+v, %v)", file, err)
			}
			key, err := txRepo.DeleteByMessageID(ctx, messageID)
			if err != nil || key == nil || *key != file.StorageKey {
				t.Fatalf("delete inside transaction = (%v, %v)", key, err)
			}
			if got, err := txRepo.FindByMessageID(ctx, messageID); got != nil || err != nil {
				t.Fatalf("find deleted file inside transaction = (%+v, %v)", got, err)
			}
			if commit {
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				if got, err := repo.FindByMessageID(ctx, messageID); got != nil || err != nil {
					t.Fatalf("find committed deletion = (%+v, %v)", got, err)
				}
			} else {
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				if got, err := repo.FindByMessageID(ctx, messageID); err != nil || got == nil || !reflect.DeepEqual(*got, *file) {
					t.Fatalf("find rolled-back deletion = (%+v, %v), want original file", got, err)
				}
			}
		})
	}
}
