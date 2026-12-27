package service_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/repository"
	"chat/internal/service"
	"chat/internal/validation"
)

type fakeConversationMessageRepository struct {
	list                    func(context.Context, int64, int64, *int64) (*conversation.MessagePage, error)
	listAfter               func(context.Context, int64, int64, int64) (*conversation.MessagePage, error)
	search                  func(context.Context, int64, int64, string, *int64) (*conversation.MessagePage, error)
	listGroupMessageReaders func(context.Context, int64, int64, int64) ([]conversation.GroupMember, error)
}

func (fake fakeConversationMessageRepository) ListGroupMessageReaders(ctx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error) {
	return fake.listGroupMessageReaders(ctx, conversationID, currentUserID, messageID)
}

func (fake fakeConversationMessageRepository) List(ctx context.Context, conversationID, currentUserID int64, beforeID *int64) (*conversation.MessagePage, error) {
	return fake.list(ctx, conversationID, currentUserID, beforeID)
}

func (fake fakeConversationMessageRepository) ListAfter(ctx context.Context, conversationID, currentUserID, afterID int64) (*conversation.MessagePage, error) {
	return fake.listAfter(ctx, conversationID, currentUserID, afterID)
}

func (fake fakeConversationMessageRepository) Search(ctx context.Context, conversationID, currentUserID int64, text string, beforeID *int64) (*conversation.MessagePage, error) {
	return fake.search(ctx, conversationID, currentUserID, text, beforeID)
}

type fakeConversationMessageStore struct {
	create            func(context.Context, int64, int64, string, string, *conversation.MessageFile, []string) (*conversation.MessageResult, error)
	edit              func(context.Context, int64, int64, int64, string, time.Time, []string) (*conversation.MessageResult, error)
	advanceReadMarker func(context.Context, int64, int64, int64) ([]int64, error)
	delete            func(context.Context, int64, int64, int64, conversation.MessageDeletionScope, time.Time) (*conversation.MessageDeletionResult, error)
}

func (fake fakeConversationMessageStore) Create(ctx context.Context, conversationID, userID int64, text string, clientMessageID string, file *conversation.MessageFile, mentionedUsernames ...string) (*conversation.MessageResult, error) {
	return fake.create(ctx, conversationID, userID, text, clientMessageID, file, mentionedUsernames)
}

func (fake fakeConversationMessageStore) Edit(ctx context.Context, conversationID, userID, messageID int64, text string, editedAt time.Time, mentionedUsernames ...string) (*conversation.MessageResult, error) {
	return fake.edit(ctx, conversationID, userID, messageID, text, editedAt, mentionedUsernames)
}

func (fake fakeConversationMessageStore) AdvanceReadMarker(ctx context.Context, conversationID, userID, messageID int64) ([]int64, error) {
	return fake.advanceReadMarker(ctx, conversationID, userID, messageID)
}

func (fake fakeConversationMessageStore) Delete(ctx context.Context, conversationID, userID, messageID int64, scope conversation.MessageDeletionScope, deletedAt time.Time) (*conversation.MessageDeletionResult, error) {
	return fake.delete(ctx, conversationID, userID, messageID, scope, deletedAt)
}

var (
	_ service.ConversationMessageAccess     = (*repository.ConversationRepository)(nil)
	_ service.ConversationMessageRepository = (*repository.ConversationMessageRepository)(nil)
	_ service.ConversationMessageRepository = fakeConversationMessageRepository{}
	_ service.ConversationMessageStore      = (*repository.ConversationMessageStore)(nil)
	_ service.ConversationMessageStore      = fakeConversationMessageStore{}
)

