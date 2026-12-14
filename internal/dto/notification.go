package dto

import (
	"time"

	"chat/internal/model/notification"
)

type NotificationResponse struct {
	ID                    int64      `json:"id"`
	ConversationID        int64      `json:"conversation_id"`
	ConversationMessageID *int64     `json:"conversation_message_id"`
	Kind                  string     `json:"kind"`
	ReadAt                *time.Time `json:"read_at"`
	CreatedAt             time.Time  `json:"created_at"`
}

func ToNotificationResponse(item notification.Notification) NotificationResponse {
	var readAt *time.Time
	if item.ReadAt != nil {
		value := item.ReadAt.UTC()
		readAt = &value
	}

	return NotificationResponse{
		ID:                    item.ID,
		ConversationID:        item.ConversationID,
		ConversationMessageID: item.ConversationMessageID,
		Kind:                  item.Kind,
		ReadAt:                readAt,
		CreatedAt:             item.CreatedAt.UTC(),
	}
}
