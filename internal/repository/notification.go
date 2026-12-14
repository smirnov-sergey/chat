package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"chat/internal/model/notification"
)

type notificationQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type NotificationRepository struct {
	db notificationQueryer
}

func NewNotificationRepository(db notificationQueryer) *NotificationRepository {
	return &NotificationRepository{db: db}
}

func (repo *NotificationRepository) CreateMentionNotifications(ctx context.Context, conversationID, messageID int64, usernames []string) error {
	if len(usernames) == 0 {
		return nil
	}

	_, err := repo.db.ExecContext(ctx, `
		INSERT INTO notifications (conversation_id, recipient_user_id, kind, conversation_message_id, created_at)
		SELECT original_message.conversation_id, group_member.user_id, $4::text, original_message.id, original_message.created_at
		FROM conversations_messages original_message
			JOIN conversations_group g ON g.conversation_id = original_message.conversation_id
			JOIN conversations_members group_member ON group_member.conversation_id = original_message.conversation_id
			JOIN users recipient ON recipient.id = group_member.user_id
		WHERE original_message.conversation_id = $1
		  AND original_message.id = $2
		  AND group_member.user_id <> original_message.sender_user_id
		  AND recipient.username = ANY($3::text[])
		ON CONFLICT (conversation_message_id, recipient_user_id)
		WHERE kind = 'user_mention' DO NOTHING`,
		conversationID, messageID, usernames, notification.KindUserMention)

	if err != nil {
		return fmt.Errorf("create mention notifications: %w", err)
	}

	return nil
}

func (repo *NotificationRepository) ListByRecipient(ctx context.Context, recipientUserID int64) ([]notification.Notification, error) {
	rows, err := repo.db.QueryContext(ctx, `
		SELECT id, conversation_id, conversation_message_id, kind, read_at, created_at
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
		if err := rows.Scan(&item.ID, &item.ConversationID, &item.ConversationMessageID,
			&item.Kind, &item.ReadAt, &item.CreatedAt); err != nil {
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