func TestConversationMessageServiceListGroupMessageReaders(t *testing.T) {
	storageErr := errors.New("storage failure")
	for _, tt := range []struct {
		name    string
		readers []conversation.GroupMember
		err     error
	}{
		{"readers", []conversation.GroupMember{{UserID: 43, Username: "anna"}}, nil},
		{"empty", []conversation.GroupMember{}, nil},
		{"not found", nil, conversation.ErrNotFound},
		{"storage failure", nil, storageErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			repo := fakeConversationMessageRepository{listGroupMessageReaders: func(gotCtx context.Context, conversationID, currentUserID, messageID int64) ([]conversation.GroupMember, error) {
				calls++
				if gotCtx != ctx || conversationID != 7 || currentUserID != 42 || messageID != 50 {
					t.Fatal("repository must receive the request context and IDs")
				}
				return tt.readers, tt.err
			}}
			got, err := service.NewConversationMessageService(nil, repo, nil, nil, nil, nil, 0, nil).ListGroupMessageReaders(ctx, 7, 42, 50)
			if calls != 1 || !errors.Is(err, tt.err) || !slices.Equal(got, tt.readers) || (got == nil) != (tt.readers == nil) {
				t.Fatalf("readers = (%+v, %v), calls = %d, want (%+v, %v), one call", got, err, calls, tt.readers, tt.err)
			}
		})
	}
}

func TestConversationMessageServiceListGroupMessageReadersInvalidInput(t *testing.T) {
	s := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil)
	for _, ids := range [][3]int64{{0, 42, 50}, {7, -1, 50}, {7, 42, 0}} {
		if got, err := s.ListGroupMessageReaders(t.Context(), ids[0], ids[1], ids[2]); got != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("readers for %v = (%+v, %v), want (nil, not found)", ids, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := s.ListGroupMessageReaders(ctx, 7, 42, 50); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("readers = (%+v, %v), want (nil, canceled)", got, err)
	}
}

func TestConversationMessageServiceCreate(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var subscriptions events.Subscriptions
	signals, unsubscribe := subscriptions.Subscribe(7, 43, []byte("recipient-session-hash"))
	defer unsubscribe()
	senderList, _ := subscriptions.SubscribeList(42, []byte("sender-session-hash"))
	recipientList, _ := subscriptions.SubscribeList(43, []byte("recipient-session-hash"))
	outsiderList, _ := subscriptions.SubscribeList(44, []byte("outsider-session-hash"))
	active := map[string]<-chan struct{}{"conversation": signals, "sender list": senderList, "recipient list": recipientList}
	text := "  Привет 👋\n\tмир  "
	clientID := "0c9346c6-bc87-4a2d-b813-22c4110d3a14"
	want := &conversation.Message{ID: 19, ConversationID: 7, SenderUserID: 42, Text: text, ClientMessageID: &clientID, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
	calls := 0
	store := fakeConversationMessageStore{create: func(gotCtx context.Context, id, userID int64, gotText string, clientMessageID string, file *conversation.MessageFile, usernames []string) (*conversation.MessageResult, error) {
		if file != nil {
			t.Fatal("text message must have no file")
		}
		calls++
		if gotCtx != ctx || id != 7 || userID != 42 || gotText != text || clientMessageID != clientID {
			t.Fatal("store must receive original context, IDs, client message ID and unchanged text")
		}
		if len(usernames) != 0 {
			t.Fatalf("mentioned usernames = %v, want none", usernames)
		}
		for name, channel := range active {
			select {
			case <-channel:
				t.Fatalf("%s received a notification before the store returned", name)
			default:
			}
		}
		// Запрос может быть отменён сразу после фиксации сообщения.
		cancel()
		return &conversation.MessageResult{Message: want, UserIDs: []int64{42, 43}}, nil
	}}
	got, err := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil).Create(ctx, 7, 42, text, clientID, nil)
	if err != nil || got != want || calls != 1 {
		t.Fatalf("result = (%+v, %v), want stored message", got, err)
	}
	for name, channel := range active {
		select {
		case _, open := <-channel:
			if !open {
				t.Fatalf("%s subscription was closed", name)
			}
		default:
			t.Fatalf("%s did not receive a notification after the message was stored", name)
		}
	}
	select {
	case <-outsiderList:
		t.Fatal("the outsider's list received a notification")
	default:
	}
}

