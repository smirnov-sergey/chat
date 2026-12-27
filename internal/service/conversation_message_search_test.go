package service_test

import (
	"context"
	"errors"
	"testing"

	"chat/internal/model/conversation"
	"chat/internal/service"
	"chat/internal/validation"
)

func TestConversationMessageServiceSearch(t *testing.T) {
	cursor := int64(150)
	for _, kind := range []conversation.Type{conversation.TypeDirect, conversation.TypeGroup, conversation.TypePersonal} {
		t.Run(string(kind), func(t *testing.T) {
			for _, beforeID := range []*int64{nil, &cursor} {
				ctx := t.Context()
				checked, searched := false, false
				want := &conversation.MessagePage{Messages: []conversation.Message{{ID: 100, ConversationID: 7}}}
				access := fakeConversationRepository{getByIDForUser: func(gotCtx context.Context, id, userID int64) (*conversation.Conversation, error) {
					if gotCtx != ctx || id != 7 || userID != 42 {
						t.Fatal("access check must use the original context and IDs")
					}
					checked = true
					return &conversation.Conversation{ID: id, Type: kind}, nil
				}}
				repo := fakeConversationMessageRepository{search: func(gotCtx context.Context, id, userID int64, query string, gotBeforeID *int64) (*conversation.MessagePage, error) {
					if !checked || gotCtx != ctx || id != 7 || userID != 42 || query != "ПрИвЕт мир%" || gotBeforeID != beforeID {
						t.Fatal("search must follow access checking and use the trimmed query and original cursor")
					}
					searched = true
					return want, nil
				}}
				got, err := service.NewConversationMessageService(access, repo, nil, nil, nil, nil, 0, nil).Search(ctx, 7, 42, "\u00a0 ПрИвЕт мир% \n", beforeID)
				if err != nil || got != want || !searched || cursor != 150 {
					t.Fatalf("search = (%+v, %v), want unchanged repository page", got, err)
				}
			}
		})
	}
}

func TestConversationMessageServiceSearchInvalidIDs(t *testing.T) {
	s := service.NewConversationMessageService(nil, nil, nil, nil, nil, nil, 0, nil)
	for _, ids := range [][2]int64{{0, 42}, {-1, 42}, {7, 0}, {7, -1}} {
		got, err := s.Search(t.Context(), ids[0], ids[1], "привет", nil)
		if got != nil || !errors.Is(err, conversation.ErrNotFound) {
			t.Fatalf("IDs %v: search = (%+v, %v), want not found", ids, got, err)
		}
	}
}

func TestConversationMessageServiceSearchFailures(t *testing.T) {
	dbError := errors.New("database unavailable")
	zero, negative := int64(0), int64(-1)
	for _, tt := range []struct {
		name                            string
		query                           string
		beforeID                        *int64
		accessError, searchError        error
		cancelBefore, cancelAfterAccess bool
		want                            error
		wantAccess, wantSearch          bool
	}{
		{"not found before validation", "", nil, conversation.ErrNotFound, nil, false, false, conversation.ErrNotFound, true, false},
		{"access failure", "привет", nil, dbError, nil, false, false, dbError, true, false},
		{"invalid query", " да ", nil, nil, nil, false, false, validation.ErrInvalidMessageSearchQuery, true, false},
		{"zero cursor", "привет", &zero, nil, nil, false, false, conversation.ErrInvalidCursor, true, false},
		{"negative cursor", "привет", &negative, nil, nil, false, false, conversation.ErrInvalidCursor, true, false},
		{"search failure", "привет", nil, nil, dbError, false, false, dbError, true, true},
		{"canceled before access", "привет", nil, nil, nil, true, false, context.Canceled, false, false},
		{"canceled after access", "привет", nil, nil, nil, false, true, context.Canceled, true, false},
		{"search cancellation", "привет", nil, nil, context.Canceled, false, false, context.Canceled, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.cancelBefore {
				cancel()
			}
			checked, searched := false, false
			access := fakeConversationRepository{getByIDForUser: func(context.Context, int64, int64) (*conversation.Conversation, error) {
				checked = true
				if tt.cancelAfterAccess {
					cancel()
				}
				return &conversation.Conversation{ID: 7}, tt.accessError
			}}
			repo := fakeConversationMessageRepository{search: func(context.Context, int64, int64, string, *int64) (*conversation.MessagePage, error) {
				searched = true
				return nil, tt.searchError
			}}
			got, err := service.NewConversationMessageService(access, repo, nil, nil, nil, nil, 0, nil).Search(ctx, 7, 42, tt.query, tt.beforeID)
			if got != nil || !errors.Is(err, tt.want) || checked != tt.wantAccess || searched != tt.wantSearch {
				t.Fatalf("search = (%+v, %v), access/search=%t/%t; want %v, %t/%t", got, err, checked, searched, tt.want, tt.wantAccess, tt.wantSearch)
			}
		})
	}
}
