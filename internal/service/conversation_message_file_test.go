package service_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"
	"chat/internal/storage"
	"chat/internal/validation"
)

type fakeMessageFileStorage struct {
	save   func(string, io.Reader) (int64, error)
	open   func(string) (io.ReadSeekCloser, error)
	delete func(string) error
}

func (fake fakeMessageFileStorage) Save(key string, source io.Reader) (int64, error) {
	return fake.save(key, source)
}

func (fake fakeMessageFileStorage) Open(key string) (io.ReadSeekCloser, error) {
	return fake.open(key)
}

func (fake fakeMessageFileStorage) Delete(key string) error {
	return fake.delete(key)
}

var _ service.ConversationMessageFileStorage = (*storage.FileStorage)(nil)
var _ service.ConversationMessageFileRepository = (*repository.ConversationMessageFileRepository)(nil)

type fakeMessageFileRepository func(context.Context, int64, int64, int64, int64) (*conversation.MessageFile, error)

func (fake fakeMessageFileRepository) GetByIDForUser(ctx context.Context, conversationID, userID, messageID, fileID int64) (*conversation.MessageFile, error) {
	return fake(ctx, conversationID, userID, messageID, fileID)
}

type trackedMessageFile struct {
	*bytes.Reader
	closed bool
}

func (file *trackedMessageFile) Close() error {
	file.closed = true
	return nil
}

