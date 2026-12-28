package service_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"chat/internal/model/conversation"
	"chat/internal/model/user"
	"chat/internal/service"
)

func TestConversationServiceListByUser(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name string
		want []conversation.ListItem
	}{
		{"ordered conversations", []conversation.ListItem{
			{ID: 7, Type: conversation.TypeDirect, Title: "Анна", CreatedAt: now},
			{ID: 3, Type: conversation.TypePersonal, Title: "Избранное", CreatedAt: now.Add(-time.Hour)},
			{ID: 2, Type: conversation.TypeGroup, Title: "Семья", CreatedAt: now.Add(-2 * time.Hour)},
		}},
		{"no conversations", []conversation.ListItem{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			original := slices.Clone(tt.want)
			repo := fakeConversationRepository{listByUser: func(gotCtx context.Context, currentUserID int64) ([]conversation.ListItem, error) {
				calls++
				if gotCtx != ctx || currentUserID != 42 {
					t.Fatal("repository must receive the caller's context and current user ID")
				}
				return tt.want, nil
			}}
			got, err := service.NewConversationService(nil, repo, nil, nil, nil, nil).ListByUser(ctx, 42)
			if err != nil || calls != 1 || got == nil || !slices.Equal(got, original) {
				t.Fatalf("result = (%+v, %v), calls = %d; want unchanged list and one lookup", got, err, calls)
			}
		})
	}
}

func TestConversationServiceListByUserInvalidInput(t *testing.T) {
	for _, tt := range []struct {
		name     string
		userID   int64
		canceled bool
		want     error
	}{
		{"zero user ID", 0, false, user.ErrNotFound},
		{"negative user ID", -1, false, user.ErrNotFound},
		{"canceled context", 42, true, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.canceled {
				cancel()
			}
			got, err := service.NewConversationService(nil, nil, nil, nil, nil, nil).ListByUser(ctx, tt.userID)
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("result = (%+v, %v), want nil and %v", got, err, tt.want)
			}
		})
	}
}

func TestConversationServiceListByUserRepositoryErrors(t *testing.T) {
	for _, want := range []error{errors.New("database unavailable"), context.Canceled, context.DeadlineExceeded} {
		t.Run(want.Error(), func(t *testing.T) {
			repo := fakeConversationRepository{listByUser: func(context.Context, int64) ([]conversation.ListItem, error) {
				return nil, fmt.Errorf("query failed: %w", want)
			}}
			got, err := service.NewConversationService(nil, repo, nil, nil, nil, nil).ListByUser(t.Context(), 42)
			if got != nil || !errors.Is(err, want) {
				t.Fatalf("result = (%+v, %v), want nil and %v", got, err, want)
			}
		})
	}
}

func TestConversationServiceListPageByUser(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 123456000, time.UTC)
	before := &conversation.ListCursor{ID: 8, ActivityAt: now}
	item := conversation.ListItem{ID: 7, Type: conversation.TypeDirect, CreatedAt: now}
	next := item.Cursor()
	for _, tt := range []struct {
		name   string
		before *conversation.ListCursor
		want   *conversation.ListPage
	}{
		{"first page", nil, &conversation.ListPage{Conversations: []conversation.ListItem{item}, NextCursor: &next}},
		{"last page", before, &conversation.ListPage{Conversations: []conversation.ListItem{item}}},
		{"empty page", before, &conversation.ListPage{Conversations: []conversation.ListItem{}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			calls := 0
			repo := fakeConversationRepository{listPageByUser: func(gotCtx context.Context, currentUserID int64, cursor *conversation.ListCursor) (*conversation.ListPage, error) {
				calls++
				if gotCtx != ctx || currentUserID != 42 || cursor != tt.before {
					t.Fatal("repository must receive the caller's context, current user ID and cursor")
				}
				return tt.want, nil
			}}
			got, err := service.NewConversationService(nil, repo, nil, nil, nil, nil).ListPageByUser(ctx, 42, tt.before)
			if err != nil || got != tt.want || calls != 1 {
				t.Fatalf("result = (%+v, %v), calls = %d; want unchanged page and one lookup", got, err, calls)
			}
		})
	}
}

func TestConversationServiceListPageByUserInvalidInput(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	svc := service.NewConversationService(nil, nil, nil, nil, nil, nil)
	for _, tt := range []struct {
		name   string
		ctx    context.Context
		userID int64
		before *conversation.ListCursor
		want   error
	}{
		{"canceled context", canceled, 42, nil, context.Canceled},
		{"zero user ID", ctx, 0, nil, user.ErrNotFound},
		{"negative user ID", ctx, -1, nil, user.ErrNotFound},
		{"zero cursor ID", ctx, 42, &conversation.ListCursor{ActivityAt: now}, conversation.ErrInvalidListCursor},
		{"negative cursor ID", ctx, 42, &conversation.ListCursor{ID: -1, ActivityAt: now}, conversation.ErrInvalidListCursor},
		{"zero activity time", ctx, 42, &conversation.ListCursor{ID: 7}, conversation.ErrInvalidListCursor},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := svc.ListPageByUser(tt.ctx, tt.userID, tt.before)
			if got != nil || !errors.Is(err, tt.want) {
				t.Fatalf("result = (%+v, %v), want nil and %v", got, err, tt.want)
			}
		})
	}
}

func TestConversationServiceListPageByUserRepositoryErrors(t *testing.T) {
	for _, want := range []error{errors.New("database unavailable"), context.Canceled, context.DeadlineExceeded} {
		t.Run(want.Error(), func(t *testing.T) {
			repo := fakeConversationRepository{listPageByUser: func(context.Context, int64, *conversation.ListCursor) (*conversation.ListPage, error) {
				return nil, fmt.Errorf("query failed: %w", want)
			}}
			got, err := service.NewConversationService(nil, repo, nil, nil, nil, nil).ListPageByUser(t.Context(), 42, nil)
			if got != nil || !errors.Is(err, want) {
				t.Fatalf("result = (%+v, %v), want nil and %v", got, err, want)
			}
		})
	}
}
