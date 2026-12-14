package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"chat/internal/model/notification"
	"chat/internal/model/user"
	"chat/internal/service"
)

type fakeNotificationRepository struct {
	listByRecipient func(context.Context, int64) ([]notification.Notification, error)
	markRead        func(context.Context, int64, int64, time.Time) error
}

func (repo fakeNotificationRepository) ListByRecipient(ctx context.Context, recipientUserID int64) ([]notification.Notification, error) {
	return repo.listByRecipient(ctx, recipientUserID)
}

func (repo fakeNotificationRepository) MarkRead(ctx context.Context, recipientUserID, notificationID int64, readAt time.Time) error {
	return repo.markRead(ctx, recipientUserID, notificationID, readAt)
}

func TestNotificationServiceListByRecipient(t *testing.T) {
	ctx := t.Context()
	want := []notification.Notification{{ID: 7}, {ID: 6}}
	repo := fakeNotificationRepository{
		listByRecipient: func(gotCtx context.Context, recipientUserID int64) ([]notification.Notification, error) {
			if gotCtx != ctx || recipientUserID != 42 {
				t.Fatal("repository must receive the caller's context and current user ID")
			}
			return want, nil
		},
	}

	got, err := service.NewNotificationService(repo).ListByRecipient(ctx, 42)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("list = (%+v, %v), want (%+v, nil)", got, err, want)
	}
}

func TestNotificationServiceMarkRead(t *testing.T) {
	ctx := t.Context()
	before := time.Now()
	var gotReadAt time.Time
	repo := fakeNotificationRepository{
		markRead: func(gotCtx context.Context, recipientUserID, notificationID int64, readAt time.Time) error {
			if gotCtx != ctx || recipientUserID != 42 || notificationID != 7 {
				t.Fatal("repository must receive the caller's context, current user ID and notification ID")
			}
			gotReadAt = readAt
			return nil
		},
	}

	if err := service.NewNotificationService(repo).MarkRead(ctx, 42, 7); err != nil {
		t.Fatal(err)
	}
	if gotReadAt.Location() != time.UTC || gotReadAt.Before(before) || gotReadAt.After(time.Now()) {
		t.Fatalf("read time = %v, want the current time in UTC", gotReadAt)
	}
}

func TestNotificationServiceRejectsInvalidInput(t *testing.T) {
	svc := service.NewNotificationService(nil)
	ctx := t.Context()
	if _, err := svc.ListByRecipient(ctx, 0); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("list without a current user = %v, want ErrNotFound", err)
	}
	if err := svc.MarkRead(ctx, 0, 7); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("mark without a current user = %v, want user.ErrNotFound", err)
	}
	if err := svc.MarkRead(ctx, 42, -1); !errors.Is(err, notification.ErrNotFound) {
		t.Fatalf("mark invalid notification = %v, want notification.ErrNotFound", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.ListByRecipient(canceled, 42); !errors.Is(err, context.Canceled) {
		t.Fatalf("list with canceled context = %v, want context.Canceled", err)
	}
	if err := svc.MarkRead(canceled, 42, 7); !errors.Is(err, context.Canceled) {
		t.Fatalf("mark with canceled context = %v, want context.Canceled", err)
	}
}

func TestNotificationServiceRepositoryErrors(t *testing.T) {
	listErr := errors.New("list failed")
	for _, markErr := range []error{notification.ErrNotFound, errors.New("mark failed")} {
		repo := fakeNotificationRepository{
			listByRecipient: func(context.Context, int64) ([]notification.Notification, error) {
				return nil, listErr
			},
			markRead: func(context.Context, int64, int64, time.Time) error {
				return markErr
			},
		}
		svc := service.NewNotificationService(repo)
		if got, err := svc.ListByRecipient(t.Context(), 42); got != nil || !errors.Is(err, listErr) {
			t.Fatalf("list = (%+v, %v), want (nil, %v)", got, err, listErr)
		}
		if err := svc.MarkRead(t.Context(), 42, 7); !errors.Is(err, markErr) {
			t.Fatalf("mark = %v, want %v", err, markErr)
		}
	}
}
