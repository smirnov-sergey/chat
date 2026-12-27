package service_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"chat/internal/events"
	"chat/internal/model/conversation"
	"chat/internal/service"
	"chat/internal/validation"
)

func TestConversationMessageServiceEdit(t *testing.T) {
	const text = "  Привет, @Anna. Спроси @boris и @ANNA. Почта mail@ivan.ru.\n"
	for _, tt := range []struct {
		name    string
		userIDs []int64
	}{
		{"changed", []int64{42, 43}},
		{"unchanged", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var subscriptions events.Subscriptions
			senderList, unsubscribeSender := subscriptions.SubscribeList(42, []byte("sender-session"))
			defer unsubscribeSender()
			recipientList, unsubscribeRecipient := subscriptions.SubscribeList(43, []byte("recipient-session"))
			defer unsubscribeRecipient()
			outsiderList, unsubscribeOutsider := subscriptions.SubscribeList(44, []byte("outsider-session"))
			defer unsubscribeOutsider()
			senderEdits, unsubscribeSenderEdits := subscriptions.SubscribeMessageEdits(7, 42, []byte("sender-session"))
			defer unsubscribeSenderEdits()
			recipientEdits, unsubscribeRecipientEdits := subscriptions.SubscribeMessageEdits(7, 43, []byte("recipient-session"))
			defer unsubscribeRecipientEdits()
			otherSessionEdits, unsubscribeOtherSessionEdits := subscriptions.SubscribeMessageEdits(7, 43, []byte("recipient-other-session"))
			defer unsubscribeOtherSessionEdits()
			outsiderEdits, unsubscribeOutsiderEdits := subscriptions.SubscribeMessageEdits(7, 44, []byte("outsider-session"))
			defer unsubscribeOutsiderEdits()
			otherConversationEdits, unsubscribeOtherConversationEdits := subscriptions.SubscribeMessageEdits(8, 42, []byte("sender-session"))
			defer unsubscribeOtherConversationEdits()
			checks := map[string]struct {
				signals  <-chan struct{}
				affected bool
			}{
				"sender list":         {senderList, true},
				"recipient list":      {recipientList, true},
				"outsider list":       {outsiderList, false},
				"sender edits":        {senderEdits, true},
				"recipient edits":     {recipientEdits, true},
				"other session edits": {otherSessionEdits, true},
				"outsider edits":      {outsiderEdits, false},
				"other conversation":  {otherConversationEdits, false},
			}
			want := &conversation.Message{ID: 50, ConversationID: 7, SenderUserID: 42, Text: text}
			calls := 0
			before := time.Now().UTC()
			store := fakeConversationMessageStore{edit: func(gotCtx context.Context, conversationID, userID, messageID int64, gotText string, editedAt time.Time, usernames []string) (*conversation.MessageResult, error) {
				calls++
				if gotCtx != ctx || conversationID != 7 || userID != 42 || messageID != 50 || gotText != text {
					t.Fatal("store must receive original context, IDs and text")
				}
				if editedAt.Location() != time.UTC || editedAt.Before(before) || editedAt.After(time.Now()) {
					t.Fatalf("unexpected edit timestamp: %v", editedAt)
				}
				if !slices.Equal(usernames, []string{"anna", "boris"}) {
					t.Fatalf("mentioned usernames = %v, want anna, boris", usernames)
				}
				for name, check := range checks {
					select {
					case <-check.signals:
						t.Fatalf("%s received a signal before store returned", name)
					default:
					}
				}
				// Запрос может быть отменён сразу после commit.
				cancel()
				return &conversation.MessageResult{Message: want, UserIDs: tt.userIDs}, nil
			}}
			s := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil)
			got, err := s.Edit(ctx, 7, 42, 50, text)
			if err != nil || got != want || calls != 1 {
				t.Fatalf("edit = (%+v, %v), calls = %d, want stored message", got, err, calls)
			}
			for name, check := range checks {
				wantSignal := len(tt.userIDs) > 0 && check.affected
				select {
				case _, open := <-check.signals:
					if !wantSignal || !open {
						t.Fatalf("unexpected signal for %s", name)
					}
				default:
					if wantSignal {
						t.Fatalf("missing signal for %s", name)
					}
				}
			}
		})
	}
}