func TestConversationMessageServiceCreatePassesMentions(t *testing.T) {
	const text = "Привет, @Anna. Спроси @boris и @ANNA. Почта mail@ivan.ru."
	want := &conversation.Message{ID: 19, ConversationID: 7, SenderUserID: 42, Text: text}
	var subscriptions events.Subscriptions
	store := fakeConversationMessageStore{
		create: func(_ context.Context, _ int64, _ int64, gotText string, _ string, _ *conversation.MessageFile, usernames []string) (*conversation.MessageResult, error) {
			if gotText != text || !slices.Equal(usernames, []string{"anna", "boris"}) {
				t.Fatalf("store input = (%q, %v), want original text and usernames anna, boris", gotText, usernames)
			}
			return &conversation.MessageResult{Message: want, UserIDs: []int64{42, 43}}, nil
		},
	}

	got, err := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil).Create(t.Context(), 7, 42, text, "0c9346c6-bc87-4a2d-b813-22c4110d3a14", nil)
	if err != nil || got != want {
		t.Fatalf("result = (%+v, %v), want stored message", got, err)
	}
}

func TestConversationMessageServiceCreateInvalidInput(t *testing.T) {
	for _, ids := range [][2]int64{{0, 42}, {-1, 42}, {7, 0}, {7, -1}} {
		got, err := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil).Create(t.Context(), ids[0], ids[1], "text", "", nil)
		if got != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("IDs %v: result = (%+v, %v), want not found", ids, got, err)
		}
	}
	got, err := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil).Create(t.Context(), 7, 42, " \t\n", "", nil)
	if got != nil || !errors.Is(err, validation.ErrInvalidConversationMessageText) {
		t.Fatalf("result = (%+v, %v), want invalid text", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err = service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil).Create(ctx, 7, 42, "text", "", nil)
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("result = (%+v, %v), want canceled", got, err)
	}
	for _, clientID := range []string{"", "invalid", "0c9346c6-bc87-7a2d-b813-22c4110d3a14"} {
		got, err := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil).Create(t.Context(), 7, 42, "text", clientID, nil)
		if got != nil || !errors.Is(err, validation.ErrInvalidClientMessageID) {
			t.Fatalf("client ID %q: result = (%+v, %v), want invalid client message ID", clientID, got, err)
		}
	}
}

func TestConversationMessageServiceCreateFailures(t *testing.T) {
	var subscriptions events.Subscriptions
	signals, unsubscribe := subscriptions.Subscribe(7, 43, []byte("recipient-session-hash"))
	defer unsubscribe()
	listSignals, _ := subscriptions.SubscribeList(43, []byte("recipient-session-hash"))
	for _, want := range []error{conversation.ErrNotFound, conversation.ErrClientMessageIDConflict, conversation.ErrMessageDeleted, context.Canceled, errors.New("database unavailable")} {
		store := fakeConversationMessageStore{create: func(context.Context, int64, int64, string, string, *conversation.MessageFile, []string) (*conversation.MessageResult, error) {
			return &conversation.MessageResult{Message: &conversation.Message{ID: 19}, UserIDs: []int64{42, 43}}, fmt.Errorf("store: %w", want)
		}}
		got, err := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil).Create(t.Context(), 7, 42, "text", "0c9346c6-bc87-4a2d-b813-22c4110d3a14", nil)
		if got != nil || !errors.Is(err, want) {
			t.Fatalf("result = (%+v, %v), want error %v", got, err, want)
		}
		select {
		case <-signals:
			t.Fatal("failed message creation notified the conversation")
		case <-listSignals:
			t.Fatal("failed message creation notified the conversation list")
		default:
		}
	}
}