func TestConversationMessageServiceGetFile(t *testing.T) {
	ctx := t.Context()
	metadata := &conversation.MessageFile{ID: 9, ConversationMessageID: 50, StorageKey: "internal-key", Filename: "photo.png", Size: 5, MimeType: "image/png"}
	checked := false
	repo := fakeMessageFileRepository(func(gotCtx context.Context, conversationID, userID, messageID, fileID int64) (*conversation.MessageFile, error) {
		if gotCtx != ctx || conversationID != 7 || userID != 42 || messageID != 50 || fileID != 9 {
			t.Fatal("unexpected file access arguments")
		}
		checked = true
		return metadata, nil
	})
	file := &trackedMessageFile{Reader: bytes.NewReader([]byte("image"))}
	files := fakeMessageFileStorage{open: func(key string) (io.ReadSeekCloser, error) {
		if !checked || key != metadata.StorageKey {
			t.Fatal("storage must be opened only after authorized metadata lookup")
		}
		return file, nil
	}}
	s := service.NewConversationMessageService(nil, nil, repo, nil, nil, files, 0, nil)
	got, err := s.GetFile(ctx, 7, 42, 50, 9)
	if err != nil || got == nil || got.MessageFile != metadata || got.File != file || file.closed {
		t.Fatalf("get file = (%+v, %v), want original metadata and open file", got, err)
	}
	if _, err := got.File.Seek(2, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(got.File); err != nil || string(data) != "age" {
		t.Fatalf("read file = (%q, %v)", data, err)
	}
	if err := got.File.Close(); err != nil || !file.closed {
		t.Fatal("caller must be able to close the file")
	}
}

func TestConversationMessageServiceGetFileInvalidInput(t *testing.T) {
	s := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil)
	for _, ids := range [][4]int64{{0, 42, 50, 9}, {7, -1, 50, 9}, {7, 42, 0, 9}, {7, 42, 50, -1}} {
		if got, err := s.GetFile(t.Context(), ids[0], ids[1], ids[2], ids[3]); got != nil || !errors.Is(err, conversation.ErrMessageFileNotFound) {
			t.Fatalf("get file for %v = (%+v, %v), want not found", ids, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := s.GetFile(ctx, 7, 42, 50, 9); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled get file = (%+v, %v), want canceled", got, err)
	}
}

func TestConversationMessageServiceGetFileFailures(t *testing.T) {
	dbErr := errors.New("database failure")
	openErr := errors.New("storage failure")
	for _, tt := range []struct {
		name         string
		repoErr      error
		openErr      error
		cancelOnFind bool
		cancelOnOpen bool
		want         error
	}{
		{"not visible", conversation.ErrMessageFileNotFound, nil, false, false, conversation.ErrMessageFileNotFound},
		{"repository failure", dbErr, nil, false, false, dbErr},
		{"canceled after lookup", nil, nil, true, false, context.Canceled},
		{"missing physical file", nil, fs.ErrNotExist, false, false, conversation.ErrMessageFileNotFound},
		{"storage failure", nil, openErr, false, false, openErr},
		{"canceled after open", nil, nil, false, true, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			repo := fakeMessageFileRepository(func(context.Context, int64, int64, int64, int64) (*conversation.MessageFile, error) {
				if tt.cancelOnFind {
					cancel()
				}
				if tt.repoErr != nil {
					return nil, tt.repoErr
				}
				return &conversation.MessageFile{StorageKey: "internal-key"}, nil
			})
			opened := false
			file := &trackedMessageFile{Reader: bytes.NewReader(nil)}
			files := fakeMessageFileStorage{open: func(string) (io.ReadSeekCloser, error) {
				opened = true
				if tt.cancelOnOpen {
					cancel()
				}
				if tt.openErr != nil {
					return nil, tt.openErr
				}
				return file, nil
			}}
			s := service.NewConversationMessageService(nil, nil, repo, nil, nil, files, 0, nil)
			got, err := s.GetFile(ctx, 7, 42, 50, 9)
			if got != nil || !errors.Is(err, tt.want) || opened != (tt.repoErr == nil && !tt.cancelOnFind) || file.closed != tt.cancelOnOpen {
				t.Fatalf("get file = (%+v, %v), opened=%t, closed=%t", got, err, opened, file.closed)
			}
		})
	}
}

func TestConversationMessageServiceDeleteFile(t *testing.T) {
	key := "internal-file-key"
	for _, tt := range []struct {
		name      string
		storeErr  error
		deleteErr error
		hasFile   bool
	}{
		{"file removed", nil, nil, true},
		{"file removal failed after commit", nil, errors.New("file is locked"), true},
		{"transaction failed", errors.New("commit failed"), nil, true},
		{"no file", nil, nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var subscriptions events.Subscriptions
			deletions, unsubscribe := subscriptions.SubscribeMessageDeletions(7, 43, []byte("recipient-session"))
			defer unsubscribe()
			stored := false
			store := fakeConversationMessageStore{delete: func(context.Context, int64, int64, int64, conversation.MessageDeletionScope, time.Time) (*conversation.MessageDeletionResult, error) {
				if tt.storeErr == nil {
					stored = true
					cancel() // The request may be canceled immediately after commit.
				}
				var storageKey *string
				if tt.hasFile {
					storageKey = &key
				}
				return &conversation.MessageDeletionResult{UserIDs: []int64{42, 43}, StorageKey: storageKey}, tt.storeErr
			}}
			deleted := false
			files := fakeMessageFileStorage{delete: func(storageKey string) error {
				if !stored || deleted || storageKey != key {
					t.Fatal("physical file may be deleted only once after commit")
				}
				deleted = true
				return tt.deleteErr
			}}
			s := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, files, 0, nil)
			err := s.Delete(ctx, 7, 42, 50, conversation.MessageDeletionScopeAll)
			if !errors.Is(err, tt.storeErr) || deleted != (tt.hasFile && tt.storeErr == nil) {
				t.Fatalf("delete = %v, physical file deleted=%t", err, deleted)
			}
			if (len(deletions) > 0) != (tt.storeErr == nil) {
				t.Fatal("deletion notification must follow successful commit")
			}
		})
	}
}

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
	store := fakeConversationMessageStore{create: func(gotCtx context.Context, id, userID int64, text, clientMessageID string, file *conversation.MessageFile, usernames []string) (*conversation.MessageResult, error) {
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
		return &conversation.MessageResult{Message: want, UserIDs: []int64{42, 43}}, nil
	}}
	s := service.NewConversationMessageService(access, nil, nil, store, &subscriptions, files, 1024, slog.New(slog.DiscardHandler))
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
			store := fakeConversationMessageStore{create: func(_ context.Context, _, _ int64, text, _ string, file *conversation.MessageFile, _ []string) (*conversation.MessageResult, error) {
				if tt.cancelOnSave || tt.saveErr != nil || text != "" || file.StorageKey != saved {
					t.Fatal("invalid call to message store")
				}
				if tt.storeErr != nil {
					return nil, tt.storeErr
				}
				existing := *file
				existing.StorageKey = "11111111-1111-4111-8111-111111111111"
				return &conversation.MessageResult{Message: &conversation.Message{ID: 1, File: &existing}, UserIDs: []int64{42, 43}}, nil
			}}
			var subscriptions events.Subscriptions
			signal, unsubscribe := subscriptions.Subscribe(7, 43, []byte("session"))
			defer unsubscribe()
			var logs bytes.Buffer
			s := service.NewConversationMessageService(access, nil, nil, store, &subscriptions, files, 1024, slog.New(slog.NewTextHandler(&logs, nil)))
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
			s := service.NewConversationMessageService(access, nil, nil, nil, nil, nil, 1024, nil)
			if got, err := s.Create(t.Context(), tt.id, 42, tt.text, tt.clientID, &conversation.MessageFileUpload{Filename: tt.filename, File: bytes.NewReader(data)}); got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("result = (%+v, %v), want %v", got, err, tt.want)
			}
		})
	}
}
