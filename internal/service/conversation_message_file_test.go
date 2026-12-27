package service_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/service"
	"chat/internal/storage"
	"chat/internal/validation"
)

type fakeMessageFileStorage struct {
	save   func(string, io.Reader) (int64, error)
	delete func(string) error
}

func (fake fakeMessageFileStorage) Save(key string, source io.Reader) (int64, error) {
	return fake.save(key, source)
}

func (fake fakeMessageFileStorage) Delete(key string) error {
	return fake.delete(key)
}

var _ service.ConversationMessageFileStorage = (*storage.FileStorage)(nil)

func messageUploadPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 32, 16))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestConversationMessageServiceCreateWithFile(t *testing.T) {
	ctx := t.Context()
	data := messageUploadPNG(t)
	hash := sha256.Sum256(data)
	const clientID = "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	const caption = "@Anna, фото"
	var subscriptions events.Subscriptions
	signal, unsubscribe := subscriptions.Subscribe(7, 43, []byte("recipient-session"))
	defer unsubscribe()
	listSignal, unsubscribeList := subscriptions.SubscribeList(43, []byte("recipient-session"))
	defer unsubscribeList()
	checked := false
	access := fakeConversationRepository{getByIDForUser: func(gotCtx context.Context, id, userID int64) (*conversation.Conversation, error) {
		if gotCtx != ctx || id != 7 || userID != 42 {
			t.Fatal("unexpected access arguments")
		}
		checked = true
		return &conversation.Conversation{ID: id}, nil
	}}
	var key string
	files := fakeMessageFileStorage{save: func(storageKey string, source io.Reader) (int64, error) {
		if !checked || validation.ValidateClientMessageID(storageKey) != nil || storageKey == clientID {
			t.Fatal("file must use an independent UUID after checking access")
		}
		key = storageKey
		got, err := io.ReadAll(source)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("file storage must receive the original image bytes")
		}
		return int64(len(got)), nil
	}}
	var want *conversation.Message
	store := fakeConversationMessageStore{create: func(gotCtx context.Context, id, userID int64, text, clientMessageID string, file *conversation.MessageFile, usernames []string) (*conversation.Message, []int64, error) {
		if gotCtx != ctx || id != 7 || userID != 42 || text != caption || clientMessageID != clientID || !slices.Equal(usernames, []string{"anna"}) {
			t.Fatal("unexpected store arguments")
		}
		if key == "" || file.StorageKey != key || file.Filename != "photo.png" || file.Size != int64(len(data)) ||
			file.MimeType != "image/png" || !bytes.Equal(file.FileSHA256, hash[:]) || file.Metadata != (conversation.FileMetadata{ImageWidth: 32, ImageHeight: 16}) {
			t.Fatalf("incorrect file metadata: %+v", file)
		}
		select {
		case <-signal:
			t.Fatal("notified before commit")
		case <-listSignal:
			t.Fatal("notified list before commit")
		default:
		}
		created := *file
		created.ID = 9
		created.ConversationMessageID = 19
		want = &conversation.Message{ID: 19, ConversationID: id, Text: text, File: &created}
		return want, []int64{42, 43}, nil
	}}
	s := service.NewConversationMessageService(access, nil, store, &subscriptions, files, 1024, slog.New(slog.DiscardHandler))
	got, err := s.Create(ctx, 7, 42, caption, clientID, &conversation.MessageFileUpload{Filename: "photo.png", File: bytes.NewReader(data)})
	if err != nil || got != want || got == nil {
		t.Fatalf("result = (%+v, %v), want committed message", got, err)
	}
	for _, notification := range []<-chan struct{}{signal, listSignal} {
		select {
		case <-notification:
		default:
			t.Fatal("missing notification after commit")
		}
	}
}