func TestConversationMessageServiceAdvanceReadMarker(t *testing.T) {
	for _, tt := range []struct {
		name       string
		userIDs    []int64
		storeError error
	}{
		{"direct conversation advanced", []int64{42, 43}, nil},
		{"group or personal conversation advanced", []int64{42}, nil},
		{"unchanged", nil, nil},
		{"not found", nil, conversation.ErrNotFound},
		{"store failure", []int64{42, 43}, errors.New("database unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			var subscriptions events.Subscriptions
			first, unsubscribe := subscriptions.SubscribeList(42, []byte("first"))
			defer unsubscribe()
			second, unsubscribe := subscriptions.SubscribeList(42, []byte("second"))
			defer unsubscribe()
			other, unsubscribe := subscriptions.SubscribeList(43, []byte("other"))
			defer unsubscribe()
			otherSession, unsubscribe := subscriptions.SubscribeList(43, []byte("other-session"))
			defer unsubscribe()
			outsider, unsubscribe := subscriptions.SubscribeList(44, []byte("outsider"))
			defer unsubscribe()
			history, unsubscribe := subscriptions.Subscribe(7, 42, []byte("first"))
			defer unsubscribe()
			called := false
			store := fakeConversationMessageStore{advanceReadMarker: func(gotCtx context.Context, conversationID, userID, messageID int64) ([]int64, error) {
				called = true
				if gotCtx != ctx || conversationID != 7 || userID != 42 || messageID != 50 {
					t.Fatal("store must receive the request context and all IDs")
				}
				if len(first) != 0 || len(second) != 0 || len(other) != 0 || len(otherSession) != 0 || len(outsider) != 0 || len(history) != 0 {
					t.Fatal("notification queued before the store returned")
				}
				return tt.userIDs, tt.storeError
			}}
			s := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil)
			if err := s.AdvanceReadMarker(ctx, 7, 42, 50); !called || !errors.Is(err, tt.storeError) {
				t.Fatalf("mark read error = %v, store called = %t, want %v and true", err, called, tt.storeError)
			}
			wantOwnSignals := tt.storeError == nil && slices.Contains(tt.userIDs, 42)
			wantPeerSignals := tt.storeError == nil && slices.Contains(tt.userIDs, 43)
			if (len(first) > 0) != wantOwnSignals || (len(second) > 0) != wantOwnSignals ||
				(len(other) > 0) != wantPeerSignals || (len(otherSession) > 0) != wantPeerSignals || len(outsider) != 0 || len(history) != 0 {
				t.Fatalf("signals = (%d, %d, %d, %d, %d, %d), want own: %t, peer: %t", len(first), len(second), len(other), len(otherSession), len(outsider), len(history), wantOwnSignals, wantPeerSignals)
			}
		})
	}
}

func TestConversationMessageServiceAdvanceReadMarkerInvalidInput(t *testing.T) {
	ctx := t.Context()
	s := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil)
	if err := s.AdvanceReadMarker(ctx, 7, 42, 0); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("invalid message ID error = %v, want not found", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.AdvanceReadMarker(canceled, 7, 42, 50); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled mark read error = %v, want context cancellation", err)
	}
}