func TestConversationMessageServiceEditInvalidInput(t *testing.T) {
	s := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil)
	for _, ids := range [][3]int64{{0, 42, 50}, {-1, 42, 50}, {7, 0, 50}, {7, -1, 50}, {7, 42, 0}, {7, 42, -1}} {
		if got, err := s.Edit(t.Context(), ids[0], ids[1], ids[2], "text"); got != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("edit for IDs %v = (%+v, %v), want not found", ids, got, err)
		}
	}
	for _, text := range []string{" \t\n", "invalid\x00text", string([]byte{0xff}), strings.Repeat("я", 4001)} {
		if got, err := s.Edit(t.Context(), 7, 42, 50, text); got != nil || !errors.Is(err, validation.ErrInvalidConversationMessageText) {
			t.Fatalf("invalid text edit = (%+v, %v), want invalid text", got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := s.Edit(ctx, 7, 42, 50, "text"); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled edit = (%+v, %v), want canceled", got, err)
	}
}

func TestConversationMessageServiceClearCaption(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"image message", nil},
		{"text-only message", conversation.ErrMessageTextRequired},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var subscriptions events.Subscriptions
			edits, unsubscribe := subscriptions.SubscribeMessageEdits(7, 43, []byte("recipient-session"))
			defer unsubscribe()
			want := &conversation.Message{ID: 50, File: &conversation.MessageFile{ID: 9}}
			store := fakeConversationMessageStore{edit: func(_ context.Context, id, userID, messageID int64, text string, _ time.Time, usernames []string) (*conversation.MessageResult, error) {
				if id != 7 || userID != 42 || messageID != 50 || text != "" || len(usernames) != 0 {
					t.Fatal("clearing caption must pass empty text and mentions to the store")
				}
				if tt.err != nil {
					return nil, tt.err
				}
				return &conversation.MessageResult{Message: want, UserIDs: []int64{42, 43}}, nil
			}}
			s := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil)
			got, err := s.Edit(t.Context(), 7, 42, 50, "")
			if tt.err == nil {
				if got != want || err != nil {
					t.Fatalf("clear caption = (%+v, %v), want edited image message", got, err)
				}
			} else if got != nil || !errors.Is(err, validation.ErrInvalidConversationMessageText) {
				t.Fatalf("clear text-only message = (%+v, %v), want invalid text", got, err)
			}
			select {
			case <-edits:
				if tt.err != nil {
					t.Fatal("failed edit notified recipients")
				}
			default:
				if tt.err == nil {
					t.Fatal("successful edit did not notify recipients")
				}
			}
		})
	}
}

func TestConversationMessageServiceEditFailures(t *testing.T) {
	var subscriptions events.Subscriptions
	history, unsubscribeHistory := subscriptions.Subscribe(7, 43, []byte("recipient-session"))
	defer unsubscribeHistory()
	edits, unsubscribeEdits := subscriptions.SubscribeMessageEdits(7, 43, []byte("recipient-session"))
	defer unsubscribeEdits()
	list, unsubscribeList := subscriptions.SubscribeList(43, []byte("recipient-session"))
	defer unsubscribeList()
	for _, want := range []error{conversation.ErrNotFound, context.Canceled, errors.New("database unavailable")} {
		store := fakeConversationMessageStore{edit: func(context.Context, int64, int64, int64, string, time.Time, []string) (*conversation.MessageResult, error) {
			return &conversation.MessageResult{Message: &conversation.Message{ID: 50}, UserIDs: []int64{42, 43}}, fmt.Errorf("store: %w", want)
		}}
		got, err := service.NewConversationMessageService(nil, nil, nil, store, &subscriptions, nil, 0, nil).Edit(t.Context(), 7, 42, 50, "text")
		if got != nil || !errors.Is(err, want) {
			t.Fatalf("edit = (%+v, %v), want error %v", got, err, want)
		}
		select {
		case <-history:
			t.Fatal("failed edit notified history")
		case <-edits:
			t.Fatal("failed edit notified message edits")
		case <-list:
			t.Fatal("failed edit notified list")
		default:
		}
	}
}