func TestConversationMessageServiceCreateWithFileCleanup(t *testing.T) {
	data := messageUploadPNG(t)
	const clientID = "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	databaseErr := errors.New("database failure")
	writeErr := errors.New("write failure")
	for _, tt := range []struct {
		name         string
		storeErr     error
		saveErr      error
		cancelOnSave bool
		repeated     bool
		wantErr      error
		wantDelete   bool
	}{
		{"write failure", nil, writeErr, false, false, writeErr, false},
		{"canceled after save", nil, nil, true, false, context.Canceled, true},
		{"rollback", databaseErr, nil, false, false, databaseErr, true},
		{"conflict", conversation.ErrClientMessageIDConflict, nil, false, false, conversation.ErrClientMessageIDConflict, true},
		{"unknown commit", conversation.ErrMessageCommitUnknown, nil, false, false, conversation.ErrMessageCommitUnknown, false},
		{"retry", nil, nil, false, true, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			access := fakeConversationRepository{getByIDForUser: func(context.Context, int64, int64) (*conversation.Conversation, error) {
				return &conversation.Conversation{ID: 7}, nil
			}}
			var saved, deleted string
			files := fakeMessageFileStorage{
				save: func(key string, src io.Reader) (int64, error) {
					saved = key
					if tt.saveErr != nil {
						return 0, tt.saveErr
					}
					actual, err := io.Copy(io.Discard, src)
					if tt.cancelOnSave {
						cancel()
					}
					return actual, err
				},
				delete: func(key string) error {
					if deleted != "" || key != saved {
						t.Fatal("must delete only the current upload")
					}
					deleted = key
					return nil
				},
			}
			store := fakeConversationMessageStore{create: func(_ context.Context, _, _ int64, text, _ string, file *conversation.MessageFile, _ []string) (*conversation.Message, []int64, error) {
				if tt.cancelOnSave || tt.saveErr != nil || text != "" || file.StorageKey != saved {
					t.Fatal("invalid call to message store")
				}
				if tt.storeErr != nil {
					return nil, nil, tt.storeErr
				}
				existing := *file
				existing.StorageKey = "11111111-1111-4111-8111-111111111111"
				return &conversation.Message{ID: 1, File: &existing}, []int64{42, 43}, nil
			}}
			var subscriptions events.Subscriptions
			signal, unsubscribe := subscriptions.Subscribe(7, 43, []byte("session"))
			defer unsubscribe()
			var logs bytes.Buffer
			s := service.NewConversationMessageService(access, nil, store, &subscriptions, files, 1024, slog.New(slog.NewTextHandler(&logs, nil)))
			got, err := s.Create(ctx, 7, 42, "", clientID, &conversation.MessageFileUpload{Filename: "photo.png", File: bytes.NewReader(data)})
			if !errors.Is(err, tt.wantErr) || (got != nil) != tt.repeated || (deleted != "") != tt.wantDelete {
				t.Fatalf("result = (%+v, %v), deleted = %q", got, err, deleted)
			}
			if tt.repeated && got.File.StorageKey == deleted {
				t.Fatal("the existing file was deleted during retry")
			}
			if errors.Is(tt.wantErr, conversation.ErrMessageCommitUnknown) && !strings.Contains(logs.String(), "message file commit outcome is unknown") {
				t.Fatal("unknown commit outcome must be logged")
			}
			select {
			case <-signal:
				if !tt.repeated {
					t.Fatal("notification after failed send")
				}
			default:
				if tt.repeated {
					t.Fatal("missing retry notification")
				}
			}
		})
	}
}

func TestConversationMessageServiceCreateWithFileRejectsInvalidRequest(t *testing.T) {
	const clientID = "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	data := messageUploadPNG(t)
	for _, tt := range []struct {
		name     string
		id       int64
		text     string
		clientID string
		filename string
		access   bool
		want     error
	}{
		{"invalid conversation", 0, "", clientID, "photo.png", false, conversation.ErrNotFound},
		{"whitespace caption", 7, " \t", clientID, "photo.png", false, validation.ErrInvalidConversationMessageText},
		{"invalid client ID", 7, "", "bad", "photo.png", false, validation.ErrInvalidClientMessageID},
		{"access denied", 7, "", clientID, "photo.png", false, conversation.ErrNotFound},
		{"invalid file", 7, "", clientID, "photo.jpg", true, validation.ErrUnsupportedFileExtension},
	} {
		t.Run(tt.name, func(t *testing.T) {
			access := fakeConversationRepository{getByIDForUser: func(context.Context, int64, int64) (*conversation.Conversation, error) {
				if !tt.access {
					return nil, conversation.ErrNotFound
				}
				return &conversation.Conversation{ID: 7}, nil
			}}
			s := service.NewConversationMessageService(access, nil, nil, nil, nil, 1024, nil)
			if got, err := s.Create(t.Context(), tt.id, 42, tt.text, tt.clientID, &conversation.MessageFileUpload{Filename: tt.filename, File: bytes.NewReader(data)}); got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("result = (%+v, %v), want %v", got, err, tt.want)
			}
		})
	}
}