func TestConversationMessageServiceDelete(t *testing.T) {
	for _, tt := range []struct {
		name    string
		scope   conversation.MessageDeletionScope
		userIDs []int64
		err     error
	}{
		{"self", conversation.MessageDeletionScopeSelf, []int64{42}, nil},
		{"all", conversation.MessageDeletionScopeAll, []int64{42, 43}, nil},
		{"repeated", conversation.MessageDeletionScopeAll, nil, nil},
		{"not found", conversation.MessageDeletionScopeSelf, nil, conversation.ErrNotFound},
		{"invalid scope for personal", conversation.MessageDeletionScopeSelf, nil, conversation.ErrInvalidMessageDeletionScope},
		{"storage failure", conversation.MessageDeletionScopeAll, []int64{42, 43}, errors.New("database unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			startedAt := time.Now().UTC()
			calls := 0
			var subscriptions events.Subscriptions
			own, unsubscribe := subscriptions.SubscribeMessageDeletions(7, 42, []byte("first"))
			defer unsubscribe()
			otherSession, unsubscribe := subscriptions.SubscribeMessageDeletions(7, 42, []byte("second"))
			defer unsubscribe()
			peer, unsubscribe := subscriptions.SubscribeMessageDeletions(7, 43, []byte("peer"))
			defer unsubscribe()
			outsider, unsubscribe := subscriptions.SubscribeMessageDeletions(7, 44, []byte("outsider"))
			defer unsubscribe()
			unrelated, unsubscribe := subscriptions.SubscribeMessageDeletions(8, 42, []byte("first"))
			defer unsubscribe()
			ownList, unsubscribe := subscriptions.SubscribeList(42, []byte("first"))
			defer unsubscribe()
			peerList, unsubscribe := subscriptions.SubscribeList(43, []byte("peer"))
			defer unsubscribe()
			outsiderList, unsubscribe := subscriptions.SubscribeList(44, []byte("outsider"))
			defer unsubscribe()
			store := fakeConversationMessageStore{delete: func(gotCtx context.Context, conversationID, userID, messageID int64, scope conversation.MessageDeletionScope, deletedAt time.Time) (*conversation.MessageDeletionResult, error) {
				calls++
				if gotCtx != ctx || conversationID != 7 || userID != 42 || messageID != 50 || scope != tt.scope {
					t.Fatal("store must receive the request context, IDs and deletion scope")
				}
				if deletedAt.Before(startedAt) || deletedAt.After(time.Now().UTC()) || deletedAt.Location() != time.UTC {
					t.Fatalf("unexpected deletion timestamp: %v", deletedAt)
				}
				if len(own) != 0 || len(otherSession) != 0 || len(peer) != 0 || len(ownList) != 0 || len(peerList) != 0 {
					t.Fatal("notification queued before the store returned")
				}
				if tt.userIDs == nil {
					return nil, tt.err
				}
				return &conversation.MessageDeletionResult{UserIDs: tt.userIDs}, tt.err
			}}
			s := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil)
			if err := s.Delete(ctx, 7, 42, 50, tt.scope); !errors.Is(err, tt.err) || calls != 1 {
				t.Fatalf("delete error = %v, calls = %d, want %v and one call", err, calls, tt.err)
			}
			wantOwn := tt.err == nil && slices.Contains(tt.userIDs, 42)
			wantPeer := tt.err == nil && slices.Contains(tt.userIDs, 43)
			if (len(own) > 0) != wantOwn || (len(otherSession) > 0) != wantOwn || (len(ownList) > 0) != wantOwn ||
				(len(peer) > 0) != wantPeer || (len(peerList) > 0) != wantPeer || len(outsider) != 0 || len(unrelated) != 0 || len(outsiderList) != 0 {
				t.Fatal("deletion signals reached the wrong subscribers")
			}
		})
	}
}

func TestConversationMessageServiceDeleteInvalidInput(t *testing.T) {
	s := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil)
	ctx := t.Context()
	for _, ids := range [][3]int64{{0, 42, 50}, {7, -1, 50}, {7, 42, 0}} {
		if err := s.Delete(ctx, ids[0], ids[1], ids[2], conversation.MessageDeletionScopeAll); !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("invalid IDs %v: %v, want not found", ids, err)
		}
	}
	for _, scope := range []conversation.MessageDeletionScope{"", "everyone"} {
		if err := s.Delete(ctx, 7, 42, 50, scope); !errors.Is(err, conversation.ErrInvalidMessageDeletionScope) {
			t.Fatalf("invalid scope %q: %v, want invalid scope", scope, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Delete(canceled, 7, 42, 50, conversation.MessageDeletionScopeAll); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled delete = %v, want context cancellation", err)
	}
}
