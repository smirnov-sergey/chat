package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"chat/internal/model/notification"
)

type NotificationRepository struct {
	db *sql.DB
}

func NewNotificationRepository(db *sql.DB) *NotificationRepository {
	return &NotificationRepository{db: db}
}

func (repo *NotificationRepository) ListByRecipient(ctx context.Context, recipientUserID int64) ([]notification.Notification, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT id, conversation_id, kind, read_at, created_at
		FROM notifications
		WHERE recipient_user_id = $1
		ORDER BY created_at DESC, id DESC`, recipientUserID)
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	notifications := make([]notification.Notification, 0)
	for rows.Next() {
		var item notification.Notification
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.Kind,
			&item.ReadAt, &item.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan notification: %w", err)
		}
		notifications = append(notifications, item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read notifications: %w", err)
	}

	return notifications, nil
}

func (repo *NotificationRepository) MarkRead(ctx context.Context, recipientUserID, notificationID int64, readAt time.Time) error {
	result, err := repo.db.ExecContext(ctx, `
		UPDATE notifications
		SET read_at = COALESCE(read_at, $3)
		WHERE recipient_user_id = $1
		  AND id = $2`, recipientUserID, notificationID, readAt)
	if err != nil {
		return fmt.Errorf("mark notification as read: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count notifications marked as read: %w", err)
	}

	if count == 0 {
		return notification.ErrNotFound
	}

	return nil
}
