package repository

import (
	"context"
	"database/sql"
	"fmt"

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
