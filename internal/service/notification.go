package service

import (
	"context"
	"fmt"
	"time"

	"chat/internal/model/notification"
	"chat/internal/model/user"
)

type NotificationRepository interface {
	ListByRecipient(ctx context.Context, recipientUserID int64) ([]notification.Notification, error)
	ListPageByRecipient(ctx context.Context, recipientUserID int64, before *notification.Cursor) (*notification.Page, error)
	MarkRead(ctx context.Context, recipientUserID, notificationID int64, readAt time.Time) error
}

type NotificationService struct {
	repository NotificationRepository
}

func NewNotificationService(repository NotificationRepository) *NotificationService {
	return &NotificationService{repository: repository}
}

func (s *NotificationService) ListByRecipient(ctx context.Context, currentUserID int64) ([]notification.Notification, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	notifications, err := s.repository.ListByRecipient(ctx, currentUserID)
	if err != nil {
		return nil, fmt.Errorf("list user notifications: %w", err)
	}

	return notifications, nil
}

func (s *NotificationService) ListPageByRecipient(ctx context.Context, currentUserID int64, before *notification.Cursor) (*notification.Page, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if currentUserID <= 0 {
		return nil, user.ErrNotFound
	}

	if before != nil && (before.ID <= 0 || before.CreatedAt.IsZero()) {
		return nil, notification.ErrInvalidCursor
	}

	page, err := s.repository.ListPageByRecipient(ctx, currentUserID, before)
	if err != nil {
		return nil, fmt.Errorf("list user notifications page: %w", err)
	}

	return page, nil
}

func (s *NotificationService) MarkRead(ctx context.Context, currentUserID, notificationID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if currentUserID <= 0 {
		return user.ErrNotFound
	}

	if notificationID <= 0 {
		return notification.ErrNotFound
	}

	if err := s.repository.MarkRead(ctx, currentUserID, notificationID, time.Now().UTC()); err != nil {
		return fmt.Errorf("mark user notification as read: %w", err)
	}

	return nil
}
