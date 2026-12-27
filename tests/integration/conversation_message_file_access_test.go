//go:build integration

package integration_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"
	"chat/internal/storage"
)

func TestConversationMessageFileAccess(t *testing.T) {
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
	logger := slog.New(slog.DiscardHandler)
	files, err := storage.NewFileStorage(t.TempDir(), 1024, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close() })
	var subscriptions events.Subscriptions
	messageRepo := repository.NewConversationMessageRepository(db)
	fileRepo := repository.NewConversationMessageFileRepository(db)
	messages := service.NewConversationMessageService(repository.NewConversationRepository(db), messageRepo, fileRepo,
		repository.NewConversationMessageStore(db), &subscriptions, files, 1024, logger)
	data := testMessageUploadPNG(t)
	send := func(conversationID int64) *conversation.Message {
		t.Helper()
		message, err := messages.Create(ctx, conversationID, ids[0], "", newTestClientMessageID(t),
			&conversation.MessageFileUpload{Filename: "Фото.png", File: bytes.NewReader(data)})
		if err != nil || message == nil || message.File == nil {
			t.Fatalf("send image = (%+v, %v)", message, err)
		}
		return message
	}
	groupMessage := send(group.ID)
	otherGroupMessage := send(group.ID)
	directMessage := send(direct.ID)
	personalMessage := send(personal.ID)
	textMessage, err := messages.Create(ctx, group.ID, ids[0], "Текст", newTestClientMessageID(t), nil)
	if err != nil {
		t.Fatal(err)
	}

	assertAllowed := func(message *conversation.Message, userID int64) {
		t.Helper()
		got, err := messages.GetFile(ctx, message.ConversationID, userID, message.ID, message.File.ID)
		if err != nil || got == nil {
			t.Fatalf("get file for member %d = (%+v, %v)", userID, got, err)
		}
		defer got.File.Close()
		if !reflect.DeepEqual(got.MessageFile, message.File) {
			t.Fatalf("download metadata = %+v, want %+v", got.MessageFile, message.File)
		}
		if _, err := got.File.Seek(1, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if actual, err := io.ReadAll(got.File); err != nil || !bytes.Equal(actual, data[1:]) {
			t.Fatal("download must return the original seekable file")
		}
	}
	assertDenied := func(conversationID, userID, messageID, fileID int64) {
		t.Helper()
		got, err := messages.GetFile(ctx, conversationID, userID, messageID, fileID)
		if got != nil || !errors.Is(err, conversation.ErrMessageFileNotFound) {
			if got != nil {
				got.File.Close()
			}
			t.Fatalf("get inaccessible file (%d,%d,%d,%d) = (%+v, %v), want not found", conversationID, userID, messageID, fileID, got, err)
		}
	}
	for _, message := range []*conversation.Message{groupMessage, directMessage} {
		assertAllowed(message, ids[0])
		assertAllowed(message, ids[1])
		assertDenied(message.ConversationID, ids[2], message.ID, message.File.ID)
	}
	assertAllowed(personalMessage, ids[0])
	assertDenied(personal.ID, ids[1], personalMessage.ID, personalMessage.File.ID)

	assertDenied(direct.ID, ids[0], groupMessage.ID, groupMessage.File.ID)
	assertDenied(group.ID, ids[0], groupMessage.ID, otherGroupMessage.File.ID)
	assertDenied(group.ID, ids[0], otherGroupMessage.ID, groupMessage.File.ID)
	assertDenied(group.ID, ids[0], textMessage.ID, groupMessage.File.ID)
	assertDenied(group.ID, ids[0], groupMessage.ID, groupMessage.File.ID+1000)

	groupStore := repository.NewConversationGroupStore(db)
	if _, err := groupStore.RemoveMember(ctx, group.ID, ids[0], ids[1]); err != nil {
		t.Fatal(err)
	}
	assertDenied(group.ID, ids[1], groupMessage.ID, groupMessage.File.ID)
	assertAllowed(groupMessage, ids[0])
	if _, err := db.ExecContext(ctx, `INSERT INTO conversations_members (conversation_id, user_id) VALUES ($1, $2)`, group.ID, ids[1]); err != nil {
		t.Fatal(err)
	}
	assertAllowed(groupMessage, ids[1])

	if err := messages.Delete(ctx, group.ID, ids[0], groupMessage.ID, conversation.MessageDeletionScopeSelf); err != nil {
		t.Fatal(err)
	}
	assertDenied(group.ID, ids[0], groupMessage.ID, groupMessage.File.ID)
	assertAllowed(groupMessage, ids[1])
	if err := messages.Delete(ctx, group.ID, ids[0], otherGroupMessage.ID, conversation.MessageDeletionScopeAll); err != nil {
		t.Fatal(err)
	}
	assertDenied(group.ID, ids[0], otherGroupMessage.ID, otherGroupMessage.File.ID)
	assertDenied(group.ID, ids[1], otherGroupMessage.ID, otherGroupMessage.File.ID)

	// Even an inconsistent system record with file metadata must remain inaccessible.
	systemMessage := conversation.Message{ConversationID: group.ID, SenderUserID: ids[0], Kind: conversation.MessageKindJoinedByLink,
		Text: "Системная запись", CreatedAt: now}
	if err := messageRepo.Create(ctx, &systemMessage); err != nil {
		t.Fatal(err)
	}
	systemFile := newTestMessageFile(t, systemMessage.ID)
	if err := fileRepo.Create(ctx, &systemFile); err != nil {
		t.Fatal(err)
	}
	if got, err := fileRepo.GetByIDForUser(ctx, group.ID, ids[0], systemMessage.ID, systemFile.ID); got != nil || !errors.Is(err, conversation.ErrMessageFileNotFound) {
		t.Fatalf("system message file = (%+v, %v), want not found", got, err)
	}

	if err := files.Delete(personalMessage.File.StorageKey); err != nil {
		t.Fatal(err)
	}
	if got, err := fileRepo.GetByIDForUser(ctx, personal.ID, ids[0], personalMessage.ID, personalMessage.File.ID); err != nil || got == nil {
		t.Fatalf("metadata for missing physical file = (%+v, %v)", got, err)
	}
	assertDenied(personal.ID, ids[0], personalMessage.ID, personalMessage.File.ID)
}
